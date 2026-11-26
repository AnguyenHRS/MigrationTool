package mask

import (
	"strings"
	"testing"
)

// TestXMLCardsOnly: the full-access view keeps names and e-mails, turns each card block into its
// numbered placeholder and keeps the last 4 digits of a card number found elsewhere.
// 4111111111111111 and 5555555555554444 are industry test numbers.
func TestXMLCardsOnly(t *testing.T) {
	doc := `<Reservation><ResCreditCards><ResCreditCard><CreditCard><creditCardNumber>4111111111111111</creditCardNumber></CreditCard></ResCreditCard></ResCreditCards>` +
		`<nameFirst>Ann</nameFirst><eAddress>ann@example.com</eAddress><comment>card 5555 5555 5555 4444</comment>` +
		`<Profile><CreditCards><CreditCard><creditCardExpire>2030-12</creditCardExpire></CreditCard></CreditCards></Profile></Reservation>`
	got := XMLCardsOnly(doc)
	want := `<Reservation>` + CardPlaceholder(1) + `<nameFirst>Ann</nameFirst><eAddress>ann@example.com</eAddress><comment>card ****4444</comment>` +
		`<Profile>` + CardPlaceholder(2) + `</Profile></Reservation>`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if strings.Contains(XMLCardsOnly("<a><nameFirst>Ann</nameFirst><b>"), "Ann") {
		t.Error("a document that is not well-formed must get the masked view")
	}
}

func TestIsCard(t *testing.T) {
	for _, c := range []struct {
		chain []string
		attr  string
		want  bool
	}{
		{[]string{"Profile", "CreditCards", "CreditCard", "creditCardCode"}, "", true},
		{[]string{"Reservation", "ResCreditCards"}, "", true},
		{[]string{"Profile", "Memberships", "Membership", "nameOnCard"}, "", true},
		{[]string{"Reservation", "RoomStays", "RoomStay", "resCreditCardRPH"}, "", true},
		{[]string{"Profile", "IndividualName", "nameFirst"}, "", false},
		{[]string{"Profile", "ElectronicAddresses", "ElectronicAddress", "eAddress"}, "", false},
	} {
		if got := IsCard(c.chain, c.attr); got != c.want {
			t.Errorf("IsCard(%v) = %v", c.chain, got)
		}
	}
}

func TestCardsKeepsEmails(t *testing.T) {
	if got := Cards("ann@example.com 4111-1111-1111-1111 12345678901234"); got != "ann@example.com ****1111 12345678901234" {
		t.Errorf("Cards: %s", got)
	}
}
