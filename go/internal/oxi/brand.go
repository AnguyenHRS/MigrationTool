package oxi

import "strings"

// Card brands as OPERA Cloud's cardType takes them (cardTypeType in rsv.json, sent upper case
// as in the hotel's working request, decisions.md 2026-11-25). A hotel's payment method code
// (PLVA, ECMC, JB) is no brand: OPERA Cloud refuses the body (OPERAWS-GEN01242).
var brandCodes = map[string]string{
	"VA": "VA", "MC": "MC", "AX": "AX", "JC": "JC", "DC": "DC", "DS": "DS", "CU": "CU",
	"EC": "MC", // Eurocard is Mastercard
	"UP": "CU", // UnionPay
}

// CardBrand gives the brand of a full card number from its first digits (the issuer
// identification number); "" when the number has no known brand or is not all digits.
func CardBrand(number string) string {
	n := strings.NewReplacer(" ", "", "-", "").Replace(number)
	if len(n) < 6 || strings.Trim(n, "0123456789") != "" {
		return ""
	}
	p2, p3, p4 := atoi(n[:2]), atoi(n[:3]), atoi(n[:4])
	switch {
	case n[0] == '4':
		return "VA"
	case p2 == 34 || p2 == 37:
		return "AX"
	case p2 >= 51 && p2 <= 55, p4 >= 2221 && p4 <= 2720:
		return "MC"
	case p4 >= 3528 && p4 <= 3589:
		return "JC"
	case p3 >= 300 && p3 <= 305, p3 == 309, p2 == 36, p2 == 38, p2 == 39:
		return "DC"
	case p4 == 6011, p3 >= 644 && p3 <= 649, p2 == 65:
		return "DS"
	case p2 == 62:
		return "CU"
	}
	return ""
}

// BrandOfCode gives the brand a card type or payment method code stands for when the code is
// itself a brand (VA, MC, EC, ...); "" for a hotel's own code such as PLVA or VAW.
func BrandOfCode(code string) string {
	return brandCodes[strings.ToUpper(strings.TrimSpace(code))]
}

// Brands are the cardType values OPERA Cloud takes, in the order error texts list them.
var Brands = []string{"VA", "MC", "AX", "JC", "DC", "DS", "CU"}

// CardTypes are the values of OPERA Cloud's cardType (cardTypeType in rsv.json), upper case as
// the tool sends them: the setting overwriteCardType must be one of them (phase 39d).
var CardTypes = []string{"AB", "AM", "AX", "CB", "DC", "DS", "DT", "EC", "ER", "JC", "JL", "MC", "NB", "SO", "ST", "SW", "VA", "XY", "ZZ", "CP", "CU"}

// IsBrand tells whether code is one of Brands (exactly, upper case): the values the setting
// cardBrands may hold.
func IsBrand(code string) bool {
	for _, b := range Brands {
		if code == b {
			return true
		}
	}
	return false
}

// BrandOf gives the brand of a V5 card type: the code itself when it is a brand (BrandOfCode),
// else the hotel's own table (setting cardBrands, phase 39a: VAW -> VA), keys matched upper case
// and trimmed; "" when neither knows it. A brand code is never overridden by the table.
func BrandOf(code string, hotel map[string]string) string {
	if b := BrandOfCode(code); b != "" {
		return b
	}
	key := strings.ToUpper(strings.TrimSpace(code))
	if key == "" {
		return ""
	}
	for k, v := range hotel {
		if strings.ToUpper(strings.TrimSpace(k)) == key {
			return v
		}
	}
	return ""
}

func atoi(s string) int {
	v := 0
	for i := 0; i < len(s); i++ {
		v = v*10 + int(s[i]-'0')
	}
	return v
}
