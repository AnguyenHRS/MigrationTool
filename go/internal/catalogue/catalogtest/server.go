// Package catalogtest is a fake OHIP for the reference-list calls, for tests only. Every
// list returns a few codes; Hits counts the calls per path so tests can prove each list is
// loaded once per run (known bug 7). Only GET routes and the token POST exist: a write would
// get a 405 and fail the test.
package catalogtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// HotelID is the hotel the fake serves.
const HotelID = "AJM"

// Generic are the lists of getListOfValues by name.
var Generic = map[string][]string{
	"AddressTypes":           {"BUSINESS", "HOME"},
	"BlockOwners":            {"OWN1"},
	"CancellationReasons":    {"CXL", "WEATHER"},
	"CommunicationTypeEmail": {"EMAIL"},
	"Departments":            {"FO", "HK"},
	"GuaranteeCodes":         {"DCCG", "HOLD"},
	"IdentificationTypes":    {"IDC", "PASS"},
	"LanguageCodes":          {"E", "EN"},
	"MarketCodes":            {"CORP", "LEI"},
	"MembershipLevels":       {"GOLD"},
	"MembershipTypes":        {"ONYXRWD"},
	"PhoneTypes":             {"BUSINESS", "MOBILE"},
	"SourceCodes":            {"WEB"},
	"VIPStatuses":            {"VIP1"},
}

// LevelsOf are the membership levels per membership type (getListOfValues MembershipLevels
// with parameterName=MembershipType).
var LevelsOf = map[string][]string{"ONYXRWD": {"GOLD"}}

// OtherPropertyDepartments is what getListOfValues Departments returns without
// parameterName=HotelCode: another property's departments, as UAT answers (ORS). The hotel's
// own are Generic["Departments"].
var OtherPropertyDepartments = []string{"EXEC", "SALE"}

// Hotel are the hotel-level LOVs by path segment.
var Hotel = map[string][]string{
	"commissionCode":           {"10%"},
	"invItemsClasses":          {"HK"},
	"paymentMethods":           {"CA", "VA"},
	"paymentTypes":             {"CASH"},
	"rateCategories":           {"BAR"},
	"ratePlans":                {"BAR1", "RACK"},
	"reservationStatusesHotel": {"RESERVED"},
	"resortRateClasses":        {"STD"},
	"roomTypes":                {"DLX", "STD"},
	"rooms":                    {"101", "102"},
	"transactionCodes":         {"1000"},
	"transportTypesHotel":      {"CAR"},
}

// ItemCodes are the inventory items sellable on reservations (inv getItemInventory with
// sellInReservation=true), the source of the catalogue list itemCodes.
var ItemCodes = []string{"CRIB"}

// ItemsAvailable is the count of every item on every date the availability check reads.
var ItemsAvailable = 99

// InactiveMarketCode is returned with active=false and must not reach the catalogue.
const InactiveMarketCode = "OLDMKT"

// Server is the fake. FailPath, when set, answers 500 on that path.
type Server struct {
	FailPath string
	mu       sync.Mutex
	hits     map[string]int
}

// Hits returns the number of calls per path.
func (s *Server) Hits() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]int{}
	for k, v := range s.hits {
		out[k] = v
	}
	return out
}

// Paths returns every path the fake served, sorted.
func (s *Server) Paths() []string {
	var out []string
	for p := range s.Hits() {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// Handler returns the routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	route := func(pattern string, body func(r *http.Request) any) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			s.mu.Lock()
			if s.hits == nil {
				s.hits = map[string]int{}
			}
			key := r.URL.Path
			if v := r.URL.Query().Get("parameterValue"); v != "" {
				key += "?parameterValue=" + v // a filtered read (levels of one membership type) counts apart
			}
			s.hits[key]++
			s.mu.Unlock()
			if s.FailPath != "" && r.URL.Path == s.FailPath {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusInternalServerError)
				fmt.Fprint(w, `{"title":"Internal error","status":500}`)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(body(r))
		})
	}

	route("POST /oauth/v1/tokens", func(*http.Request) any {
		return map[string]any{"access_token": "tok", "expires_in": 3600}
	})
	route("GET /lov/v1/listOfValues/{name}", func(r *http.Request) any {
		name := r.PathValue("name")
		body := lovBody(Generic[name])
		if name == "MembershipLevels" && r.URL.Query().Get("parameterName") == "MembershipType" {
			body = lovBody(LevelsOf[r.URL.Query().Get("parameterValue")])
		}
		if name == "Departments" && (r.URL.Query().Get("parameterName") != "HotelCode" || r.URL.Query().Get("parameterValue") != HotelID) {
			body = lovBody(OtherPropertyDepartments)
		}
		if name == "MarketCodes" {
			items := body["listOfValues"].(map[string]any)["items"].([]map[string]any)
			body["listOfValues"].(map[string]any)["items"] = append(items, map[string]any{"code": InactiveMarketCode, "active": false})
		}
		return body
	})
	for list, codes := range Hotel {
		route("GET /lov/v1/listOfValues/hotels/"+HotelID+"/"+list, func(*http.Request) any { return lovBody(codes) })
	}
	route("GET /inv/v1/hotels/"+HotelID+"/itemInventory", func(r *http.Request) any {
		// With itemCode: those items, ItemsAvailable of each on every date (availability check);
		// without: the items sellable on reservations (catalogue list itemCodes).
		q := r.URL.Query()
		if q.Get("sellInReservation") != "true" {
			return map[string]any{} // as UAT: no items without it
		}
		codes := q["itemCode"]
		if len(codes) == 0 {
			codes = ItemCodes
		}
		var days []map[string]any
		start, err1 := time.Parse(time.DateOnly, q.Get("startDate"))
		end, err2 := time.Parse(time.DateOnly, q.Get("endDate"))
		for d := start; err1 == nil && err2 == nil && !d.After(end); d = d.AddDate(0, 0, 1) {
			days = append(days, map[string]any{"date": d.Format(time.DateOnly), "total": ItemsAvailable, "available": ItemsAvailable})
		}
		var items []map[string]any
		for _, c := range codes {
			items = append(items, map[string]any{"code": c, "name": c + " item", "inventories": days})
		}
		return map[string]any{"itemsInventory": items}
	})
	route("GET /lov/v1/listOfValues/hotels/"+HotelID+"/includeInactive/N/sourceGroups", func(*http.Request) any {
		return lovBody([]string{"DIR"})
	})
	route("GET /lov/v1/listOfValues/departments/{dept}/noteTypes", func(r *http.Request) any {
		return lovBody([]string{strings.ToUpper(r.PathValue("dept")[:3]), "GEN"})
	})
	route("GET /crm/config/v1/keywordTypes", func(*http.Request) any {
		return map[string]any{"keywordTypes": []map[string]any{{"code": "MASTER_ACCOUNT", "description": map[string]any{"defaultText": "Corporate Agreement Account number"}}}}
	})
	route("GET /lov/v1/listOfValues/hotels/"+HotelID+"/bankAccounts", func(*http.Request) any {
		return lovBody([]string{"44331"})
	})
	route("GET /crm/config/v1/relationships", func(*http.Request) any {
		return map[string]any{"profileLinks": []map[string]any{
			{"fromType": "COMPANY", "fromCode": "ACCOUNT", "fromDescription": "Employer", "toType": "D", "toCode": "CONTACT", "toDescription": "Employee"},
			{"fromType": "COMPANY", "fromCode": "C-MASTER", "fromDescription": "Company Master", "toType": "COMPANY", "toCode": "C-SUB", "toDescription": "Company Subsidiary"},
		}}
	})
	route("GET /crm/config/v1/hotels/"+HotelID+"/preferences", func(*http.Request) any {
		// NS is in two groups on purpose (known bug 5).
		return map[string]any{"hotelPreferences": []map[string]any{
			{"code": "NS", "description": "Non smoking", "preferenceGroup": "SMOKING"},
			{"code": "NS", "description": "Non smoking", "preferenceGroup": "SPECIALS"},
			{"code": "HF", "description": "High floor", "preferenceGroup": "FLOOR"},
		}}
	})
	route("GET /crm/config/v1/preferences", func(*http.Request) any {
		// Global flags of the template preferences: NS/SPECIALS global, HF not; NS/SMOKING has
		// no template preference, so its flag stays unknown.
		return map[string]any{"templatePreferences": []map[string]any{
			{"code": "NS", "preferenceGroup": "SPECIALS", "global": true},
			{"code": "HF", "preferenceGroup": "FLOOR", "global": false},
		}}
	})
	route("GET /crm/config/v1/profileRestrictionReasons", func(*http.Request) any {
		return map[string]any{"profileRestrictionReasons": []map[string]any{{"code": "FRAUD", "description": map[string]any{"defaultText": "Fraud"}}}}
	})
	route("GET /rsv/config/v1/hotels/"+HotelID+"/alertCodes", func(*http.Request) any {
		return map[string]any{"alerts": []map[string]any{{"code": "VIP", "description": "VIP guest"}}}
	})
	route("GET /rsv/config/v1/depositpolicies", func(r *http.Request) any {
		// Two pages, to exercise paging.
		if r.URL.Query().Get("pageNumber") == "2" {
			return map[string]any{"depositPolicies": map[string]any{"hasMore": false, "depositPolicies": []map[string]any{
				{"hotelId": HotelID, "depositPolicy": []map[string]any{{"policyCode": "DEP2", "description": "Page 2"}}}}}}
		}
		return map[string]any{"depositPolicies": map[string]any{"hasMore": true, "depositPolicies": []map[string]any{
			{"hotelId": HotelID, "depositPolicy": []map[string]any{
				{"policyCode": "DEP1", "description": "Page 1"},
				{"policyCode": "DEPOLD", "description": "Inactive", "inactive": true}}}}}}
	})
	route("GET /rsv/config/v1/cancelpolicies", func(*http.Request) any {
		return map[string]any{"cancelPenalties": map[string]any{"hasMore": false, "cancelPenalties": []map[string]any{
			{"hotelId": HotelID, "cancelPenaltyConfig": []map[string]any{{"policyCode": "CXL24", "penaltyDescription": "24h",
				// UAT's date format, not RFC 3339: must not break the list.
				"deadline": map[string]any{"absoluteDeadline": "2023-02-17 16:00:00.0"}}}}}}}
	})
	route("GET /rtp/v1/ratePlans", func(r *http.Request) any {
		// Without includeInactive only the rates on sale, as UAT; PROMO has ended, SUMMER has
		// not started (phase 61a).
		var rates []map[string]any
		for _, c := range Hotel["ratePlans"] {
			rates = append(rates, map[string]any{"ratePlanCode": c, "primaryDetails": map[string]any{"startSellDate": "2020-01-01", "endSellDate": "2050-12-31"}})
		}
		if r.URL.Query().Get("includeInactive") == "true" {
			rates = append(rates,
				map[string]any{"ratePlanCode": "PROMO", "primaryDetails": map[string]any{"description": map[string]any{"defaultText": "Old promotion"}, "startSellDate": "2025-03-01", "endSellDate": "2025-03-31"}},
				map[string]any{"ratePlanCode": "SUMMER", "primaryDetails": map[string]any{"startSellDate": "2030-06-01"}})
		}
		return map[string]any{"ratePlanShortInfoList": map[string]any{"hasMore": false, "totalResults": len(rates), "offset": 100, "limit": 100, "ratePlanShortInfo": rates}}
	})
	route("GET /rtp/v1/packages", func(*http.Request) any {
		return map[string]any{"packageCodesList": map[string]any{"hasMore": false, "packageCodes": []map[string]any{
			{"hotelId": HotelID, "packageCodeInfo": []map[string]any{{"code": "BRKF", "description": "Breakfast"}}}}}}
	})
	route("GET /fof/config/v1/revenueBucketCodes", func(*http.Request) any {
		return map[string]any{"revenueBucketCodes": []map[string]any{
			{"code": "RM", "description": "Rooms", "revenueBucketType": "PROFILE"},
			{"code": "BFRW", "description": "Balance forward", "revenueBucketType": "OWNER"},
		}}
	})
	route("GET /fof/config/v1/revenueBucketTypes", func(*http.Request) any {
		return map[string]any{"revenueBucketTypes": []map[string]any{{"code": "ROOM", "description": "Room revenue"}}}
	})
	route("GET /blk/config/v1/blockRateOverrideReasons", func(*http.Request) any {
		return map[string]any{"blockRateOverrideReasons": []map[string]any{{"code": "NEG", "description": map[string]any{"defaultText": "Negotiated"}}}}
	})
	route("GET /blk/config/v1/blockCancellationReasons", func(*http.Request) any {
		return map[string]any{"blockCancellationReasons": []map[string]any{{"code": "CLI", "description": map[string]any{"defaultText": "Client unresponsive"}}}}
	})
	route("GET /blk/config/v1/blockStatusCodes/nextStatusCodes", func(*http.Request) any {
		return map[string]any{"blockStatusCodeMasterList": []map[string]any{
			{"status": map[string]any{"code": "DEF", "description": "Definite"}},
			{"status": map[string]any{"code": "INQ", "description": "Inquiry"}}}}
	})
	return mux
}

func lovBody(codes []string) map[string]any {
	items := []map[string]any{}
	for _, c := range codes {
		items = append(items, map[string]any{"code": c, "description": c + " description", "active": true})
	}
	return map[string]any{"listOfValues": map[string]any{"items": items}}
}
