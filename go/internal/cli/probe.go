package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"oxi2ohip/internal/auth"
	"oxi2ohip/internal/config"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/orchestrator"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/transform"
)

const probeUsage = "usage: oxi2ohip probe search --file <profile.xml> | --type <Company|Guest|...> --name <name> [--given ...] [--city ...] [--postal ...] [--country ...] [--timeout 3m]"

// A duplicate search that timed out on PDXSIN-UAT (run 20261124-172711, 4 tries of 60 s) led to
// this probe: it sends the post's own search and lighter versions of it, one try each and no
// retries, and times them, to find which filter makes OPERA Cloud slow. Read-only (getProfiles).
func runProbe(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "profile" {
		return runProbeProfile(ctx, args[1:], g, stdout, stderr)
	}
	if len(args) > 0 && args[0] == "reservation" {
		return runProbeReservation(ctx, args[1:], g, stdout, stderr)
	}
	if len(args) > 0 && (args[0] == "negotiated" || args[0] == "preferences") {
		return runProbeNegotiated(ctx, args[0], args[1:], g, stdout, stderr)
	}
	if len(args) == 0 || args[0] != "search" {
		fmt.Fprintln(stderr, probeUsage)
		return exitError
	}
	fs := newFlagSet("probe search", g, stderr)
	file := fs.String("file", "", "profile XML file: its search is built as a post builds it")
	pType := fs.String("type", "", "profile type (Guest, Company, Agent, Group, Source)")
	name := fs.String("name", "", "surname or company name")
	given := fs.String("given", "", "given name")
	city := fs.String("city", "", "city")
	postal := fs.String("postal", "", "postal code")
	country := fs.String("country", "", "country code")
	timeout := fs.Duration("timeout", 3*time.Minute, "timeout of each search (one try, no retries)")
	if err := fs.Parse(args[1:]); err != nil {
		return exitError
	}
	if fs.NArg() != 0 || (*file == "") == (*name == "") || *timeout <= 0 {
		fmt.Fprintln(stderr, probeUsage)
		return exitError
	}

	cfg, warnings, err := config.Load(g.env)
	for _, w := range warnings {
		fmt.Fprintln(stderr, "warning:", w)
	}
	if err != nil {
		fmt.Fprintln(stderr, "probe:", err)
		return exitError
	}
	q := ohip.ProfileQuery{ProfileType: *pType, Name: *name, GivenName: *given, City: *city, PostalCode: *postal, Country: *country}
	v5 := ""
	stampType := ""
	if *file != "" {
		if q, v5, stampType, err = probeQueryOf(*file, g, stderr); err != nil {
			fmt.Fprintln(stderr, "probe:", err)
			return exitError
		}
	}

	// One try per search: no Retry transport, and the client's own timeout is the probe's.
	hc := newHTTPClient()
	// GETs only (and the token request): Claude Code may run this on production (rule 10).
	hc.Transport = ohip.ReadOnly(hc.Transport)
	hc.Timeout = *timeout
	tokens := auth.New(cfg, hc)
	client, err := ohip.New(cfg, tokens, hc)
	if err != nil {
		fmt.Fprintln(stderr, "probe:", err)
		return exitError
	}
	if _, err := tokens.Token(ctx); err != nil {
		fmt.Fprintln(stderr, "probe:", err)
		return exitError
	}

	var out []probeResult
	for _, v := range probeVariants(q, v5, stampType) {
		fmt.Fprintf(stderr, "%s: searching %s ...\n", v.name, queryText(v.q))
		r := timeSearch(ctx, client, v, *timeout)
		fmt.Fprintf(stderr, "%s: %.1f s, %d hits%s\n", v.name, r.Seconds, r.Hits, errSuffix(r.Error))
		out = append(out, r)
	}
	if err := writeJSON(stdout, out); err != nil {
		fmt.Fprintln(stderr, "probe:", err)
		return exitError
	}
	return exitOK
}

// probeQueryOf builds the post's duplicate search for a profile file: the create body from the
// transform (codes through the mapping and --catalogue), then the match fields of settings.
func probeQueryOf(file string, g *globals, stderr io.Writer) (ohip.ProfileQuery, string, string, error) {
	f, in, err := loadTransformInput(file, g, stderr)
	if err != nil {
		return ohip.ProfileQuery{}, "", "", err
	}
	if f.Kind != oxi.KindProfile {
		return ohip.ProfileQuery{}, "", "", errors.New(file + " is not a profile file")
	}
	b, _ := transform.Profile(f.Profile, profileOptions(in))
	q, ok := orchestrator.DuplicateQuery(b, in.settings.ProfileMatchFields)
	if !ok {
		return ohip.ProfileQuery{}, "", "", errors.New(file + ": no create body (run transform profile to see why)")
	}
	stamp := ""
	if in.settings.V5IDKeywordType != nil {
		stamp = *in.settings.V5IDKeywordType
	}
	return q, strings.TrimSpace(f.Profile.ResortProfileID), stamp, nil
}

type probeVariant struct {
	name string
	q    ohip.ProfileQuery
}

// probeVariants: the V5 ID stamp search a post sends first (when the stamp is on), the full
// search, type and name only, the first word of the name, and the full search without each
// other filter in turn.
func probeVariants(q ohip.ProfileQuery, v5, stampType string) []probeVariant {
	var vs []probeVariant
	if stampType != "" && v5 != "" {
		vs = append(vs, probeVariant{"stamp", ohip.ProfileQuery{ProfileType: q.ProfileType, Keyword: v5}})
	}
	vs = append(vs, probeVariant{"A full", q})
	nameOnly := ohip.ProfileQuery{ProfileType: q.ProfileType, Name: q.Name, GivenName: q.GivenName}
	if nameOnly != q {
		vs = append(vs, probeVariant{"B type+name", nameOnly})
	}
	if w := strings.Fields(q.Name); len(w) > 1 {
		vs = append(vs, probeVariant{"C first word", ohip.ProfileQuery{ProfileType: q.ProfileType, Name: w[0]}})
	}
	add := func(label string, get func(*ohip.ProfileQuery) *string) {
		c := q
		if p := get(&c); *p != "" {
			*p = ""
			vs = append(vs, probeVariant{"D without " + label, c})
		}
	}
	add("email", func(c *ohip.ProfileQuery) *string { return &c.Email })
	add("birth date", func(c *ohip.ProfileQuery) *string { return &c.BirthDate })
	add("ID number", func(c *ohip.ProfileQuery) *string { return &c.IDNumber })
	add("city", func(c *ohip.ProfileQuery) *string { return &c.City })
	add("postal code", func(c *ohip.ProfileQuery) *string { return &c.PostalCode })
	add("country", func(c *ohip.ProfileQuery) *string { return &c.Country })
	return vs
}

type probeResult struct {
	Variant string            `json:"variant"`
	Query   map[string]string `json:"query"`
	Seconds float64           `json:"seconds"`
	Hits    int               `json:"hits"`
	Error   string            `json:"error,omitempty"`
}

func timeSearch(ctx context.Context, c *ohip.Client, v probeVariant, timeout time.Duration) probeResult {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	ids, err := c.SearchProfileIDs(ctx, v.q)
	r := probeResult{Variant: v.name, Query: queryMap(v.q), Seconds: float64(time.Since(start).Milliseconds()) / 1000, Hits: len(ids)}
	if err != nil {
		r.Error = err.Error()
	}
	return r
}

// queryMap holds the filters sent (empty ones are not sent).
func queryMap(q ohip.ProfileQuery) map[string]string {
	m := map[string]string{}
	for k, v := range map[string]string{
		"profileType": q.ProfileType, "profileName": q.Name, "givenName": q.GivenName, "email": q.Email,
		"birthDate": q.BirthDate, "identificationNo": q.IDNumber, "city": q.City, "postalCode": q.PostalCode,
		"countryCode": q.Country, "keyword": q.Keyword,
	} {
		if v != "" {
			m[k] = v
		}
	}
	return m
}

func queryText(q ohip.ProfileQuery) string {
	var parts []string
	for _, k := range []string{"profileType", "profileName", "givenName", "email", "birthDate", "identificationNo", "city", "postalCode", "countryCode", "keyword"} {
		if v, ok := queryMap(q)[k]; ok {
			parts = append(parts, k+"="+v)
		}
	}
	return strings.Join(parts, " ")
}

func errSuffix(e string) string {
	if e == "" {
		return ""
	}
	return " (" + e + ")"
}

const probeProfileUsage = "usage: oxi2ohip probe profile [--records] <cloud profile ID>"

// runProbeProfile reads one cloud profile (getProfile, the update's fetch: Profile and Comment
// among others) and prints what OPERA Cloud stored of its UDFs and notes. A create is never read
// back (phase 32o), so this is how a test checks that the create body's userDefinedFields and
// comments were kept. Read-only.
func runProbeProfile(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	fs := newFlagSet("probe profile", g, stderr)
	// --records: print the sub-records as the profile update pairs them (cloud id, type, key,
	// content), instead of the UDFs and notes (phase 59d: duplicates).
	records := fs.Bool("records", false, "print addresses, phones, e-mails, URLs, ID documents and notes with their cloud ids")
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	if fs.NArg() != 1 || strings.TrimSpace(fs.Arg(0)) == "" {
		fmt.Fprintln(stderr, probeProfileUsage)
		return exitError
	}
	cfg, warnings, err := config.Load(g.env)
	for _, w := range warnings {
		fmt.Fprintln(stderr, "warning:", w)
	}
	if err != nil {
		fmt.Fprintln(stderr, "probe:", err)
		return exitError
	}
	hc := newHTTPClient()
	// GETs only (and the token request): Claude Code may run this on production (rule 10).
	hc.Transport = ohip.ReadOnly(hc.Transport)
	client, err := ohip.New(cfg, auth.New(cfg, hc), hc)
	if err != nil {
		fmt.Fprintln(stderr, "probe:", err)
		return exitError
	}
	raw, err := client.ProfileForUpdate(ctx, strings.TrimSpace(fs.Arg(0)))
	if err != nil {
		fmt.Fprintln(stderr, "probe:", err)
		return exitError
	}
	if *records {
		c, err := transform.ParseCloudProfile(raw)
		if err != nil {
			fmt.Fprintln(stderr, "probe:", err)
			return exitError
		}
		for _, kind := range []string{transform.KindAddress, transform.KindTelephone, transform.KindEmail, transform.KindURL, transform.KindIdentification, transform.KindComment} {
			for _, r := range c.Records[kind] {
				fmt.Fprintf(stdout, "%s\tid %s\ttype %s\tkey %q\tcontent %q\n", kind, r.ID, r.Type, r.Key, r.Content)
			}
		}
		return exitOK
	}
	return printUDFsAndComments(raw, stdout, stderr)
}

const probeNegotiatedUsage = "usage: oxi2ohip probe negotiated|preferences <cloud profile ID>"

// runProbeNegotiated prints a cloud profile's negotiated rates (getNegotiatedRatesForGivenProfile)
// or preferences (getProfile preferenceCollection) at the hotel as OPERA Cloud sends them, to see
// what the 59d deletes can take (phase 59d). Read-only.
func runProbeNegotiated(ctx context.Context, what string, args []string, g *globals, stdout, stderr io.Writer) int {
	fs := newFlagSet("probe "+what, g, stderr)
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	if fs.NArg() != 1 || strings.TrimSpace(fs.Arg(0)) == "" {
		fmt.Fprintln(stderr, probeNegotiatedUsage)
		return exitError
	}
	cfg, warnings, err := config.Load(g.env)
	for _, w := range warnings {
		fmt.Fprintln(stderr, "warning:", w)
	}
	if err != nil {
		fmt.Fprintln(stderr, "probe:", err)
		return exitError
	}
	hc := newHTTPClient()
	// GETs only (and the token request): Claude Code may run this on production (rule 10).
	hc.Transport = ohip.ReadOnly(hc.Transport)
	client, err := ohip.New(cfg, auth.New(cfg, hc), hc)
	if err != nil {
		fmt.Fprintln(stderr, "probe:", err)
		return exitError
	}
	var raw []byte
	if what == "preferences" {
		raw, err = client.ProfilePreferencesRaw(ctx, strings.TrimSpace(fs.Arg(0)))
	} else {
		raw, err = client.NegotiatedRatesRaw(ctx, strings.TrimSpace(fs.Arg(0)))
	}
	if err != nil {
		fmt.Fprintln(stderr, "probe:", err)
		return exitError
	}
	if len(raw) == 0 {
		fmt.Fprintln(stdout, "no "+what+" (HTTP 204)")
		return exitOK
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		fmt.Fprintln(stderr, "probe: answer is not JSON:", err)
		return exitError
	}
	out, _ := json.MarshalIndent(v, "", "  ")
	fmt.Fprintln(stdout, string(out))
	return exitOK
}

const probeReservationUsage = "usage: oxi2ohip probe reservation [--confirmation] [--find <text> | --all] <cloud reservation ID | confirmation number>"

// runProbeReservation reads one cloud reservation (getReservation, the update's fetch) and prints
// what OPERA Cloud stored of its UDFs (V5 UDFs and the UDFC14/UDFC15 stamps) and comments, as
// runProbeProfile does for a profile. Read-only.
func runProbeReservation(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	fs := newFlagSet("probe reservation", g, stderr)
	// --confirmation: the argument is an OPERA Cloud confirmation number, looked up first.
	// --find: print the path of every field whose value holds this text, instead of the UDFs.
	byConf := fs.Bool("confirmation", false, "the argument is an OPERA Cloud confirmation number")
	find := fs.String("find", "", "print every field of the reservation whose value holds this text")
	all := fs.Bool("all", false, "print the whole reservation as getReservation sends it")
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	if fs.NArg() != 1 || strings.TrimSpace(fs.Arg(0)) == "" {
		fmt.Fprintln(stderr, probeReservationUsage)
		return exitError
	}
	cfg, warnings, err := config.Load(g.env)
	for _, w := range warnings {
		fmt.Fprintln(stderr, "warning:", w)
	}
	if err != nil {
		fmt.Fprintln(stderr, "probe:", err)
		return exitError
	}
	hc := newHTTPClient()
	// GETs only (and the token request): Claude Code may run this on production (rule 10).
	hc.Transport = ohip.ReadOnly(hc.Transport)
	client, err := ohip.New(cfg, auth.New(cfg, hc), hc)
	if err != nil {
		fmt.Fprintln(stderr, "probe:", err)
		return exitError
	}
	id := strings.TrimSpace(fs.Arg(0))
	if *byConf {
		found, err := client.ReservationsByConfirmation(ctx, id)
		if err != nil {
			fmt.Fprintln(stderr, "probe:", err)
			return exitError
		}
		if len(found) != 1 {
			fmt.Fprintf(stderr, "probe: confirmation %s matches %d reservations\n", id, len(found))
			return exitError
		}
		fmt.Fprintf(stderr, "confirmation %s = reservation ID %s\n", id, found[0].ID)
		id = found[0].ID
	}
	raw, err := client.ReservationForUpdate(ctx, id)
	if err != nil {
		fmt.Fprintln(stderr, "probe:", err)
		return exitError
	}
	if *all {
		var v map[string]any
		if err := json.Unmarshal(raw, &v); err != nil {
			fmt.Fprintln(stderr, "probe:", err)
			return exitError
		}
		// Routing and fixed charges are not in the update's fetch; read them too so a
		// before/after comparison covers them (both GETs).
		routing, err := client.ReservationRouting(ctx, id)
		if err != nil {
			fmt.Fprintln(stderr, "probe:", err)
			return exitError
		}
		fixed, err := client.ReservationFixedCharges(ctx, id)
		if err != nil {
			fmt.Fprintln(stderr, "probe:", err)
			return exitError
		}
		v["_routing"], v["_fixedCharges"] = routing, fixed
		if err := writeJSON(stdout, v); err != nil {
			fmt.Fprintln(stderr, "probe:", err)
			return exitError
		}
		return exitOK
	}
	if *find != "" {
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			fmt.Fprintln(stderr, "probe:", err)
			return exitError
		}
		hits := findValue(v, "reservation", *find)
		for _, h := range hits {
			fmt.Fprintln(stdout, h)
		}
		fmt.Fprintf(stderr, "%d field(s) hold %q\n", len(hits), *find)
		return exitOK
	}
	return printUDFsAndComments(raw, stdout, stderr)
}

// findValue returns "path = value" for every scalar under v whose text holds want.
// Card numbers in the answer are already masked by OPERA Cloud.
func findValue(v any, path, want string) []string {
	var out []string
	switch t := v.(type) {
	case map[string]any:
		for k, c := range t {
			out = append(out, findValue(c, path+"."+k, want)...)
		}
	case []any:
		for i, c := range t {
			out = append(out, findValue(c, fmt.Sprintf("%s[%d]", path, i), want)...)
		}
	default:
		if s := fmt.Sprint(t); strings.Contains(s, want) {
			out = append(out, path+" = "+s)
		}
	}
	return out
}

// printUDFsAndComments prints the userDefinedFields and comments of a getProfile or getReservation
// record, the parts a create is not read back for.
func printUDFsAndComments(raw json.RawMessage, stdout, stderr io.Writer) int {
	var d struct {
		UserDefinedFields json.RawMessage `json:"userDefinedFields"`
		Comments          json.RawMessage `json:"comments"`
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		fmt.Fprintln(stderr, "probe:", err)
		return exitError
	}
	if err := writeJSON(stdout, d); err != nil {
		fmt.Fprintln(stderr, "probe:", err)
		return exitError
	}
	return exitOK
}
