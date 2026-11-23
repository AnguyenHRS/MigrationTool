package ohip

import (
	"bytes"
	"context"
	"fmt"
	"io"

	"oxi2ohip/internal/ohip/gen/crm"
)

// KeywordKey is one keyword on a cloud profile: keyword type and value.
type KeywordKey struct {
	Type    string
	Keyword string
}

// ProfileKeywords reads the keywords of a cloud profile (getProfile with fetchInstructions
// Keyword), for the duplicate check before the keyword putProfile and the read-back after it.
func (c *Client) ProfileKeywords(ctx context.Context, profileID string) ([]KeywordKey, error) {
	const op = "getProfile"
	fetch := []crm.GetProfileParamsFetchInstructions{crm.GetProfileParamsFetchInstructionsProfile, crm.GetProfileParamsFetchInstructionsKeyword}
	hotel := c.cfg.HotelID
	var body struct {
		ProfileDetails struct {
			Keywords struct {
				Keyword []struct {
					Type    string `json:"type"`
					Keyword string `json:"keyword"`
				} `json:"keyword"`
			} `json:"keywords"`
		} `json:"profileDetails"`
	}
	if err := decode(op, &body)(c.crm.GetProfile(ctx, profileID, &crm.GetProfileParams{HotelId: &hotel, FetchInstructions: &fetch})); err != nil {
		return nil, err
	}
	var out []KeywordKey
	for _, k := range body.ProfileDetails.Keywords.Keyword {
		out = append(out, KeywordKey{Type: k.Type, Keyword: k.Keyword})
	}
	return out, nil
}

// AddProfileKeywords sends one keyword putProfile (transform.KeywordsBody).
// It adds: a lost answer is not repeated (NoRepeat); the caller reads the keywords first.
func (c *Client) AddProfileKeywords(ctx context.Context, profileID string, body []byte) error {
	return c.putProfile(NoRepeat(ctx), profileID, body)
}

// RemoveProfileKeywords sends one keyword-removal putProfile (transform.RemoveKeywordsBody,
// phase 22c).
func (c *Client) RemoveProfileKeywords(ctx context.Context, profileID string, body []byte) error {
	return c.putProfile(ctx, profileID, body)
}

// UpdateProfile sends one profile-update putProfile (transform.PutProfileBody, phase 19b):
// either the whole V5 profile with the cloud ids of its sub-records, or the removal of
// changed notes. The body is never logged.
func (c *Client) UpdateProfile(ctx context.Context, profileID string, body []byte) error {
	return c.putProfile(ctx, profileID, body)
}

// AddProfileNote sends one note-add putProfile (transform.NoteAddBody, phase 24a). The body
// holds the note text and is never logged.
// It adds: a lost answer is not repeated (NoRepeat).
func (c *Client) AddProfileNote(ctx context.Context, profileID string, body []byte) error {
	return c.putProfile(NoRepeat(ctx), profileID, body)
}

func (c *Client) putProfile(ctx context.Context, profileID string, body []byte) error {
	ctx = tagged(ctx, "putProfile", body, profileID)
	const op = "putProfile"
	resp, err := c.crm.PutProfileWithBody(ctx, profileID, "application/json", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &HTTPError{Op: op, Status: resp.StatusCode, Detail: problemText(b)}
	}
	return nil
}
