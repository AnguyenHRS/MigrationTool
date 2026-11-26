package emailcheck

import (
	"slices"
	"strings"
	"testing"
)

// TestCheck: RFC 5322 addr-spec and RFC 5321 limits.
func TestCheck(t *testing.T) {
	local64 := strings.Repeat("a", 64)
	label63 := strings.Repeat("b", 63)
	// 254 octets in all: 64 + 1 + 189.
	domain189 := strings.Repeat("c", 63) + "." + strings.Repeat("d", 63) + "." + strings.Repeat("e", 57) + ".com"
	valid := []string{
		"a@example.com",
		"first.last+tag@sub.example.co.th",
		"o'neil@example.ie",
		"!#$%&'*+-/=?^_`{|}~@example.com",
		`"john doe"@example.com`,
		`"a\"b@c"@example.com`,
		"user@[192.0.2.1]",
		"user@[IPv6:2001:db8::1]",
		local64 + "@example.com",
		"x@" + label63 + ".com",
		local64 + "@" + domain189,
		"user@xn--bcher-kva.example",
		"user@1-2.example.com",
	}
	for _, a := range valid {
		if p := Check(a); p != nil {
			t.Errorf("%q: want valid, got %v", a, p)
		}
	}
	if n := len(local64 + "@" + domain189); n != 254 {
		t.Fatalf("test address is %d octets", n)
	}
	invalid := map[string]string{
		"":                               "empty",
		"plainaddress":                   "has no @",
		"a@b@example.com":                "more than one @",
		"@example.com":                   "nothing before the @",
		"a@":                             "nothing after the @",
		local64 + "a@example.com":        "longer than 64",
		local64 + "@" + domain189 + "x":  "longer than 254",
		"a..b@example.com":               "two dots",
		".a@example.com":                 "starts or ends with a dot",
		"a.@example.com":                 "starts or ends with a dot",
		"a b@example.com":                "has spaces",
		"a,b@example.com":                `","`,
		"a@-example.com":                 "hyphen",
		"a@example-.com":                 "hyphen",
		"a@" + label63 + "b.com":         "longer than 63",
		"a@example.123":                  "all digits",
		"a@localhost":                    "no dot",
		"a@example..com":                 "empty part",
		"a@example.com.":                 "empty part",
		"a@exa_mple.com":                 `"_"`,
		"a@[300.1.1.1]":                  "bad IPv4",
		"a@[IPv6:zz::1]":                 "bad IPv6",
		"a@[192.0.2.1":                   "not closed",
		`"abc@example.com`:               "not closed",
		"josé@example.com":               "non-ASCII",
		"a@example,com":                  `","`,
		"Ann <ann@example.com>":          "",
		"a@" + strings.Repeat("x.", 128): "longer than 255",
	}
	for a, want := range invalid {
		p := Check(a)
		if p == nil || !strings.Contains(strings.Join(p, "; "), want) {
			t.Errorf("%q: want a problem with %q, got %v", a, want, p)
		}
	}
}

// TestFix: only safe repairs; the result is valid; the rest is left for the user.
func TestFix(t *testing.T) {
	for in, want := range map[string]string{
		" a@example.com ":            "a@example.com",
		"a @ example.com":            "a@example.com",
		"mailto:a@example.com":       "a@example.com",
		"MAILTO:a@example.com":       "a@example.com",
		"Ann Lee <ann@example.com>":  "ann@example.com",
		"<a@example.com>":            "a@example.com",
		`"a@example.com"`:            "a@example.com",
		"a@example,com":              "a@example.com",
		"a@example;com":              "a@example.com",
		"a@example..com":             "a@example.com",
		"a@example.com.":             "a@example.com",
		"a..b@example.com":           "a.b@example.com",
		".a@example.com":             "a@example.com",
		"a@EXAMPLE.COM ":             "a@example.com",
		"a@example.com; b@other.com": "a@example.com",
		"a@example.com,b@other.com":  "a@example.com",
		"a@example.com / b@x.org":    "a@example.com",
		"a@outlook.com`":             "a@outlook.com",
		"(a@example.com);":           "a@example.com",
		"a@[192.0.2.1] ":             "a@[192.0.2.1]",
	} {
		r := Fix(in)
		if r.Fixed != want {
			t.Errorf("Fix(%q) = %q, want %q (%+v)", in, r.Fixed, want, r)
		}
		if r.Problems == nil {
			t.Errorf("Fix(%q): the value as read must be reported invalid", in)
		}
	}
	if r := Fix("a@example.com; b@other.com"); !slices.Equal(r.Others, []string{"b@other.com"}) {
		t.Errorf("others: %+v", r)
	}
	for _, in := range []string{"plainaddress", "a@b@example.com", "a@localhost", "a,b@example.com", "josé@example.com", "a@example.123"} {
		if r := Fix(in); r.Fixed != "" || r.Problems == nil {
			t.Errorf("Fix(%q) must not repair: %+v", in, r)
		}
	}
	if r := Fix("a@example.com"); r.Problems != nil || r.Fixed != "" {
		t.Errorf("a valid address needs no fix: %+v", r)
	}
	if r := Fix("a@gmial.com"); r.Problems != nil || r.Fixed != "" || r.Hint != "did you mean gmail.com?" {
		t.Errorf("a typo is only hinted: %+v", r)
	}
	if r := Fix("a@example,con"); r.Fixed != "a@example.con" || r.Hint != "did you mean example.com?" {
		t.Errorf("tld typo after a fix: %+v", r)
	}
}

// TestFields: e-mail fields of a profile and of a profile inside a reservation, with indexed
// paths; an ALT_EMAIL phone entry counts, a mobile does not.
func TestFields(t *testing.T) {
	doc := `<?xml version="1.0" encoding="UTF-8"?>
<Reservation xmlns="reservation.fidelio.5.0">
  <ResProfiles>
    <ResProfile><Profile>
      <PhoneNumbers>
        <PhoneNumber phoneNumberType="MOBILE"><phoneNumber>+66 1</phoneNumber></PhoneNumber>
        <PhoneNumber phoneNumberType="ALT_EMAIL"><phoneNumber>b@example,com</phoneNumber></PhoneNumber>
      </PhoneNumbers>
      <ElectronicAddresses>
        <ElectronicAddress electronicAddressType="EMAIL"><eAddress>a@example.com</eAddress></ElectronicAddress>
        <ElectronicAddress electronicAddressType="EMAIL"><eAddress></eAddress></ElectronicAddress>
        <ElectronicAddress electronicAddressType="EMAIL"><eAddress>c @x.com</eAddress></ElectronicAddress>
      </ElectronicAddresses>
    </Profile></ResProfile>
  </ResProfiles>
</Reservation>`
	got, err := Fields([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	want := []Field{
		{"ResProfiles[1]/ResProfile[1]/Profile[1]/PhoneNumbers[1]/PhoneNumber[2]/phoneNumber[1]", "b@example,com"},
		{"ResProfiles[1]/ResProfile[1]/Profile[1]/ElectronicAddresses[1]/ElectronicAddress[1]/eAddress[1]", "a@example.com"},
		{"ResProfiles[1]/ResProfile[1]/Profile[1]/ElectronicAddresses[1]/ElectronicAddress[3]/eAddress[1]", "c @x.com"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("fields:\n got %+v\nwant %+v", got, want)
	}
}

func TestPartly(t *testing.T) {
	for in, want := range map[string]string{"ann@example.com": "a***@example.com", "nope": "n***", "": "", "é@x.com": "é***@x.com"} {
		if got := Partly(in); got != want {
			t.Errorf("Partly(%q) = %q, want %q", in, got, want)
		}
	}
}
