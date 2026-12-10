package transform

import (
	"strings"
	"time"

	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/oxi"
)

// Phase 59g (docs/update-consistency-review.md U5; decisions.md 2026-12-06 (2), option 2 of Q3):
// a block in OPERA Cloud that V5 cancels, loses or refuses after the load is moved to that status
// in OPERA Cloud by the update. V5 sends it as a new version of the block with
// inventoryBlockStatusType="CANCEL", the V5 status (CLX, LOS) and the reason (cancelCode,
// cancelDescription, cancelDate); the grid figures stay in the export (user's sample
// Newsamples/Block_Cancelled). The status's type in OPERA Cloud (Cancel, Lost, Refused) decides,
// as for a block that is not migrated at all (phase 28b).

// BlockCancel is what the update sends for a block cancelled, lost or refused in V5.
type BlockCancel struct {
	Status string // cloud status entered (CXL, LOS, RGT)
	Type   string // its room status type in OPERA Cloud: Cancel, Lost or Refused
	Reason string // cloud block cancellation reason; "" when the export has no cancelCode
	Info   string // V5 cancelDescription, sent as cancellationInfo
}

// BlockCancelOf gives the cancel of a V5 block whose status maps to a Cancel, Lost or Refused
// status in OPERA Cloud; nil when it maps to another status (or the catalogue does not give the
// status's type). A V5 cancelCode that resolves to no cloud block cancellation reason is an error
// (CLAUDE.md rule 1): nothing is sent with an empty reason. A block whose last night is before the
// business date is history and gets no cancel (nil, a warning), as it gets no update.
func BlockCancelOf(x *oxi.Block, opt BlockOptions) (*BlockCancel, []Problem) {
	status, typ := blockStatusType(x, opt)
	if !skippedStatusTypes[typ] {
		return nil, nil
	}
	b := &builder{res: opt.Resolver}
	if x.TimeSpan != nil && opt.BusinessDate != "" {
		if start, nights, ok := b.spanMin("BlockTimeSpan", x.TimeSpan, 0); ok {
			last := start.AddDate(0, 0, max(nights-1, 0)).Format(time.DateOnly)
			if last < opt.BusinessDate {
				b.ps.add(SeverityWarning, "BlockTimeSpan", "", "block ended on "+last+", before the business date "+opt.BusinessDate+": not cancelled in OPERA Cloud")
				return nil, b.ps
			}
		}
	}
	c := &BlockCancel{Status: status, Type: typ, Info: b.textField("cancelDescription", x.CancelDescription, 2000)}
	if code := trim(x.CancelCode); code != "" {
		c.Reason = b.code(mapping.BlockCancellationReasonFile, "cancelCode", code, SeverityError)
	}
	return c, b.ps
}

// BlockCancelled reports whether the export is a block cancelled, lost or refused in V5 that the
// update cancels (BlockCancelOf would give a cancel).
func BlockCancelled(x *oxi.Block, opt BlockOptions) bool {
	_, typ := blockStatusType(x, opt)
	return skippedStatusTypes[typ]
}

// BlockCancelRequest is the putBlockStatus body of a cancel, lost or refused status, as Oracle's
// sample "put Block Status DEF to CXL" (oracle-hospitality-property collection): the sample's
// keys, with cancelAllPMReservations false (user, 2026-12-09: the tool never cancels what V5 did
// not send) and no overbooking or warning override.
type BlockCancelRequest struct {
	ChangeBlockStatus BlockCancelStatus `json:"changeBlockStatus"`
	VerificationOnly  bool              `json:"verificationOnly"`
}

type BlockCancelStatus struct {
	BlockID                          IDRef                     `json:"blockId"`
	CancelAllPMReservations          bool                      `json:"cancelAllPMReservations"`
	CancellationDetails              *BlockCancellationDetails `json:"cancellationDetails,omitempty"`
	CurrentBlockStatus               string                    `json:"currentBlockStatus"`
	HotelID                          string                    `json:"hotelId"`
	NewBlockStatus                   string                    `json:"newBlockStatus"`
	OverbookAll                      bool                      `json:"overbookAll"`
	OverrideEventsProcessingWarnings bool                      `json:"overrideEventsProcessingWarnings"`
	ReservationType                  string                    `json:"reservationType,omitempty"`
}

// BlockCancellationDetails holds the reason; absent values are left out, never sent empty.
type BlockCancellationDetails struct {
	CancellationCode *CodeRef `json:"cancellationCode,omitempty"`
	CancellationInfo string   `json:"cancellationInfo,omitempty"`
}

// Request builds the putBlockStatus body for a block now in status from, with its reservation
// type in OPERA Cloud (getBlock; Oracle's sample sends the block's type).
func (c BlockCancel) Request(hotelID, blockID, from, reservationType string) BlockCancelRequest {
	s := BlockCancelStatus{
		BlockID: IDRef{ID: blockID, Type: "Block"}, CurrentBlockStatus: from, HotelID: hotelID,
		NewBlockStatus: c.Status, ReservationType: reservationType,
	}
	if c.Reason != "" || c.Info != "" {
		d := &BlockCancellationDetails{CancellationInfo: c.Info}
		if c.Reason != "" {
			d.CancellationCode = &CodeRef{Code: c.Reason}
		}
		s.CancellationDetails = d
	}
	return BlockCancelRequest{ChangeBlockStatus: s}
}

// BlockCancelHop checks that OPERA Cloud's status flow lets a block go from its status straight
// to the cancel status. A longer way would need the reservation type of every status on it, and
// is left to the hotel (an error naming the way). Without a flow the one call is tried, as 28a
// does. "" when the call may be sent.
func BlockCancelHop(opt BlockOptions, from, to string) string {
	if opt.Resolver.Catalogue == nil {
		return ""
	}
	flow := opt.Resolver.Catalogue.BlockStatusFlow()
	if flow == nil {
		return ""
	}
	path, ok := StatusPath(flow, from, to)
	switch {
	case !ok:
		return "OPERA Cloud's block status flow has no way from " + from + " to " + to + " (" + from + " -> " + strings.Join(flowNext(flow, from), ", ") + ")"
	case len(path) > 1:
		return "OPERA Cloud's block status flow goes from " + from + " to " + to + " only through " + strings.Join(path[:len(path)-1], ", ")
	}
	return ""
}

// Has reports whether a cloud status is cancelled, lost or refused already (nothing to send).
func (c BlockCancel) Has(opt BlockOptions, cloudStatus string) bool {
	if strings.EqualFold(cloudStatus, c.Status) {
		return true
	}
	if cat := opt.Resolver.Catalogue; cat != nil {
		return skippedStatusTypes[cat.BlockStatusType(strings.ToUpper(strings.TrimSpace(cloudStatus)))]
	}
	return false
}
