package transform

// ReservationLinkBody is the postReservationLinks body (phase 24f) in the shape of Oracle's
// sample "post ReservationLinks": the reservations in reservationIdList are linked to
// linkToReservationId, which is also the path's reservation. Fields in sorted key order.
type ReservationLinkBody struct {
	LinkToReservationID TypedID           `json:"linkToReservationId"`
	ReservationIDList   []TypedID         `json:"reservationIdList"`
	ResponseInstruction LinkResponseInstr `json:"responseInstruction"`
}

type LinkResponseInstr struct {
	FetchLinkedReservations bool `json:"fetchLinkedReservations"`
}

// NewReservationLinkBody links reservation id to reservation linkTo (both cloud IDs).
func NewReservationLinkBody(id, linkTo string) ReservationLinkBody {
	return ReservationLinkBody{
		LinkToReservationID: TypedID{ID: linkTo, Type: "Reservation"},
		ReservationIDList:   []TypedID{{ID: id, Type: "Reservation"}},
		ResponseInstruction: LinkResponseInstr{FetchLinkedReservations: true},
	}
}
