package ohip

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"oxi2ohip/internal/ohip/gen/blk"
	"oxi2ohip/internal/ohip/gen/rsv"
)

// Block and package update (phase 19e): putBlock (header fields), putBlockShift (start date
// moved), getBlock (read before and back after); putPackage. Operations in
// docs/ohip-operations.md; specs blk.json and rtp.json.

// BlockRead is a cloud block as getBlock returns it: the fields a block update sends or
// compares. Raw keeps the whole answer for `block show`-style output.
type BlockRead struct {
	Code             string
	Name             string
	Start, End       string // timeSpan startDate, endDate (YYYY-MM-DD)
	Status           string // blockStatus.bookingStatus.status.code
	Market           string
	Source           string
	ReservationType  string
	Currency         string
	CutOffDays       *int
	InventoryControl string
	RatePlans        []string
}

// ReadBlock reads one block by its cloud ID; nil when OPERA Cloud has no such block.
func (c *Client) ReadBlock(ctx context.Context, blockID string) (*BlockRead, error) {
	const op = "getBlock"
	var body struct {
		Blocks struct {
			BlockInfo []struct {
				Block struct {
					BlockDetails struct {
						BlockCode string `json:"blockCode"`
						BlockName string `json:"blockName"`
						TimeSpan  struct {
							StartDate string `json:"startDate"`
							EndDate   string `json:"endDate"`
						} `json:"timeSpan"`
						BlockStatus struct {
							BookingStatus struct {
								Status struct {
									Code string `json:"code"`
								} `json:"status"`
							} `json:"bookingStatus"`
						} `json:"blockStatus"`
						MarketCode struct {
							MarketCode string `json:"marketCode"`
						} `json:"marketCode"`
						SourceOfSale struct {
							SourceCode struct {
								SourceCode string `json:"sourceCode"`
							} `json:"sourceCode"`
						} `json:"sourceOfSale"`
						ReservationType struct {
							ReservationType string `json:"reservationType"`
						} `json:"reservationType"`
						CurrencyCode string `json:"currencyCode"`
					} `json:"blockDetails"`
					ReservationDetails struct {
						CutOffDays       *int   `json:"cutOffDays"`
						InventoryControl string `json:"inventoryControl"`
						RatePlanCode     []struct {
							RatePlanCode string `json:"ratePlanCode"`
						} `json:"ratePlanCode"`
					} `json:"reservationDetails"`
				} `json:"block"`
			} `json:"blockInfo"`
		} `json:"blocks"`
	}
	fetch := []blk.GetBlockParamsFetchInstructions{blk.GetBlockParamsFetchInstructionsBlock}
	no := false
	err := decode(op, &body)(c.blk.GetBlock(ctx, c.cfg.HotelID, blockID, &blk.GetBlockParams{FetchInstructions: &fetch, MarkAsRecentlyAccessed: &no}))
	var he *HTTPError
	if errors.As(err, &he) && he.Status == http.StatusNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(body.Blocks.BlockInfo) == 0 {
		return nil, nil
	}
	b := body.Blocks.BlockInfo[0].Block
	d, r := b.BlockDetails, b.ReservationDetails
	out := &BlockRead{Code: d.BlockCode, Name: d.BlockName, Start: d.TimeSpan.StartDate, End: d.TimeSpan.EndDate,
		Status: d.BlockStatus.BookingStatus.Status.Code, Market: d.MarketCode.MarketCode, Source: d.SourceOfSale.SourceCode.SourceCode,
		ReservationType: d.ReservationType.ReservationType, Currency: d.CurrencyCode, CutOffDays: r.CutOffDays, InventoryControl: r.InventoryControl}
	for _, rp := range r.RatePlanCode {
		out.RatePlans = append(out.RatePlans, rp.RatePlanCode)
	}
	return out, nil
}

// ReadBlockRaw is getBlock as OPERA returns it (read only, for the UAT checks of 19e).
func (c *Client) ReadBlockRaw(ctx context.Context, blockID string) (json.RawMessage, error) {
	var body json.RawMessage
	fetch := []blk.GetBlockParamsFetchInstructions{blk.GetBlockParamsFetchInstructionsBlock}
	no := false
	err := decode("getBlock", &body)(c.blk.GetBlock(ctx, c.cfg.HotelID, blockID, &blk.GetBlockParams{FetchInstructions: &fetch, MarkAsRecentlyAccessed: &no}))
	return body, err
}

// UpdateBlock sends header fields of a block ({"blocks": [{blockIdList, hotelId, ...}]}).
func (c *Client) UpdateBlock(ctx context.Context, blockID string, body []byte) error {
	ctx = tagged(ctx, "putBlock", body, blockID)
	return noContent("putBlock")(c.blk.PutBlockWithBody(ctx, c.cfg.HotelID, blockID, "application/json", bytes.NewReader(body)))
}

// ShiftBlock moves a block to a new start date, keeping its length ({"criteria": {...}}).
func (c *Client) ShiftBlock(ctx context.Context, blockID string, body []byte) error {
	ctx = tagged(ctx, "putBlockShift", body, blockID)
	return noContent("putBlockShift")(c.blk.PutBlockShiftWithBody(ctx, c.cfg.HotelID, blockID, "application/json", bytes.NewReader(body)))
}

// UpdatePackage sends a whole package (putPackage), schedules by newTimeSpan with
// adjustOverlappingRange, as Oracle's sample "put Package".
func (c *Client) UpdatePackage(ctx context.Context, code string, body []byte) error {
	ctx = tagged(ctx, "putPackage", body, code)
	return noContent("putPackage")(c.rtp.PutPackageWithBody(ctx, c.cfg.HotelID, code, "application/json", bytes.NewReader(body)))
}

// BlockReservation is one reservation linked to a block (getHotelReservations by blockIds).
type BlockReservation struct {
	ID     string // cloud reservation ID
	Status string // reservationStatus
}

// blockReservationPages bounds the search: 20 results a page (searchLimit), so up to 1,000.
const blockReservationPages = 50

// BlockReservations lists the reservations of a block (getHotelReservations with blockIds),
// page by page. Phase 19f: OPERA Cloud does not shift a block that holds reservations
// (BLK11043), so the tool unlinks its own first.
func (c *Client) BlockReservations(ctx context.Context, blockID string) ([]BlockReservation, error) {
	const op = "getHotelReservations"
	ids, limit := []string{blockID}, searchLimit
	var out []BlockReservation
	for page := 0; page < blockReservationPages; page++ {
		offset := page * limit
		p := &rsv.GetHotelReservationsParams{BlockIds: &ids, Limit: &limit, Offset: &offset}
		var body struct {
			Reservations *struct {
				ReservationInfo []struct {
					ReservationIDList []idEntry `json:"reservationIdList"`
					ReservationStatus string    `json:"reservationStatus"`
				} `json:"reservationInfo"`
				HasMore bool `json:"hasMore"`
			} `json:"reservations"`
		}
		resp, err := c.rsv.GetHotelReservations(ctx, c.cfg.HotelID, p)
		if resp != nil && resp.StatusCode == http.StatusNoContent {
			resp.Body.Close()
			return out, nil
		}
		if err := decode(op, &body)(resp, err); err != nil {
			return nil, err
		}
		if body.Reservations == nil {
			return out, nil
		}
		for _, ri := range body.Reservations.ReservationInfo {
			for _, e := range ri.ReservationIDList {
				if strings.EqualFold(e.Type, "Reservation") && e.ID != "" {
					out = append(out, BlockReservation{ID: e.ID, Status: ri.ReservationStatus})
					break
				}
			}
		}
		if !body.Reservations.HasMore && len(body.Reservations.ReservationInfo) < limit {
			return out, nil
		}
	}
	return nil, fmt.Errorf("%s: block %s has more than %d reservations", op, blockID, blockReservationPages*searchLimit)
}

// BlockComments is getBlock with the block's notes (fetchInstructions Comments), raw, for the
// Update missing data block note (phase 24c; transform.ParseCloudBlockNotes).
func (c *Client) BlockComments(ctx context.Context, blockID string) (json.RawMessage, error) {
	var body json.RawMessage
	fetch := []blk.GetBlockParamsFetchInstructions{blk.GetBlockParamsFetchInstructionsBlock, blk.GetBlockParamsFetchInstructionsComments}
	no := false
	err := decode("getBlock", &body)(c.blk.GetBlock(ctx, c.cfg.HotelID, blockID, &blk.GetBlockParams{FetchInstructions: &fetch, MarkAsRecentlyAccessed: &no}))
	return body, err
}

// AddBlockNote sends one note-add putBlock (transform.BlockNoteAddBody, phase 24c). The body
// holds the note text and is never logged.
// It adds: a lost answer is not repeated (NoRepeat).
func (c *Client) AddBlockNote(ctx context.Context, blockID string, body []byte) error {
	return c.UpdateBlock(NoRepeat(ctx), blockID, body)
}
