// Package emailcheck checks e-mail addresses of the V5 export against RFC 5322 (the addr-spec:
// dot-atom or quoted local part, dot-atom domain or address literal) and the size limits of
// RFC 5321, and repairs what can be repaired without guessing (phase 37g, decisions.md
// 2026-11-24). Pure functions: no file, no network.
package emailcheck

import (
	"net/netip"
	"regexp"
	"strings"
	"unicode/utf8"
)

// RFC 5321 4.5.3.1: local part 64 octets, domain 255, a path (<address>) 256, so an address 254.
const (
	maxLocal   = 64
	maxDomain  = 255
	maxAddress = 254
	maxLabel   = 63
)

// Check returns why addr is not a valid address, nil when it is. Non-ASCII is refused: OPERA
// Cloud and most mail paths do not assume SMTPUTF8 (RFC 6531).
func Check(addr string) []string {
	if addr == "" {
		return []string{"empty"}
	}
	var out []string
	if !ascii(addr) {
		return []string{"has non-ASCII characters"}
	}
	if strings.ContainsAny(addr, " \t\r\n") && !strings.HasPrefix(addr, `"`) {
		out = append(out, "has spaces")
	}
	local, domain, ok := split(addr)
	if !ok {
		switch n := strings.Count(addr, "@"); {
		case n == 0:
			return append(out, "has no @")
		default:
			return append(out, "has more than one @")
		}
	}
	if len(addr) > maxAddress {
		out = append(out, "longer than 254 characters (RFC 5321)")
	}
	out = append(out, checkLocal(local)...)
	return append(out, checkDomain(domain)...)
}

// Valid reports whether Check finds nothing.
func Valid(addr string) bool { return len(Check(addr)) == 0 }

// split cuts at the @ that ends the local part: the last one, as a quoted local part may hold @.
// More than one @ outside quotes is not an address.
func split(addr string) (local, domain string, ok bool) {
	i := strings.LastIndexByte(addr, '@')
	if i < 0 {
		return "", "", false
	}
	local, domain = addr[:i], addr[i+1:]
	if !strings.HasPrefix(local, `"`) && strings.Contains(local, "@") {
		return "", "", false
	}
	return local, domain, true
}

func ascii(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// atext of RFC 5322 3.2.3.
func atext(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	}
	return strings.IndexByte("!#$%&'*+-/=?^_`{|}~", c) >= 0
}

func checkLocal(l string) []string {
	if l == "" {
		return []string{"nothing before the @"}
	}
	var out []string
	if len(l) > maxLocal {
		out = append(out, "part before the @ longer than 64 characters (RFC 5321)")
	}
	if strings.HasPrefix(l, `"`) {
		if len(l) < 2 || !strings.HasSuffix(l, `"`) {
			return append(out, "quoted part before the @ is not closed")
		}
		for i := 1; i < len(l)-1; i++ {
			c := l[i]
			switch {
			case c == '\\':
				if i++; i >= len(l)-1 || l[i] < 32 || l[i] > 126 {
					return append(out, "bad escape in the quoted part before the @")
				}
			case c == '"':
				return append(out, `unescaped " in the quoted part before the @`)
			case c < 32 || c > 126:
				return append(out, "control character before the @")
			}
		}
		return out
	}
	if strings.HasPrefix(l, ".") || strings.HasSuffix(l, ".") {
		out = append(out, "part before the @ starts or ends with a dot")
	}
	if strings.Contains(l, "..") {
		out = append(out, "two dots in a row before the @")
	}
	for i := 0; i < len(l); i++ {
		if c := l[i]; c != '.' && !atext(c) {
			out = append(out, "character "+quoteChar(c)+" not allowed before the @ (quote the part or remove it)")
			break
		}
	}
	return out
}

func quoteChar(c byte) string {
	if c == ' ' {
		return "space"
	}
	return `"` + string(c) + `"`
}

func checkDomain(d string) []string {
	if d == "" {
		return []string{"nothing after the @"}
	}
	if len(d) > maxDomain {
		return []string{"domain longer than 255 characters (RFC 5321)"}
	}
	if strings.HasPrefix(d, "[") {
		return checkLiteral(d)
	}
	// Letters, digits, hyphens and dots only (LDH labels, RFC 5321 4.1.2).
	for i := 0; i < len(d); i++ {
		c := d[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '.') {
			return []string{"character " + quoteChar(c) + " not allowed in the domain"}
		}
	}
	labels := strings.Split(d, ".")
	if len(labels) < 2 {
		return []string{"domain has no dot"}
	}
	var out []string
	for _, l := range labels {
		switch {
		case l == "":
			return append(out, "empty part in the domain (two dots, or a dot at the start or end)")
		case len(l) > maxLabel:
			out = append(out, "a domain part is longer than 63 characters")
		case l[0] == '-' || l[len(l)-1] == '-':
			out = append(out, "a domain part starts or ends with a hyphen")
		}
	}
	if tld := labels[len(labels)-1]; strings.Trim(tld, "0123456789") == "" {
		out = append(out, "top-level domain is all digits")
	}
	return out
}

// checkLiteral checks an address literal (RFC 5321 4.1.3): [IPv4] or [IPv6:...].
func checkLiteral(d string) []string {
	if !strings.HasSuffix(d, "]") {
		return []string{"address literal not closed with ]"}
	}
	in := d[1 : len(d)-1]
	if v6, ok := strings.CutPrefix(in, "IPv6:"); ok {
		if a, err := netip.ParseAddr(v6); err == nil && a.Is6() && a.Zone() == "" {
			return nil
		}
		return []string{"bad IPv6 address literal"}
	}
	if a, err := netip.ParseAddr(in); err == nil && a.Is4() {
		return nil
	}
	return []string{"bad IPv4 address literal"}
}

// Result is what Fix makes of a field's value.
type Result struct {
	In       string   // the field's value as read
	Problems []string // Check of the value as read (nil = valid)
	Fixed    string   // the repaired address; "" when it cannot be repaired safely
	Others   []string // further addresses the field held (dropped by the fix)
	Hint     string   // a likely typo, for the user to check by hand (never applied)
}

// Fix repairs what is safe to repair: spaces, mailto:, "Name <a@b>", surrounding quotes or
// brackets, several addresses in one field (the first is kept), stray dots, a comma or
// semicolon in the domain, an upper-case domain. Anything else (no @, two @, no dot in the
// domain, a bad character before the @) is left for the user. A typo in a well-known domain
// is only hinted.
func Fix(in string) Result {
	r := Result{In: in, Problems: Check(in)}
	if r.Problems == nil {
		r.Hint = typoHint(in)
		return r
	}
	s := strings.TrimSpace(in)
	if i, j := strings.LastIndexByte(s, '<'), strings.LastIndexByte(s, '>'); i >= 0 && j > i {
		s = s[i+1 : j] // Name <a@b>
	}
	// Stray punctuation around the address (a quote, bracket or separator typed with it); a
	// closing ] stays when the domain is an address literal.
	s = strings.TrimLeft(s, "<>\"'`(){},;: ")
	s = strings.TrimRight(s, "<>\"'`(){},;: ")
	if len(s) >= 7 && strings.EqualFold(s[:7], "mailto:") {
		s = s[7:]
	}
	// Several addresses: the parts that hold an @ are addresses.
	parts := splitAny(s, ";,/ \t\r\n")
	var withAt []string
	for _, p := range parts {
		if strings.Contains(p, "@") {
			withAt = append(withAt, p)
		}
	}
	if len(withAt) > 1 {
		s, r.Others = withAt[0], withAt[1:]
	} else {
		s = strings.Join(strings.Fields(s), "") // spaces inside one address
	}
	if strings.Count(s, "@") != 1 {
		return r
	}
	local, domain, _ := strings.Cut(s, "@")
	if !strings.HasPrefix(local, `"`) {
		local = strings.Trim(collapseDots(local), ".")
	}
	if !strings.HasPrefix(domain, "[") {
		domain = strings.NewReplacer(",", ".", ";", ".").Replace(domain)
		domain = strings.ToLower(strings.Trim(collapseDots(domain), ".-"))
	}
	if fixed := local + "@" + domain; Valid(fixed) {
		r.Fixed = fixed
		r.Hint = typoHint(fixed)
	}
	return r
}

func splitAny(s, seps string) []string {
	return strings.FieldsFunc(s, func(c rune) bool { return strings.ContainsRune(seps, c) })
}

var dots = regexp.MustCompile(`\.{2,}`)

func collapseDots(s string) string { return dots.ReplaceAllString(s, ".") }

// typos are frequent misspellings of mail domains and top-level domains seen in hotel data.
var typos = map[string]string{
	"gmial.com": "gmail.com", "gmai.com": "gmail.com", "gamil.com": "gmail.com", "gnail.com": "gmail.com", "gmail.co": "gmail.com",
	"gmaill.com": "gmail.com", "gmail.con": "gmail.com", "hotmial.com": "hotmail.com", "hotmal.com": "hotmail.com", "hotmai.com": "hotmail.com",
	"hotmail.co": "hotmail.com", "yaho.com": "yahoo.com", "yahooo.com": "yahoo.com", "yahoo.co": "yahoo.com", "outlok.com": "outlook.com",
	"outloo.com": "outlook.com", "iclod.com": "icloud.com",
}

var tldTypos = map[string]string{"con": "com", "cmo": "com", "comm": "com", "ocm": "com", "nte": "net", "ogr": "org"}

// typoHint names a likely intended domain, or "".
func typoHint(addr string) string {
	i := strings.LastIndexByte(addr, '@')
	if i < 0 {
		return ""
	}
	d := strings.ToLower(addr[i+1:])
	if t, ok := typos[d]; ok {
		return "did you mean " + t + "?"
	}
	if j := strings.LastIndexByte(d, '.'); j >= 0 {
		if t, ok := tldTypos[d[j+1:]]; ok {
			return "did you mean " + d[:j+1] + t + "?"
		}
	}
	return ""
}

// Partly shows an address in a report: its first character and its domain (a***@example.com),
// so a problem can be found without the address being written in full.
func Partly(addr string) string {
	if addr == "" {
		return ""
	}
	_, n := utf8.DecodeRuneInString(addr)
	i := strings.LastIndexByte(addr, '@')
	if i < n {
		return addr[:n] + "***"
	}
	return addr[:n] + "***" + addr[i:]
}
