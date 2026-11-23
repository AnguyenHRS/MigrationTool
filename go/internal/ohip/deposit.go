package ohip

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"oxi2ohip/internal/ohip/gen/rsv"
)

// Deposit is what the deposit ledger needs of a cloud reservation (getReservation).
type Deposit struct {
	Paid     float64 // cashiering.revenuesAndBalances.totalDepositPaid.amount (0 when none)
	Currency string  // the reservation's currency ("" when the answer shows none)
	Arrival  string  // roomStay.arrivalDate
}

// DepositState reads the deposit already paid on a cloud reservation, its currency and its
// arrival (getReservation with TotalDepositPaid and RevenuesAndBalances).
func (c *Client) DepositState(ctx context.Context, reservationID string) (Deposit, error) {
	const op = "getReservation"
	type money struct {
		Amount       float64 `json:"amount"`
		CurrencyCode string  `json:"currencyCode"`
	}
	fetch := []rsv.GetReservationParamsFetchInstructions{
		rsv.GetReservationParamsFetchInstructionsReservation,
		rsv.GetReservationParamsFetchInstructionsTotalDepositPaid,
		rsv.GetReservationParamsFetchInstructionsRevenuesAndBalances,
	}
	var body struct {
		Reservations struct {
			Reservation []struct {
				RoomStay struct {
					ArrivalDate string `json:"arrivalDate"`
					Total       money  `json:"total"`
					RoomRates   []struct {
						Total money `json:"total"`
					} `json:"roomRates"`
				} `json:"roomStay"`
				Cashiering struct {
					RevenuesAndBalances struct {
						TotalDepositPaid money `json:"totalDepositPaid"`
						Balance          money `json:"balance"`
					} `json:"revenuesAndBalances"`
				} `json:"cashiering"`
			} `json:"reservation"`
		} `json:"reservations"`
	}
	if err := decode(op, &body)(c.rsv.GetReservation(ctx, c.cfg.HotelID, reservationID, &rsv.GetReservationParams{FetchInstructions: &fetch})); err != nil {
		return Deposit{}, err
	}
	if len(body.Reservations.Reservation) == 0 {
		return Deposit{}, fmt.Errorf("%s: reservation %s not in the answer", op, reservationID)
	}
	r := body.Reservations.Reservation[0]
	rb := r.Cashiering.RevenuesAndBalances
	out := Deposit{Paid: rb.TotalDepositPaid.Amount, Arrival: dateOnly(r.RoomStay.ArrivalDate)}
	// The first currency the answer shows: the stay's total, a rate's total, then the balances.
	currencies := []string{r.RoomStay.Total.CurrencyCode}
	for _, rr := range r.RoomStay.RoomRates {
		currencies = append(currencies, rr.Total.CurrencyCode)
	}
	currencies = append(currencies, rb.TotalDepositPaid.CurrencyCode, rb.Balance.CurrencyCode)
	for _, cur := range currencies {
		if cur != "" {
			out.Currency = cur
			break
		}
	}
	return out, nil
}

// PostDeposit posts a deposit payment on a cloud reservation (postDepositPayment) with the body
// of DepositBody.
func (c *Client) PostDeposit(ctx context.Context, reservationID string, body []byte) error {
	ctx = tagged(ctx, "postDepositPayment", body, reservationID)
	return noContent("postDepositPayment")(c.csh.PostDepositPaymentWithBody(ctx, c.cfg.HotelID, reservationID, "application/json", bytes.NewReader(body)))
}

// DepositBody is the postDepositPayment body, as the hotel's template (2026-10-26): the payment
// method on folio view 1, updateReservationPaymentMethod false (the reservation keeps its own
// method), the amount in its currency, the reference, the remark that tells it came from V5 and
// the cashier. The hotel and the reservation are in the path only; hotelID and reservationID stay
// in the signature for the callers.
func DepositBody(hotelID, reservationID string, cashierID int, method string, amount float64, currency, reference, remark string) ([]byte, error) {
	type money struct {
		Amount       float64 `json:"amount"`
		CurrencyCode string  `json:"currencyCode"`
	}
	var b struct {
		Criteria struct {
			UpdateReservationPaymentMethod bool `json:"updateReservationPaymentMethod"`
			PaymentMethod                  struct {
				PaymentMethod string `json:"paymentMethod"`
				FolioView     int    `json:"folioView"`
			} `json:"paymentMethod"`
			PostingAmount    money  `json:"postingAmount"`
			PostingReference string `json:"postingReference"`
			PostingRemark    string `json:"postingRemark,omitempty"`
			CashierID        int    `json:"cashierId"`
		} `json:"criteria"`
	}
	c := &b.Criteria
	c.PaymentMethod.PaymentMethod, c.PaymentMethod.FolioView = method, 1
	c.PostingAmount = money{amount, currency}
	c.PostingReference, c.PostingRemark, c.CashierID = reference, remark, cashierID
	return json.Marshal(b)
}
