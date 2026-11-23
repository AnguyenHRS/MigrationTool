package ohip

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"oxi2ohip/internal/ohip/gen/crm"
	"oxi2ohip/internal/ohip/gen/fofcfg"
)

// Stay records (phase 12): a V5 stay goes to its profile's stay history with postStayRecord.
// Operations in docs/ohip-operations.md; specs crm.json, fofcfg.json.

// StayHit is a stay record as OPERA Cloud lists it.
type StayHit struct {
	ID           string // stay record ID
	Confirmation string // the confirmation number posted (V5 reservation ID)
	Arrival      string
	Departure    string
	Status       string
}

// statsSpan is the longest stayFrom..stayTo span getProfileStatistics allows (90 days).
const statsSpan = 89 * 24 * time.Hour

// CreateStayRecord posts a stay record. It returns the ID of a numeric Location header, else
// "" with no error: UAT answered 201 with a Location ending in "v1" (2026-10-24), so the caller
// finds the new record with FindStayRecords.
func (c *Client) CreateStayRecord(ctx context.Context, body []byte) (string, error) {
	ctx = tagged(ctx, "postStayRecord", body, "")
	const op = "postStayRecord"
	resp, err := c.crm.PostStayRecordWithBody(ctx, "application/json", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("%s: %w", op, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", &HTTPError{Op: op, Status: resp.StatusCode, Detail: problemText(raw)}
	}
	id := idFromLocation(resp.Header.Get("Location"))
	if strings.Trim(id, "0123456789") != "" {
		id = ""
	}
	return id, nil
}

// FindStayRecords lists the stay records of a profile at this hotel that start on arrival
// (getProfileStatistics, reportType ProfileStayRecords), for the duplicate check before a post.
func (c *Client) FindStayRecords(ctx context.Context, profileID, arrival string) ([]StayHit, error) {
	const op = "getProfileStatistics"
	from, err := time.Parse(time.DateOnly, arrival)
	if err != nil {
		return nil, fmt.Errorf("%s: arrival %q: %w", op, arrival, err)
	}
	to := from.Add(statsSpan)
	p := &crm.GetProfileStatisticsParams{
		ProfileId: []string{profileID}, HotelIds: []string{c.cfg.HotelID},
		ReportType: crm.GetProfileStatisticsParamsReportTypeProfileStayRecords,
		StayFrom:   &openapi_types.Date{Time: from}, StayTo: &openapi_types.Date{Time: to},
	}
	var body struct {
		ProfileStatistic struct {
			StayStatisticsDetailList []struct {
				StayDetail stayDetail `json:"stayDetail"`
			} `json:"stayStatisticsDetailList"`
		} `json:"profileStatistic"`
	}
	resp, err := c.crm.GetProfileStatistics(ctx, p)
	if resp != nil && resp.StatusCode == http.StatusNoContent {
		resp.Body.Close()
		return nil, nil
	}
	if err := decode(op, &body)(resp, err); err != nil {
		return nil, err
	}
	var out []StayHit
	for _, d := range body.ProfileStatistic.StayStatisticsDetailList {
		if h := d.StayDetail.hit(); h.Arrival == arrival {
			out = append(out, h)
		}
	}
	return out, nil
}

// GetStayRecord reads one stay record back (getStayRecordDetail).
func (c *Client) GetStayRecord(ctx context.Context, id string) (StayHit, error) {
	var body struct {
		StayDetail stayDetail `json:"stayDetail"`
	}
	if err := decode("getStayRecordDetail", &body)(c.crm.GetStayRecordDetail(ctx, id, nil)); err != nil {
		return StayHit{}, err
	}
	h := body.StayDetail.hit()
	if h.ID == "" {
		h.ID = id
	}
	return h, nil
}

// stayDetail is the part of crm.json stayDetailType we read.
type stayDetail struct {
	StayRecordID struct {
		ID string `json:"id"`
	} `json:"stayRecordId"`
	ReservationIDList []idEntry `json:"reservationIdList"`
	RoomStay          struct {
		ArrivalDate   string `json:"arrivalDate"`
		DepartureDate string `json:"departureDate"`
	} `json:"roomStay"`
	ReservationStatus string `json:"reservationStatus"`
}

func (d stayDetail) hit() StayHit {
	h := StayHit{ID: d.StayRecordID.ID, Arrival: firstN10(d.RoomStay.ArrivalDate), Departure: firstN10(d.RoomStay.DepartureDate), Status: d.ReservationStatus}
	for _, id := range d.ReservationIDList {
		if strings.EqualFold(id.Type, "Confirmation") || h.Confirmation == "" {
			h.Confirmation = id.ID
		}
	}
	return h
}

func firstN10(s string) string {
	if len(s) > 10 {
		return s[:10]
	}
	return s
}

// GetProfileRevenueBuckets returns the hotel's revenue bucket codes of bucket type PROFILE,
// the buckets a stay record's revenue goes to (RevenueBucketCodesMapping).
func (c *Client) GetProfileRevenueBuckets(ctx context.Context) ([]ListItem, error) {
	var body struct {
		RevenueBucketCodes []struct {
			Code              *string `json:"code"`
			Description       *string `json:"description"`
			RevenueBucketType string  `json:"revenueBucketType"`
		} `json:"revenueBucketCodes"`
	}
	params := &fofcfg.GetRevenueBucketCodesParams{HotelIds: []string{c.cfg.HotelID}}
	if err := decode("getRevenueBucketCodes", &body)(c.fofcfg.GetRevenueBucketCodes(ctx, params)); err != nil {
		return nil, err
	}
	var out []ListItem
	for _, b := range body.RevenueBucketCodes {
		if strings.EqualFold(b.RevenueBucketType, "PROFILE") {
			out = appendItem(out, b.Code, b.Description, "")
		}
	}
	return out, nil
}
