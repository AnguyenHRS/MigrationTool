package transform

import (
	"encoding/json"
	"fmt"
)

// Adding one reservation comment or one block note to a record already in OPERA Cloud (phase
// 24c, Update missing data). Each body is the collection's request (Newsamples/PatchingOHIP,
// recorded in docs/ohip-templates/): the comment and the record's id, nothing else of the record,
// so the PUT leaves every other part, the comments already there included, as it is.

// ResCommentAddBody is the putReservation body that adds one comment: the collection's
// "RSVN | Add Internal Comments" / "Add Comments not Internal" (they differ only in internal).
// Fields in sorted key order.
type ResCommentAddBody struct {
	Reservations []ResCommentAddReservation `json:"reservations"`
}

type ResCommentAddReservation struct {
	Comments          []ResCommentAddInfo `json:"comments"`
	HotelID           string              `json:"hotelId"`
	ReservationIDList []TypedID           `json:"reservationIdList"`
}

type ResCommentAddInfo struct {
	Comment ResCommentAdd `json:"comment"`
}

type ResCommentAdd struct {
	Internal             bool        `json:"internal"`
	NotificationLocation string      `json:"notificationLocation"`
	Text                 CommentText `json:"text"`
	Type                 string      `json:"type"`
}

// TypedID is an OHIP id with its type (and context, for blocks).
type TypedID struct {
	ID        string `json:"id"`
	IDContext string `json:"idContext,omitempty"`
	Type      string `json:"type"`
}

// NewResCommentAddBody builds the body for one comment; cloudType and location are resolved
// codes (never "").
func NewResCommentAddBody(hotelID, reservationID, cloudType, location, text string, internal bool) ResCommentAddBody {
	return ResCommentAddBody{Reservations: []ResCommentAddReservation{{
		Comments: []ResCommentAddInfo{{Comment: ResCommentAdd{Internal: internal, NotificationLocation: location, Text: CommentText{Value: text}, Type: cloudType}}},
		HotelID:  hotelID, ReservationIDList: []TypedID{{ID: reservationID, Type: "Reservation"}},
	}}}
}

// ResCommentKey is the content key of a reservation comment: type, location and text, case and
// spaces aside. The same key in the cloud = the same comment.
func ResCommentKey(cloudType, location, text string) string {
	return norm(cloudType) + "|" + norm(location) + "|" + norm(text)
}

// CloudComment is one comment or note a cloud record holds: its id and content key.
type CloudComment struct{ ID, Key string }

// ParseCloudResComments reads the comments of a getReservation reservation
// (ohip.ReservationForUpdate).
func ParseCloudResComments(raw json.RawMessage) ([]CloudComment, error) {
	var r struct {
		Comments []struct {
			Comment ResComment `json:"comment"`
			ID      string     `json:"id"`
		} `json:"comments"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("getReservation answer: %w", err)
	}
	var out []CloudComment
	for _, c := range r.Comments {
		out = append(out, CloudComment{ID: c.ID, Key: ResCommentKey(c.Comment.Type, c.Comment.NotificationLocation, c.Comment.Text.Value)})
	}
	return out, nil
}

// BlockNoteAddBody is the putBlock body that adds one note: the collection's "Blocks | Add
// Internal Notes" (the same as Oracle's sample "put Block (v1) - add notes to a block").
type BlockNoteAddBody struct {
	Blocks []BlockNoteAddBlock `json:"blocks"`
}

type BlockNoteAddBlock struct {
	BlockIDList            []TypedID       `json:"blockIdList"`
	Comments               BlockNoteAddAll `json:"comments"`
	HotelID                string          `json:"hotelId"`
	MarkAsRecentlyAccessed bool            `json:"markAsRecentlyAccessed"`
}

type BlockNoteAddAll struct {
	CommentInfo []BlockNoteAddInfo `json:"commentInfo"`
}

type BlockNoteAddInfo struct {
	Comment BlockNoteAdd `json:"comment"`
}

type BlockNoteAdd struct {
	CommentTitle string      `json:"commentTitle,omitempty"` // never "": left out when V5 has none
	HotelID      string      `json:"hotelId"`
	Internal     bool        `json:"internal"`
	Text         CommentText `json:"text"`
	Type         string      `json:"type"`
}

// NewBlockNoteAddBody builds the body for one block note; cloudType is resolved (never "").
func NewBlockNoteAddBody(hotelID, blockID, cloudType, title, text string) BlockNoteAddBody {
	return BlockNoteAddBody{Blocks: []BlockNoteAddBlock{{
		BlockIDList: []TypedID{{ID: blockID, IDContext: "OPERA", Type: "Block"}},
		Comments: BlockNoteAddAll{CommentInfo: []BlockNoteAddInfo{{Comment: BlockNoteAdd{
			CommentTitle: title, HotelID: hotelID, Internal: true, Text: CommentText{Value: text}, Type: cloudType,
		}}}},
		HotelID: hotelID,
	}}}
}

// ParseCloudBlockNotes reads the notes of a getBlock answer (fetchInstructions Comments); the
// key is NoteKey (type, title, text).
func ParseCloudBlockNotes(raw json.RawMessage) ([]CloudComment, error) {
	var b struct {
		Blocks struct {
			BlockInfo []struct {
				Block struct {
					Comments struct {
						CommentInfo []struct {
							Comment ProfileNote `json:"comment"`
							ID      string      `json:"id"`
						} `json:"commentInfo"`
					} `json:"comments"`
				} `json:"block"`
			} `json:"blockInfo"`
		} `json:"blocks"`
	}
	if err := json.Unmarshal(raw, &b); err != nil {
		return nil, fmt.Errorf("getBlock answer: %w", err)
	}
	if len(b.Blocks.BlockInfo) == 0 {
		return nil, fmt.Errorf("getBlock answer: no block")
	}
	var out []CloudComment
	for _, c := range b.Blocks.BlockInfo[0].Block.Comments.CommentInfo {
		out = append(out, CloudComment{ID: c.ID, Key: NoteKey(c.Comment.Type, c.Comment.CommentTitle, c.Comment.Text.Value)})
	}
	return out, nil
}
