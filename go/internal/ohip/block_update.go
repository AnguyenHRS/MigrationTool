package ohip

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"oxi2ohip/internal/ohip/gen/blk"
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
	return noContent("putBlock")(c.blk.PutBlockWithBody(ctx, c.cfg.HotelID, blockID, "application/json", bytes.NewReader(body)))
}

// ShiftBlock moves a block to a new start date, keeping its length ({"criteria": {...}}).
func (c *Client) ShiftBlock(ctx context.Context, blockID string, body []byte) error {
	return noContent("putBlockShift")(c.blk.PutBlockShiftWithBody(ctx, c.cfg.HotelID, blockID, "application/json", bytes.NewReader(body)))
}

// UpdatePackage sends a whole package (putPackage), schedules by newTimeSpan with
// adjustOverlappingRange, as Oracle's sample "put Package".
func (c *Client) UpdatePackage(ctx context.Context, code string, body []byte) error {
	return noContent("putPackage")(c.rtp.PutPackageWithBody(ctx, c.cfg.HotelID, code, "application/json", bytes.NewReader(body)))
}
