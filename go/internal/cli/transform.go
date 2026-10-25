package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/config"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/tokens"
	"oxi2ohip/internal/transform"
)

const transformUsage = "usage: oxi2ohip transform profile|reservation|block|rate <file.xml>"

// runTransform handles `transform profile|reservation|block|rate <file.xml>`: it prints the create body
// on stdout and the problems on stderr. It never calls the cloud; codes resolve against
// --catalogue. Exit 1 when a problem blocks posting.
func runTransform(args []string, g *globals, stdout, stderr io.Writer) int {
	if len(args) == 0 || (args[0] != "profile" && args[0] != "reservation" && args[0] != "block" && args[0] != "rate") {
		fmt.Fprintln(stderr, transformUsage)
		return exitError
	}
	kind := args[0]
	fs := newFlagSet("transform "+kind, g, stderr)
	update := fs.Bool("update", false, "reservation: print the update body")
	routing := fs.Bool("routing", false, "reservation: print the routing requests sent after the create")
	grid := fs.Bool("grid", false, "block: print the room grid request sent after the create")
	schedules := fs.Bool("schedules", false, "rate: print the schedules request sent after the create")
	if err := fs.Parse(args[1:]); err != nil {
		return exitError
	}
	// flag stops at the file name; parse once more so flags after it (`<file.xml> --update`,
	// as docs/cli-contract.md writes it) are accepted too.
	if fs.NArg() == 0 {
		fmt.Fprintln(stderr, transformUsage)
		return exitError
	}
	file := fs.Arg(0)
	if err := fs.Parse(fs.Args()[1:]); err != nil {
		return exitError
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, transformUsage)
		return exitError
	}
	if (*update || *routing) && kind != "reservation" {
		fmt.Fprintln(stderr, "transform: --update and --routing apply to reservations only")
		return exitError
	}
	if *grid && kind != "block" {
		fmt.Fprintln(stderr, "transform: --grid applies to blocks only")
		return exitError
	}
	if *schedules && kind != "rate" {
		fmt.Fprintln(stderr, "transform: --schedules applies to rates only")
		return exitError
	}
	if *update {
		// Routing has its own calls (--routing) and rate-plan packages come with the rate
		// code, so no reservation needs an update yet; standalone packages and the block link
		// get an update body once an export contains them (decisions.md, 2026-10-09).
		fmt.Fprintln(stderr, "nothing to update: routing has its own requests (--routing); rate-plan packages come with the rate code")
		return exitOK
	}

	f, in, err := loadTransformInput(file, g, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "transform:", err)
		return exitError
	}
	var body any
	var problems []transform.Problem
	switch {
	case kind == "profile" && f.Kind == oxi.KindProfile:
		var b *transform.ProfileBody
		b, problems = transform.Profile(f.Profile, profileOptions(in))
		if b != nil {
			body = b
		}
	case kind == "reservation" && f.Kind == oxi.KindReservation:
		opt, err := reservationOptions(in, g, stderr)
		if err != nil {
			fmt.Fprintln(stderr, "transform:", err)
			return exitError
		}
		var b *transform.ReservationBody
		b, problems = transform.Reservation(f.Reservation, opt)
		switch {
		case b == nil:
		case *routing:
			// Always a list, so a reservation without routing prints [].
			body = append([]transform.RoutingRequest{}, b.Routing...)
		default:
			body = b
		}
	case kind == "block" && f.Kind == oxi.KindBlock:
		var b *transform.BlockBody
		b, problems = transform.Block(f.Block, blockOptions(in))
		switch {
		case b == nil:
		case *grid:
			// putBlockAllocation, with the block placeholder resolved at posting.
			body = b.GridRequest(in.hotel, transform.BlockPlaceholder(transform.BlockCode(f.Block)))
		default:
			body = b
		}
	case kind == "rate" && f.Kind == oxi.KindRate:
		opt := rateOptions(in)
		if *schedules {
			// postRatePlanSchedules, sent after the create (decisions.md 2026-10-25).
			var b *transform.RateSchedulesBody
			if b, problems = transform.RateSchedules(f.Rate, opt); b != nil {
				body = b
			}
		} else {
			var b *transform.RatePlanBody
			if b, problems = transform.RatePlanCreate(f.Rate, opt); b != nil {
				body = b
			}
		}
	default:
		fmt.Fprintf(stderr, "transform: %s is a %s file, not a %s\n", file, f.Kind, kind)
		return exitError
	}

	for _, p := range problems {
		code := ""
		if p.Code != "" {
			code = fmt.Sprintf(" [%s]", p.Code)
		}
		fmt.Fprintf(stderr, "%s: %s%s: %s\n", p.Severity, p.Field, code, p.Problem)
	}
	if body == nil {
		return exitProblems
	}
	if err := writeJSON(stdout, body); err != nil {
		fmt.Fprintln(stderr, "transform:", err)
		return exitError
	}
	if transform.HasErrors(problems) {
		return exitProblems
	}
	return exitOK
}

// transformInput is what both transformers need besides the XML.
type transformInput struct {
	settings config.Settings
	resolver transform.Resolver
	hotel    string
	loc      *time.Location
	// businessDate is the hotel's cloud business date (YYYY-MM-DD); "" offline.
	businessDate string
}

func loadTransformInput(path string, g *globals, stderr io.Writer) (*oxi.File, transformInput, error) {
	f, err := oxi.ParseFile(path)
	if err != nil {
		return nil, transformInput{}, err
	}
	in, err := loadCommonInput(g, fileResort(f), stderr)
	return f, in, err
}

// loadCommonInput loads what every transform needs: settings, mapping files, the catalogue
// snapshot, the hotel time zone and the hotel ID (resort is the fallback without .env).
func loadCommonInput(g *globals, resort string, stderr io.Writer) (transformInput, error) {
	var cat *catalogue.Catalogue
	if g.catalogue != "" {
		var err error
		if cat, err = catalogue.Read(g.catalogue); err != nil {
			return transformInput{}, err
		}
	} else {
		fmt.Fprintln(stderr, "warning: no --catalogue: codes resolve through explicit mappings only")
	}
	return loadCommonInputWith(g, resort, cat, stderr)
}

// loadCommonInputWith is loadCommonInput with the catalogue already loaded (the live one,
// for online commands).
func loadCommonInputWith(g *globals, resort string, cat *catalogue.Catalogue, stderr io.Writer) (transformInput, error) {
	var in transformInput
	var err error
	if in.settings, err = config.LoadSettings(g.settings); err != nil {
		return in, err
	}
	set, err := mapping.Load(g.mapping)
	if err != nil {
		return in, err
	}
	for _, p := range set.Problems {
		fmt.Fprintf(stderr, "warning: mapping %s not loaded: %s\n", p.File, p.Problem)
	}
	in.resolver = transform.Resolver{Mapping: set, Catalogue: cat, UseDefault: in.settings.UseDefaultMappingValue}
	if in.loc, err = in.settings.Location(); err != nil {
		return in, err
	}
	if in.hotel, err = hotelID(g.env, resort, stderr); err != nil {
		return in, err
	}
	return in, nil
}

func profileOptions(in transformInput) transform.ProfileOptions {
	opt := transform.ProfileOptions{
		Resolver: in.resolver, HotelID: in.hotel, Location: in.loc, LastNameAllCapitals: in.settings.LastNameAllCapitals,
		BusinessDate: in.businessDate,
	}
	if in.settings.ARAccounts {
		opt.ARAddressType = in.settings.ARAddressType
	}
	return opt
}

// fileResort is the V5 resort code of a parsed file, the hotel ID fallback without .env.
func fileResort(f *oxi.File) string {
	switch {
	case f.Profile != nil:
		return f.Profile.Resort
	case f.Reservation != nil:
		return f.Reservation.HotelCode
	case f.Block != nil:
		return f.Block.HotelCode
	case f.Rate != nil:
		return f.Rate.HotelCode
	}
	return ""
}

// blockOptions are the block transformer options; profiles keep their placeholders.
func blockOptions(in transformInput) transform.BlockOptions {
	return transform.BlockOptions{Resolver: in.resolver, HotelID: in.hotel, BusinessDate: in.businessDate}
}

func reservationOptions(in transformInput, g *globals, stderr io.Writer) (transform.ReservationOptions, error) {
	opt := baseReservationOptions(in)
	tf, err := loadTokens(g.tokens, stderr)
	if err != nil {
		return opt, err
	}
	if tf != nil {
		// Only the presence of a token is checked here; the body keeps the placeholder, and
		// the token itself is inserted into the HTTP request when posting (hard rule 2).
		opt.HasToken = func(rid, last4 string) bool { _, ok := tf.Lookup(rid, last4); return ok }
	}
	return opt, nil
}

// baseReservationOptions are the reservation options from the settings, without tokens.
func baseReservationOptions(in transformInput) transform.ReservationOptions {
	s := in.settings
	opt := transform.ReservationOptions{
		Resolver:           in.resolver,
		HotelID:            in.hotel,
		Location:           in.loc,
		BucketAges:         s.BucketAges(),
		PseudoRoomTypes:    s.PseudoRoomTypes,
		SkipSystemComments: s.SkipSystemComments,
		ShareRoomless:      s.CombineShares,
		CancellationSync:   s.CancellationSync,
		BusinessDate:       in.businessDate,
	}
	if s.UDFStampPrefix != nil {
		opt.UDFStampPrefix = *s.UDFStampPrefix
	}
	if s.DefaultRatePlanCode != nil {
		opt.DefaultRatePlanCode = *s.DefaultRatePlanCode
	}
	if s.DefaultPaymentMethod != nil {
		opt.DefaultPaymentMethod = *s.DefaultPaymentMethod
	}
	return opt
}

// loadTokens reads the token file. The default file may be absent (cards then keep their
// placeholder); a file named explicitly with --tokens must exist.
func loadTokens(path string, stderr io.Writer) (*tokens.File, error) {
	tf, err := tokens.Load(path)
	if err == nil {
		return tf, nil
	}
	if errors.Is(err, os.ErrNotExist) && path == defaultTokens {
		fmt.Fprintf(stderr, "warning: no %s: cards keep the {{token:...}} placeholder\n", path)
		return nil, nil
	}
	return nil, err
}

// hotelID is the target hotel from .env. Without a .env file (transform is an offline
// command) it falls back to the V5 resort code of the file and says so.
func hotelID(envPath, resort string, stderr io.Writer) (string, error) {
	cfg, _, err := config.Load(envPath)
	if err == nil {
		return cfg.HotelID, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	resort = strings.TrimSpace(resort)
	if resort == "" {
		return "", fmt.Errorf("no %s file and no V5 resort code in the file: hotel ID unknown", envPath)
	}
	fmt.Fprintf(stderr, "warning: no %s file: using the V5 resort %s as hotel ID\n", envPath, resort)
	return resort, nil
}

// rateOptions are the rate transformer options; the orchestrator adds the base rates it posts.
func rateOptions(in transformInput) transform.RateOptions {
	return transform.RateOptions{Resolver: in.resolver, HotelID: in.hotel, BusinessDate: in.businessDate}
}
