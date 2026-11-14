package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// ReservationCommentCloud is what the reservation-comment field needs from OPERA Cloud
// (*ohip.Client).
type ReservationCommentCloud interface {
	ReservationForUpdate(ctx context.Context, reservationID string) (json.RawMessage, error)
	AddReservationComment(ctx context.Context, reservationID string, body []byte) error
}

const (
	mapResCommentType = "CommentTypesMapping"
	mapResCommentLoc  = "CommentLocationTypesMapping"
)

type resCommentData struct {
	Type, Location, Text string
	Internal             bool
}

// ReservationComment adds one reservation comment per CSV line (phase 24c). Comments are a list:
// a line is Done only when the reservation holds a comment of the same type, location and text;
// any other comment is added, one at a time, never Differs. The body is the collection's
// request (decisions.md 2026-11-14): type from COMMENT_TYPE (CommentTypesMapping), location from
// NOTIFICATION_LOCATION (CommentLocationTypesMapping), or from COMMENT_TYPE through the same file
// when it is empty, as the migration does; INTERNAL_YN Y or empty = internal, N = not.
var ReservationComment = Field{
	Name: "reservation-comment", Title: "Reservation comment", Group: "Reservation",
	Entity: store.EntityReservation, Operation: "putReservation",
	Columns: []Column{
		{Name: "RESV_NAME_ID", Required: true, Aliases: []string{"V5_RESERVATION_ID", "RESERVATION_ID"}, Example: "1234567",
			Help: "V5 reservation ID (RESV_NAME_ID); the OPERA Cloud reservation is the one the migration posted it to"},
		{Name: "COMMENT_TYPE", Required: true, Mapping: mapResCommentType + ".json", Example: "RESERVATION",
			Help: "V5 comment type, mapped to the OPERA Cloud reservation note type"},
		{Name: "NOTIFICATION_LOCATION", Mapping: mapResCommentLoc + ".json", Example: "RESERVATION",
			Help: "where the comment shows; empty = from the comment type, as the migration does"},
		{Name: "INTERNAL_YN", Example: "Y", Help: "Y or empty = internal comment, N = not internal"},
		{Name: "COMMENTS", Required: true, Example: "Late arrival, keep the room", Help: "the comment text"},
	},
	Parse: parseResComment,
	Read: func(ctx context.Context, cloud any, id string) ([]CloudItem, error) {
		c, ok := cloud.(ReservationCommentCloud)
		if !ok {
			return nil, errors.New("reservation-comment: the client cannot read reservations")
		}
		raw, err := c.ReservationForUpdate(ctx, id)
		if err != nil {
			return nil, err
		}
		cs, err := transform.ParseCloudResComments(raw)
		return cloudItems(cs), err
	},
	Body: func(env Env, id string, it Item) (Request, error) {
		d, ok := it.Data.(resCommentData)
		if !ok {
			return Request{}, errors.New("reservation-comment: no comment on this line")
		}
		b, err := json.Marshal(transform.NewResCommentAddBody(env.HotelID, id, d.Type, d.Location, d.Text, d.Internal))
		if err != nil {
			return Request{}, err
		}
		return Request{Method: "PUT", Operation: "putReservation", Path: "/rsv/v1/hotels/" + env.HotelID + "/reservations/" + id, Body: b}, nil
	},
	Send: func(ctx context.Context, cloud any, id string, body []byte) error {
		c, ok := cloud.(ReservationCommentCloud)
		if !ok {
			return errors.New("reservation-comment: the client cannot change reservations")
		}
		return c.AddReservationComment(ctx, id, body)
	},
}

func parseResComment(env Env, row csvin.Row) (Item, string, error) {
	v5, loc, yn, text := row.Get("COMMENT_TYPE"), row.Get("NOTIFICATION_LOCATION"), row.Get("INTERNAL_YN"), row.Get("COMMENTS")
	switch {
	case v5 == "":
		return Item{}, "", errors.New("COMMENT_TYPE is empty")
	case text == "":
		return Item{}, "", errors.New("COMMENTS is empty")
	}
	internal := true
	switch strings.ToUpper(yn) {
	case "", "Y":
	case "N":
		internal = false
	default:
		return Item{}, yn, fmt.Errorf("INTERNAL_YN is %q: Y, N or empty", yn)
	}
	typ, err := env.Resolver.Code(mapResCommentType, v5)
	if err != nil {
		return Item{}, v5, fmt.Errorf("COMMENT_TYPE: %w", err)
	}
	column, from := "NOTIFICATION_LOCATION", loc
	if loc == "" {
		column, from = "COMMENT_TYPE (as location)", v5
	}
	location, err := env.Resolver.Code(mapResCommentLoc, from)
	if err != nil {
		return Item{}, from, fmt.Errorf("%s: %w", column, err)
	}
	label := typ + " @ " + location
	if !internal {
		label += ", not internal"
	}
	return Item{Key: transform.ResCommentKey(typ, location, text), Label: label, Data: resCommentData{typ, location, text, internal}}, "", nil
}

// cloudItems turns cloud comments into the engine's items.
func cloudItems(cs []transform.CloudComment) []CloudItem {
	var out []CloudItem
	for _, c := range cs {
		out = append(out, CloudItem{ID: c.ID, Key: c.Key})
	}
	return out
}
