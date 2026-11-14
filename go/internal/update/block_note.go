package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"

	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// BlockNoteCloud is what the block-note field needs from OPERA Cloud (*ohip.Client).
type BlockNoteCloud interface {
	BlockComments(ctx context.Context, blockID string) (json.RawMessage, error)
	AddBlockNote(ctx context.Context, blockID string, body []byte) error
}

// BlockNote adds one block note per CSV line (phase 24c). Notes are a list: a line is Done only
// when the block holds a note of the same type, title and text; any other note is added, one at
// a time, never Differs. The body is the collection's request "Blocks | Add Internal Notes" (the
// same as Oracle's sample). The note type goes through the optional BlockNoteTypesMapping: a
// folder without it sends the same code when OPERA Cloud's block note types (catalogue list
// noteTypesBlock, department BOOKING) hold it; anything else is an error (hard rule 1).
var BlockNote = Field{
	Name: "block-note", Title: "Block note", Group: "Block",
	Entity: store.EntityBlock, Operation: "putBlock",
	Columns: []Column{
		{Name: "BLOCK_CODE", Required: true, Aliases: []string{"V5_BLOCK_CODE"}, Example: "GRP2611",
			Help: "V5 block code; the OPERA Cloud block is the one the migration posted it to"},
		{Name: "NOTE_CODE", Required: true, Mapping: mapping.BlockNoteTypeFile + ".json", Example: "GEN",
			Help: "V5 note type, mapped to the OPERA Cloud block note type (the same code when the mapping file has none)"},
		{Name: "NOTE_TITLE", Example: "Rooming list", Help: "note title; may be empty"},
		{Name: "NOTES", Required: true, Example: "Rooming list due 14 days before arrival", Help: "the note text"},
	},
	Parse: parseBlockNote,
	Read: func(ctx context.Context, cloud any, id string) ([]CloudItem, error) {
		c, ok := cloud.(BlockNoteCloud)
		if !ok {
			return nil, errors.New("block-note: the client cannot read blocks")
		}
		raw, err := c.BlockComments(ctx, id)
		if err != nil {
			return nil, err
		}
		cs, err := transform.ParseCloudBlockNotes(raw)
		return cloudItems(cs), err
	},
	Body: func(env Env, id string, it Item) (Request, error) {
		d, ok := it.Data.(noteData)
		if !ok {
			return Request{}, errors.New("block-note: no note on this line")
		}
		b, err := json.Marshal(transform.NewBlockNoteAddBody(env.HotelID, id, d.Type, d.Title, d.Text))
		if err != nil {
			return Request{}, err
		}
		return Request{Method: "PUT", Operation: "putBlock", Path: "/blk/v1/hotels/" + env.HotelID + "/blocks/" + id, Body: b}, nil
	},
	Send: func(ctx context.Context, cloud any, id string, body []byte) error {
		c, ok := cloud.(BlockNoteCloud)
		if !ok {
			return errors.New("block-note: the client cannot change blocks")
		}
		return c.AddBlockNote(ctx, id, body)
	},
}

func parseBlockNote(env Env, row csvin.Row) (Item, string, error) {
	v5, title, text := row.Get("NOTE_CODE"), row.Get("NOTE_TITLE"), row.Get("NOTES")
	switch {
	case v5 == "":
		return Item{}, "", errors.New("NOTE_CODE is empty")
	case text == "":
		return Item{}, "", errors.New("NOTES is empty")
	case utf8.RuneCountInString(title) > noteTitleMax:
		return Item{}, "", fmt.Errorf("NOTE_TITLE is longer than %d characters", noteTitleMax)
	}
	code, err := env.Resolver.Code(mapping.BlockNoteTypeFile, v5)
	if err != nil {
		return Item{}, v5, fmt.Errorf("NOTE_CODE: %w", err)
	}
	label := code
	if title != "" {
		label += " / " + title
	}
	return Item{Key: transform.NoteKey(code, title, text), Label: label, Data: noteData{code, title, text}}, "", nil
}
