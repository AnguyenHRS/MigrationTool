package ohip

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"oxi2ohip/internal/ohip/gen/csh"
	"oxi2ohip/internal/ohip/gen/rsv"
)

// InHouseInRoom returns the IDs of the reservations in house in a room (getHotelReservations
// with roomId and searchType InHouse); the guest ledger falls back to it when the V5 export has
// no reservation ID.
func (c *Client) InHouseInRoom(ctx context.Context, room string) ([]string, error) {
	const op = "getHotelReservations"
	search, limit := rsv.GetHotelReservationsParamsSearchTypeInHouse, searchLimit
	p := &rsv.GetHotelReservationsParams{RoomId: &room, SearchType: &search, Limit: &limit}
	var body struct {
		Reservations *struct {
			ReservationInfo []struct {
				ReservationIDList []idEntry `json:"reservationIdList"`
				RoomStay          struct {
					RoomID string `json:"roomId"`
				} `json:"roomStay"`
			} `json:"reservationInfo"`
		} `json:"reservations"`
	}
	resp, err := c.rsv.GetHotelReservations(ctx, c.cfg.HotelID, p)
	if resp != nil && resp.StatusCode == http.StatusNoContent {
		resp.Body.Close()
		return nil, nil
	}
	if err := decode(op, &body)(resp, err); err != nil {
		return nil, err
	}
	if body.Reservations == nil {
		return nil, nil
	}
	var out []string
	for _, ri := range body.Reservations.ReservationInfo {
		// A filter the server ignored cannot pass for a match: a result shows its room.
		if ri.RoomStay.RoomID != "" && ri.RoomStay.RoomID != room {
			continue
		}
		for _, e := range ri.ReservationIDList {
			if strings.EqualFold(e.Type, "Reservation") && e.ID != "" {
				out = append(out, e.ID)
				break
			}
		}
	}
	return out, nil
}

// Posting is one folio posting of a reservation (getGuestsTransactions).
type Posting struct {
	Window          int
	Reference       string
	TransactionCode string
	Amount          float64 // postedAmount
	Type            string  // Revenue, Payment, ...
}

// GuestPostings returns the postings of a reservation whose reference starts with prefix
// (getGuestsTransactions), so the guest ledger finds its own MIG-GL postings again. The
// references are trimmed: UAT stores "MIG-GL UAT16D/2 " with a trailing space. The postings are
// filtered here, not with referenceNumberWildCard, which UAT refuses (HTTP 413 for "MIG-GL*",
// 2026-10-26). Postings already on a folio or an AR invoice are asked for too (phase 62a): the
// spec has a switch for each, and the postings of a guest who has checked out may be there.
func (c *Client) GuestPostings(ctx context.Context, reservationID, prefix string) ([]Posting, error) {
	const op = "getGuestsTransactions"
	yes := true
	p := &csh.GetGuestsTransactionsParams{ReservationList: []string{reservationID},
		IncludeTransactionsWithFolioNo: &yes, IncludeTransactionsWithARInvoiceNo: &yes}
	type money struct {
		Amount float64 `json:"amount"`
	}
	var body struct {
		ReservationFolioInformation []struct {
			FolioWindows []struct {
				FolioWindowNo int `json:"folioWindowNo"`
				Folios        []struct {
					Postings []struct {
						Reference       string `json:"reference"`
						TransactionCode string `json:"transactionCode"`
						FolioWindowNo   int    `json:"folioWindowNo"`
						PostedAmount    money  `json:"postedAmount"`
						TransactionType string `json:"transactionType"`
					} `json:"postings"`
				} `json:"folios"`
			} `json:"folioWindows"`
		} `json:"reservationFolioInformation"`
	}
	found, err := decodeOptional(op, &body)(c.csh.GetGuestsTransactions(ctx, c.cfg.HotelID, p))
	if err != nil || !found {
		return nil, err
	}
	var out []Posting
	for _, rf := range body.ReservationFolioInformation {
		for _, w := range rf.FolioWindows {
			for _, f := range w.Folios {
				for _, ps := range f.Postings {
					ref := strings.TrimSpace(ps.Reference)
					if !strings.HasPrefix(ref, strings.TrimSpace(prefix)) {
						continue
					}
					win := ps.FolioWindowNo
					if win == 0 {
						win = w.FolioWindowNo
					}
					out = append(out, Posting{Window: win, Reference: ref, TransactionCode: ps.TransactionCode,
						Amount: ps.PostedAmount.Amount, Type: ps.TransactionType})
				}
			}
		}
	}
	return out, nil
}

// PostCharge posts the charge of ChargeBody on a reservation (postBillingCharges).
func (c *Client) PostCharge(ctx context.Context, reservationID string, body []byte) error {
	ctx = tagged(ctx, "postBillingCharges", body, reservationID)
	return noContent("postBillingCharges")(c.csh.PostBillingChargesWithBody(ctx, c.cfg.HotelID, reservationID, "application/json", bytes.NewReader(body)))
}

// PostPayment posts the payment of PaymentBody on a reservation (postBillingPayment).
func (c *Client) PostPayment(ctx context.Context, reservationID string, body []byte) error {
	ctx = tagged(ctx, "postBillingPayment", body, reservationID)
	return noContent("postBillingPayment")(c.csh.PostBillingPaymentWithBody(ctx, c.cfg.HotelID, reservationID, "application/json", bytes.NewReader(body)))
}

// LedgerPosting is what a guest-ledger line posts: on one folio window, under the cashier, with
// the reference that finds it again.
type LedgerPosting struct {
	HotelID, ReservationID string
	CashierID              int
	Window                 int
	Amount                 float64 // with its sign: a guest-ledger credit is a negative charge
	Currency               string
	Reference, Remark      string
}

type ledgerID struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

type ledgerMoney struct {
	Amount       float64 `json:"amount"`
	CurrencyCode string  `json:"currencyCode"`
}

// ChargeBody is the postBillingCharges body, as the hotel's working template (2026-10-26):
// `charges` is ONE object, not the array the spec shows (UAT answered HTTP 500 OPERAWS-ODE09997
// to the array three times, for codes 9451 and 4003, while the same reservation took a payment);
// the reservation with idContext OPERA, postIt false, the remark = the reference, and a numeric
// transaction code sent as a number.
func ChargeBody(p LedgerPosting, transactionCode string) ([]byte, error) {
	type charge struct {
		PostingQuantity          int             `json:"postingQuantity"`
		UsePackageAllowance      bool            `json:"usePackageAllowance"`
		Price                    ledgerMoney     `json:"price"`
		PostingReference         string          `json:"postingReference"`
		PostingRemark            string          `json:"postingRemark"`
		FolioWindowNo            int             `json:"folioWindowNo"`
		TransactionCode          json.RawMessage `json:"transactionCode"`
		ApplyRoutingInstructions bool            `json:"applyRoutingInstructions"`
	}
	type reservation struct {
		IDContext string `json:"idContext"`
		ID        string `json:"id"`
		Type      string `json:"type"`
	}
	var b struct {
		Criteria struct {
			Charges       charge      `json:"charges"`
			ReservationID reservation `json:"reservationId"`
			CashierID     int         `json:"cashierId"`
			HotelID       string      `json:"hotelId"`
			PostIt        bool        `json:"postIt"`
		} `json:"criteria"`
	}
	code, err := json.Marshal(transactionCode)
	if _, nerr := strconv.Atoi(transactionCode); nerr == nil {
		code, err = []byte(transactionCode), nil
	}
	if err != nil {
		return nil, err
	}
	c := &b.Criteria
	c.Charges = charge{PostingQuantity: 1, Price: ledgerMoney{p.Amount, p.Currency}, PostingReference: p.Reference,
		PostingRemark: p.Reference, FolioWindowNo: p.Window, TransactionCode: code}
	c.ReservationID = reservation{"OPERA", p.ReservationID, "Reservation"}
	c.CashierID, c.HotelID = p.CashierID, p.HotelID
	return json.Marshal(b)
}

// PaymentBody is the postBillingPayment body: one payment (a credit on the folio window) with
// the payment method.
func PaymentBody(p LedgerPosting, method string) ([]byte, error) {
	var b struct {
		Criteria struct {
			HotelID       string   `json:"hotelId"`
			ReservationID ledgerID `json:"reservationId"`
			CashierID     int      `json:"cashierId"`
			PaymentMethod struct {
				PaymentMethod string `json:"paymentMethod"`
				FolioView     int    `json:"folioView"`
			} `json:"paymentMethod"`
			PostingAmount    ledgerMoney `json:"postingAmount"`
			PostingReference string      `json:"postingReference"`
			PostingRemark    string      `json:"postingRemark,omitempty"`
			FolioWindowNo    int         `json:"folioWindowNo"`
			Action           string      `json:"action"`
		} `json:"criteria"`
	}
	c := &b.Criteria
	c.HotelID, c.CashierID, c.ReservationID = p.HotelID, p.CashierID, ledgerID{p.ReservationID, "Reservation"}
	c.PaymentMethod.PaymentMethod, c.PaymentMethod.FolioView = method, p.Window
	c.PostingAmount = ledgerMoney{p.Amount, p.Currency}
	c.PostingReference, c.PostingRemark, c.FolioWindowNo, c.Action = p.Reference, p.Remark, p.Window, "Billing"
	return json.Marshal(b)
}
