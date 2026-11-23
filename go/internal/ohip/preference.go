package ohip

import (
	"bytes"
	"context"
	"fmt"
	"io"

	"oxi2ohip/internal/ohip/gen/crm"
)

// PreferenceKey is one preference on a cloud profile: its group (preferenceType) and code.
type PreferenceKey struct {
	Type  string
	Value string
}

// ProfilePreference is one preference on a cloud profile with its global flag (nil when the
// answer leaves it out).
type ProfilePreference struct {
	PreferenceKey
	Global *bool
}

// ProfilePreferences reads the preferences of a cloud profile (getProfile with fetchInstructions
// Preference), for the duplicate check before postPreference and the read-back after it
// (phase 17r), with each one's global flag (decisions.md 2026-11-23).
func (c *Client) ProfilePreferences(ctx context.Context, profileID string) ([]ProfilePreference, error) {
	const op = "getProfile"
	fetch := []crm.GetProfileParamsFetchInstructions{crm.GetProfileParamsFetchInstructionsProfile, crm.GetProfileParamsFetchInstructionsPreference}
	hotel := c.cfg.HotelID
	var body struct {
		ProfileDetails struct {
			PreferenceCollection struct {
				PreferenceType []struct {
					PreferenceType string `json:"preferenceType"`
					Preference     []struct {
						PreferenceValue string `json:"preferenceValue"`
						Global          *bool  `json:"global"`
					} `json:"preference"`
				} `json:"preferenceType"`
			} `json:"preferenceCollection"`
		} `json:"profileDetails"`
	}
	if err := decode(op, &body)(c.crm.GetProfile(ctx, profileID, &crm.GetProfileParams{HotelId: &hotel, FetchInstructions: &fetch})); err != nil {
		return nil, err
	}
	var out []ProfilePreference
	for _, g := range body.ProfileDetails.PreferenceCollection.PreferenceType {
		for _, p := range g.Preference {
			out = append(out, ProfilePreference{PreferenceKey{Type: g.PreferenceType, Value: p.PreferenceValue}, p.Global})
		}
	}
	return out, nil
}

// AddProfilePreferences sends one postPreference (transform.PreferencesBody). Operation
// postPreference in crm.json.
func (c *Client) AddProfilePreferences(ctx context.Context, profileID string, body []byte) error {
	ctx = tagged(ctx, "postPreference", body, profileID)
	const op = "postPreference"
	resp, err := c.crm.PostPreferenceWithBody(ctx, profileID, "application/json", bytes.NewReader(body))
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
