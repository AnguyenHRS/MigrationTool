package ohip

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"oxi2ohip/internal/ohip/gen/crm"
)

// PreferenceKey is one preference on a cloud profile: its group (preferenceType) and code.
type PreferenceKey struct {
	Type  string
	Value string
}

// ProfilePreference is one preference on a cloud profile with its global flag (nil when the
// answer leaves it out) and the hotels of a local one (phase 59d: another hotel's local
// preference is never deleted).
type ProfilePreference struct {
	PreferenceKey
	Global *bool
	Hotels []string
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
						PreferenceValue string   `json:"preferenceValue"`
						Global          *bool    `json:"global"`
						Hotels          []string `json:"hotels"`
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
			out = append(out, ProfilePreference{PreferenceKey: PreferenceKey{Type: g.PreferenceType, Value: p.PreferenceValue}, Global: p.Global, Hotels: p.Hotels})
		}
	}
	return out, nil
}

// ProfilePreferencesRaw returns getProfile's preferenceCollection at this hotel as OPERA sent it
// (probe preferences, phase 59d: hotel and global flag of each preference). Read-only.
func (c *Client) ProfilePreferencesRaw(ctx context.Context, profileID string) (json.RawMessage, error) {
	const op = "getProfile"
	fetch := []crm.GetProfileParamsFetchInstructions{crm.GetProfileParamsFetchInstructionsProfile, crm.GetProfileParamsFetchInstructionsPreference}
	hotel := c.cfg.HotelID
	var body struct {
		ProfileDetails struct {
			PreferenceCollection json.RawMessage `json:"preferenceCollection"`
		} `json:"profileDetails"`
	}
	if err := decode(op, &body)(c.crm.GetProfile(ctx, profileID, &crm.GetProfileParams{HotelId: &hotel, FetchInstructions: &fetch})); err != nil {
		return nil, err
	}
	return body.ProfileDetails.PreferenceCollection, nil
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

// DeletePreference removes one preference of a profile (phase 59d): a hotel preference with
// deletePreference at this hotel, a global one (global true) with deleteGlobalPreference. Path
// only, no body, as Oracle's samples "delete Preference" and "delete Global Preference".
func (c *Client) DeletePreference(ctx context.Context, profileID string, k PreferenceKey, global bool) error {
	op := "deletePreference"
	if global {
		op = "deleteGlobalPreference"
	}
	ctx = tagged(ctx, op, nil, profileID)
	var resp *http.Response
	var err error
	if global {
		resp, err = c.crm.DeleteGlobalPreference(ctx, profileID, k.Type, k.Value, &crm.DeleteGlobalPreferenceParams{})
	} else {
		resp, err = c.crm.DeletePreference(ctx, profileID, c.cfg.HotelID, k.Type, k.Value, &crm.DeletePreferenceParams{})
	}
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
