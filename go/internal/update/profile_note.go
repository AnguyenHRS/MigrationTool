package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"

	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// ProfileNoteCloud is what the profile-note field needs from OPERA Cloud (*ohip.Client).
type ProfileNoteCloud interface {
	ProfileForUpdate(ctx context.Context, id string) (json.RawMessage, error)
	AddProfileNote(ctx context.Context, profileID string, body []byte) error
}

const mapProfileNote = "CommentTypeProfileMapping"

// noteTitleMax is crm.json's commentTitle limit.
const noteTitleMax = 4000

// noteData is a parsed profile-note line.
type noteData struct{ Type, Title, Text string }

// ProfileNote adds one profile note per CSV line (phase 24a). Notes are a list: a line is Done
// only when the profile holds a note of the same type, title and text; any other note is added,
// one at a time (user, 2026-11-14), never Differs.
var ProfileNote = Field{
	Name: "profile-note", Title: "Profile note", Group: "Profile",
	Entity: store.EntityProfile, Operation: "putProfile",
	Columns: []Column{
		{Name: "NAME_ID", Required: true, Aliases: []string{"V5_PROFILE_ID", "PROFILE_ID"}, Example: "29464",
			Help: "V5 profile ID (NAME_ID); the OPERA Cloud profile is the one the migration posted it to"},
		{Name: "NOTE_CODE", Required: true, Mapping: mapProfileNote + ".json", Example: "GEN",
			Help: "V5 note type, mapped to the OPERA Cloud profile note type"},
		{Name: "NOTE_TITLE", Example: "Allergy", Help: "note title; may be empty"},
		{Name: "NOTES", Required: true, Example: "Guest is allergic to feathers", Help: "the note text"},
	},
	Parse: parseProfileNote,
	Read:  readProfileNotes,
	Body:  profileNoteBody,
	Send: func(ctx context.Context, cloud any, id string, body []byte) error {
		c, ok := cloud.(ProfileNoteCloud)
		if !ok {
			return errors.New("profile-note: the client cannot change profiles")
		}
		return c.AddProfileNote(ctx, id, body)
	},
}

func parseProfileNote(env Env, row csvin.Row) (Item, string, error) {
	v5, title, text := row.Get("NOTE_CODE"), row.Get("NOTE_TITLE"), row.Get("NOTES")
	switch {
	case v5 == "":
		return Item{}, "", errors.New("NOTE_CODE is empty")
	case text == "":
		return Item{}, "", errors.New("NOTES is empty")
	case utf8.RuneCountInString(title) > noteTitleMax:
		return Item{}, "", fmt.Errorf("NOTE_TITLE is longer than %d characters", noteTitleMax)
	}
	code, err := env.Resolver.Code(mapProfileNote, v5)
	if err != nil {
		return Item{}, v5, fmt.Errorf("NOTE_CODE: %w", err)
	}
	label := code
	if title != "" {
		label += " / " + title
	}
	return Item{Key: transform.NoteKey(code, title, text), Label: label, Data: noteData{code, title, text}}, "", nil
}

func readProfileNotes(ctx context.Context, cloud any, id string) ([]CloudItem, error) {
	c, ok := cloud.(ProfileNoteCloud)
	if !ok {
		return nil, errors.New("profile-note: the client cannot read profiles")
	}
	raw, err := c.ProfileForUpdate(ctx, id)
	if err != nil {
		return nil, err
	}
	p, err := transform.ParseCloudProfile(raw)
	if err != nil {
		return nil, err
	}
	var out []CloudItem
	for _, n := range p.Records[transform.KindComment] {
		out = append(out, CloudItem{ID: n.ID, Key: transform.CloudNoteKey(n)})
	}
	return out, nil
}

func profileNoteBody(env Env, id string, it Item) (Request, error) {
	d, ok := it.Data.(noteData)
	if !ok {
		return Request{}, errors.New("profile-note: no note on this line")
	}
	b, err := json.Marshal(transform.NewNoteAddBody(env.HotelID, d.Type, d.Title, d.Text))
	if err != nil {
		return Request{}, err
	}
	return Request{Method: "PUT", Operation: "putProfile", Path: "/crm/v1/profiles/" + id, Body: b}, nil
}
