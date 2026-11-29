package orchestrator

import (
	"encoding/json"
	"testing"

	"oxi2ohip/internal/transform"
)

// TestProfileVersionIgnoresNoteShape (phase 48, fix 1): the version of a profile is the hash of
// its body without the note fields added in 48, so the body a pre-48 build posted (notes
// without hotelId, flags and language) has the same version as its re-export now; a changed
// note text is still a new version.
func TestProfileVersionIgnoresNoteShape(t *testing.T) {
	body := func(n transform.ProfileNote) *transform.ProfileBody {
		return &transform.ProfileBody{ProfileDetails: &transform.ProfileDetails{ProfileType: "Guest", StatusCode: "Active",
			Comments: &transform.ProfileComments{CommentInfo: []transform.ProfileCommentInfo{{Comment: n}}}}}
	}
	now := body(transform.NewProfileNote("GEN", "Contact", "Quiet room", "HRSSG"))
	pre48 := body(transform.ProfileNote{CommentTitle: "Contact", Text: transform.CommentText{Value: "Quiet room"}, Type: "GEN"})
	raw, err := json.Marshal(pre48)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := profileVersion(now), bodyHash(raw); got != want {
		t.Errorf("the new note shape alone changed the version: %s, pre-48 %s", got, want)
	}
	if now.ProfileDetails.Comments.CommentInfo[0].Comment.HotelID != "HRSSG" {
		t.Error("VersionBody changed the body it was given")
	}
	if profileVersion(body(transform.NewProfileNote("GEN", "Contact", "Sea view", "HRSSG"))) == profileVersion(now) {
		t.Error("a changed note text must be a new version")
	}
}
