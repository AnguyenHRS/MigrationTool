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
	return noContent("postDepositPayment")(c.csh.PostDepositPaymentWithBody(ctx, c.cfg.HotelID, reservationID, "application/json", bytes.NewReader(body)))
}

// DepositBody is the postDepositPayment body: the cashier, the cloud payment method, the amount
// in its currency, folio window 1 and the reference and remark that tell it came from V5.
func DepositBody(hotelID, reservationID string, cashierID int, method string, amount float64, currency, reference, remark string) ([]byte, error) {
	type id struct {
		ID   string `json:"id"`
		Type string `json:"type"`
	}
	type money struct {
		Amount       float64 `json:"amount"`
		CurrencyCode string  `json:"currencyCode"`
	}
	var b struct {
		Criteria struct {
			HotelID       string `json:"hotelId"`
			ReservationID id     `json:"reservationId"`
			PaymentMethod struct {
				PaymentMethod string `json:"paymentMethod"`
			} `json:"paymentMethod"`
			PostingAmount    money  `json:"postingAmount"`
			PostingReference string `json:"postingReference"`
			PostingRemark    string `json:"postingRemark,omitempty"`
			FolioWindowNo    int    `json:"folioWindowNo"`
			CashierID        int    `json:"cashierId"`
		} `json:"criteria"`
	}
	b.Criteria.HotelID = hotelID
	b.Criteria.ReservationID = id{reservationID, "Reservation"}
	b.Criteria.PaymentMethod.PaymentMethod = method
	b.Criteria.PostingAmount = money{amount, currency}
	b.Criteria.PostingReference, b.Criteria.PostingRemark, b.Criteria.FolioWindowNo = reference, remark, 1
	b.Criteria.CashierID = cashierID
	return json.Marshal(b)
}
