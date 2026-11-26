package oxi

import (
	"bytes"
	"encoding/xml"
	"os"
	"sort"
	"strings"
)

// PackageNS is the namespace of a V5 package export (phase 15, EH samples). Rates embed the
// same element (RatePackage), which is read but not migrated.
const PackageNS = "packages.fidelio.3.0"

// Package is the root of a V5 package file: one package code with its header and its price
// rows (date ranges).
type Package struct {
	XMLName         xml.Name `xml:"Package"`
	Action          string   `xml:"packageAction,attr,omitempty"`   // SYNCHRONIZE in all samples
	CalculationRule string   `xml:"calculationRule,attr,omitempty"` // F, P, A, C, R
	PostingRhythm   string   `xml:"postingRhythm,attr,omitempty"`   // D, A, I, W, V, F, L, M, N, C, P, EA, ED (phase 38e)
	Element         string   `xml:"packageElement,attr,omitempty"`  // ELEMENT, or GROUP (phase 39)
	AddToRateMode   string   `xml:"addToRateMode,attr,omitempty"`   // INCLUDE, SEPARATE, COMBINED

	// Label is the OXI message number from <?Label hotel|PACKAGES|<n>|...?>; 0 when absent. Of
	// several files with one package code the highest wins (decisions.md 2026-10-25).
	Label int64 `xml:"-"`

	HotelCode        string `xml:"hotelCode,omitempty"`
	Code             string `xml:"packageCode,omitempty"`
	Description      string `xml:"packageDescription,omitempty"`
	ShortDescription string `xml:"shortDescription,omitempty"`
	// Members are the element package codes of a package group (packageElement GROUP, phase
	// 39, VPIRH exports); an element package has none.
	Members []string `xml:"packageList"`
	// CustomRhythm and CustomSchedule are the 14 nights of a custom posting schedule (rhythm C
	// or P, phase 38e), one digit per night, 1 = post: VPIRH exports C with both, P with
	// customPostingRhythm only.
	CustomRhythm       string          `xml:"customPostingRhythm,omitempty"`
	CustomSchedule     string          `xml:"PostingRhythmAttributes>customPostingSchedule,omitempty"`
	ForecastGroup      string          `xml:"forecastGroup,omitempty"`
	PrintSeparately    string          `xml:"printSeperately,omitempty"` // sic
	AddToRate          string          `xml:"addToRate,omitempty"`
	TransactionCode    string          `xml:"departmentCode,omitempty"`
	AlternateCodes     []string        `xml:"alternateDepartmentCodes"`
	Price              string          `xml:"price,omitempty"`
	Allowance          string          `xml:"posAllowance,omitempty"`
	TaxIncluded        string          `xml:"taxIncluded,omitempty"`
	OverageCode        string          `xml:"overageDepartmentCode,omitempty"`
	OverageTaxIncluded string          `xml:"overageTaxIncluded,omitempty"`
	IsAllowance        string          `xml:"allowance,omitempty"`
	ProfitCode         string          `xml:"profitDepartmentCode,omitempty"`
	LossCode           string          `xml:"lossDepartmentCode,omitempty"`
	CurrencyCode       string          `xml:"currencyCode,omitempty"`
	SellSeparate       string          `xml:"sellSeparate,omitempty"`
	PostNextDay        string          `xml:"postNextDay,omitempty"`
	Details            []PackageDetail `xml:"PackageDetails>PackageDetail"`
	// Inactive are the V5 inactive price rows. They are migrated only when the export has no
	// PackageDetails: then they are the package's Details and FromInactive is set (phase 39d,
	// user 2026-11-26, VPIRH CHEGDC-EV). Otherwise they are not migrated.
	Inactive           []PackageDetail `xml:"InactivePackageDetails>PackageTieredDetail>PackageDetail"`
	FromInactive       bool            `xml:"-"`
	Catering           string          `xml:"cateringPackage,omitempty"`
	Redemption         string          `xml:"redemption,omitempty"`
	ForecastNextDay    string          `xml:"forecastNextDay,omitempty"`
	OverrideFixedRate  string          `xml:"overrideFixedRate,omitempty"`
	HasInactiveDetails string          `xml:"containsInactiveDetails,omitempty"`
	HasInventoryItems  string          `xml:"hasInvItems,omitempty"`
}

// PackageDetail is one V5 price row: a date range with its unit price, allowance and points.
type PackageDetail struct {
	Start string `xml:"startDate,omitempty"`
	End   string `xml:"endDate,omitempty"`
	Price string `xml:"price,omitempty"`
	// Bucket2Price and Bucket3Price are the prices of the second and third child age groups of
	// a Child package (VPIRH); Price is the first (phase 38d, decisions.md 2026-11-24).
	Bucket2Price string `xml:"bucket2Price,omitempty"`
	Bucket3Price string `xml:"bucket3Price,omitempty"`
	Allowance    string `xml:"posAllowance,omitempty"`
	Points       string `xml:"points,omitempty"`
}

// PackageFile is a parsed package file with its path, for LatestPackages.
type PackageFile struct {
	Path    string
	Package *Package
}

// LatestPackages keeps, per package code, the file with the highest OXI label, as LatestRates
// does for rates. It returns the kept files sorted by code and the superseded ones by path.
func LatestPackages(files []PackageFile) (latest, superseded []PackageFile) {
	best := map[string]PackageFile{}
	for _, f := range files {
		cur, ok := best[f.Package.Code]
		switch {
		case !ok:
			best[f.Package.Code] = f
		case f.Package.Label > cur.Package.Label || (f.Package.Label == cur.Package.Label && f.Path > cur.Path):
			superseded = append(superseded, cur)
			best[f.Package.Code] = f
		default:
			superseded = append(superseded, f)
		}
	}
	for _, f := range best {
		latest = append(latest, f)
	}
	sort.Slice(latest, func(i, j int) bool { return latest[i].Package.Code < latest[j].Package.Code })
	sort.Slice(superseded, func(i, j int) bool { return superseded[i].Path < superseded[j].Path })
	return latest, superseded
}

// useInactiveDetails makes the inactive price rows the package's details when it has no
// active ones (phase 39d), so every reader of Details (transform, preflight) sees the same.
func (p *Package) useInactiveDetails() {
	if len(p.Details) == 0 && len(p.Inactive) > 0 {
		p.Details, p.FromInactive = p.Inactive, true
	}
}

// IsGroup reports whether the package is a V5 package group (members, no prices).
func (p *Package) IsGroup() bool {
	return strings.EqualFold(strings.TrimSpace(p.Element), "GROUP")
}

// IsPackageFile reports whether a file's root element is a V5 package, without parsing the
// rest, so the orchestrator can pick package files out of a folder as it does restrictions.
func IsPackageFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	data, err := readAll(f)
	if err != nil {
		return false
	}
	root, err := rootElement(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
	return err == nil && root.Local == "Package" && root.Space == PackageNS
}
