// Package mask removes what an AI agent must not see from OXI XML and from tool output
// (decisions.md, phase 10): card numbers keep their last four digits only (hard rule 2), and
// personal fields (names, contacts, addresses, birth dates, document and membership numbers,
// free text) are replaced. Codes, dates of stay, statuses and record IDs stay readable, so the
// agent can still explain a mapping or a validation problem.
package mask

import (
	"encoding/json"
	"regexp"
	"strings"
)

// Masked replaces a personal value.
const Masked = "«masked»"

// personal are the OXI element names whose text is personal data (from the samples in
// testdata/samples; matched without namespace prefix).
var personal = []string{
	// names
	"nameFirst", "nameSur", "name2", "genericName", "firstName", "lastName", "nameOnCard", "creditCardHolderName",
	// contacts and addresses
	"eAddress", "phoneNumber", "address1", "address2", "address3", "city", "postalCode",
	// identity and accounts
	"dateOfBirth", "docNumber", "accountID", "mfARNumber", "creditCardExpire",
	// free text that may hold any of the above
	"comment", "requestComments", "traceText", "alertDescription", "fbaComments", "udfValue", "mfcancellationComment",
	// staff user names
	"insertUser", "updateUser", "cancelOriginatorCode",
}

var elementRe = func() *regexp.Regexp {
	return regexp.MustCompile(`(<(?:[\w.-]+:)?(` + strings.Join(personal, "|") + `)\b[^>]*[^/>]>|<(?:[\w.-]+:)?(` + strings.Join(personal, "|") + `)>)([^<]*)(</(?:[\w.-]+:)?(?:` + strings.Join(personal, "|") + `)>)`)
}()

// XML masks an OXI document: the text of personal elements is replaced, and any card number
// left anywhere (an element or an attribute) keeps its last four digits only.
func XML(doc string) string {
	doc = elementRe.ReplaceAllStringFunc(doc, func(m string) string {
		sub := elementRe.FindStringSubmatch(m)
		if strings.TrimSpace(sub[4]) == "" {
			return m
		}
		return sub[1] + Masked + sub[5]
	})
	return Text(doc)
}

// panRe finds runs of 13 to 19 digits, optionally split by single spaces or dashes.
var panRe = regexp.MustCompile(`\b\d(?:[ -]?\d){12,18}\b`)

var emailRe = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)

// Text masks free text (tool output, problem texts): card numbers that pass the Luhn check keep
// their last four digits, e-mail addresses are replaced. Other numbers (record IDs) stay.
func Text(s string) string {
	s = panRe.ReplaceAllStringFunc(s, func(m string) string {
		digits := strings.NewReplacer(" ", "", "-", "").Replace(m)
		if !luhn(digits) {
			return m
		}
		return "****" + digits[len(digits)-4:]
	})
	return emailRe.ReplaceAllString(s, Masked)
}

func luhn(d string) bool {
	sum, double := 0, false
	for i := len(d) - 1; i >= 0; i-- {
		n := int(d[i] - '0')
		if double {
			if n *= 2; n > 9 {
				n -= 9
			}
		}
		sum += n
		double = !double
	}
	return sum%10 == 0
}

// personalBlocks are elements whose every field is personal or card data.
var personalBlocks = map[string]bool{
	"CreditCard": true, "CreditCards": true, "ResCreditCard": true, "ResCreditCards": true,
	"IndividualName": true, "PostalAddress": true, "PhoneNumber": true, "ElectronicAddress": true,
	"Document": true, "Documents": true, "ResComment": true, "ReservationAlert": true,
}

// IsPersonal reports whether a field (its element chain from the root, and the attribute name
// or "") is personal or card data: such a field is masked for the agent and may never be
// changed by it (phase 10c).
func IsPersonal(chain []string, attr string) bool {
	for _, n := range chain {
		if personalBlocks[n] {
			return true
		}
	}
	last := attr
	if last == "" && len(chain) > 0 {
		last = chain[len(chain)-1]
	}
	for _, n := range personal {
		if strings.EqualFold(n, last) {
			return true
		}
	}
	return strings.Contains(strings.ToLower(last), "card") || strings.Contains(strings.ToLower(last), "name")
}

// personalKeys are fragments of OHIP JSON keys (lower case) whose values are personal or card
// data (phase 10d): a value is masked when any key on its path holds one, so a whole block
// (customer, addresses, paymentCard, comments) goes at once. Broad on purpose: a code that is
// masked by mistake costs a question, a guest's data sent to the model cannot be taken back.
var personalKeys = []string{
	"name", "card", "email", "phone", "communication", "address", "street", "city", "postal",
	"birth", "document", "identification", "idnumber", "taxid", "membershipid", "incognito",
	"comment", "remark", "trace", "keyword", "udf", "userdefined", "user", "attachment",
}

// JSON masks an OHIP JSON reply: every string or number under a personal key is replaced,
// then Text runs over the result (card numbers and e-mails left anywhere). A body that is not
// JSON is masked as text.
func JSON(body []byte) string {
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		return Text(string(body))
	}
	out, err := json.MarshalIndent(maskValue(v, false), "", "  ")
	if err != nil {
		return Text(string(body))
	}
	return Text(string(out))
}

func maskValue(v any, personal bool) any {
	switch t := v.(type) {
	case map[string]any:
		for k, e := range t {
			t[k] = maskValue(e, personal || isPersonalKey(k))
		}
		return t
	case []any:
		for i, e := range t {
			t[i] = maskValue(e, personal)
		}
		return t
	case string:
		if personal && strings.TrimSpace(t) != "" {
			return Masked
		}
	case float64:
		if personal {
			return Masked
		}
	}
	return v
}

func isPersonalKey(k string) bool {
	k = strings.ToLower(k)
	for _, p := range personalKeys {
		if strings.Contains(k, p) {
			return true
		}
	}
	return false
}
