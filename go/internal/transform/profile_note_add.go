package transform

// Adding one profile note to a profile already in OPERA Cloud (phase 24a, Update missing data).
// The body is the collection's request "Profile | Add Internal Notes by Profile ID"
// (Newsamples/PatchingOHIP, recorded in docs/ohip-templates/putProfile.jsonc): one
// comments.commentInfo[].comment and nothing else of the profile, so putProfile (a delta)
// leaves every other part, the notes already there included, as it is. The collection's empty
// profileAllowedActions, copyInstructions, links and warnings carry nothing and are left out.

// NoteLanguage is the text language the collection's request sends.
const NoteLanguage = "en"

// NoteAddBody is the putProfile body that adds one note.
type NoteAddBody struct {
	ProfileDetails NoteAddDetails `json:"profileDetails"`
}

type NoteAddDetails struct {
	Comments NoteAddComments `json:"comments"`
}

type NoteAddComments struct {
	CommentInfo []NoteAddInfo `json:"commentInfo"`
}

type NoteAddInfo struct {
	Comment NoteAdd `json:"comment"`
}

// NoteAdd is crm.json commentType as the collection sends it. Fields in sorted key order.
type NoteAdd struct {
	CommentTitle     string      `json:"commentTitle,omitempty"` // never "": left out when V5 has none
	Confidential     bool        `json:"confidential"`
	HotelID          string      `json:"hotelId"`
	Internal         bool        `json:"internal"`
	OverrideInternal bool        `json:"overrideInternal"`
	Text             NoteAddText `json:"text"`
	Type             string      `json:"type"`
}

type NoteAddText struct {
	Language string `json:"language"`
	Value    string `json:"value"`
}

// NewNoteAddBody builds the body for one note: cloudType is the resolved note type (never "").
func NewNoteAddBody(hotelID, cloudType, title, text string) NoteAddBody {
	n := NoteAdd{
		CommentTitle: title, HotelID: hotelID, Internal: true, Type: cloudType,
		Text: NoteAddText{Language: NoteLanguage, Value: text},
	}
	return NoteAddBody{ProfileDetails: NoteAddDetails{Comments: NoteAddComments{CommentInfo: []NoteAddInfo{{Comment: n}}}}}
}

// NewProfileNote is a note of the create body or a profile update in the shape of the same
// request (phase 48): internal true, confidential and overrideInternal false, language "en";
// hotelID "" = a global note.
func NewProfileNote(cloudType, title, text, hotelID string) ProfileNote {
	return ProfileNote{
		CommentTitle: title, Confidential: ptr(false), HotelID: hotelID, Internal: ptr(true),
		OverrideInternal: ptr(false), Text: CommentText{Language: NoteLanguage, Value: text}, Type: cloudType,
	}
}

// VersionBody is b as the version of a profile is computed from it (phase 48): the notes
// without hotelId, the flags and the text language. A profile posted before 48 then has the
// same version as its re-export, so the new note shape alone is no change. b is not changed.
func VersionBody(b *ProfileBody) *ProfileBody {
	if b == nil {
		return nil
	}
	out := *b
	strip := func(d *ProfileDetails) *ProfileDetails {
		if d == nil || d.Comments == nil {
			return d
		}
		c := *d
		notes := &ProfileComments{CommentInfo: make([]ProfileCommentInfo, len(d.Comments.CommentInfo))}
		for i, ci := range d.Comments.CommentInfo {
			n := ci.Comment
			n.HotelID, n.Confidential, n.Internal, n.OverrideInternal, n.Text.Language = "", nil, nil, nil, ""
			notes.CommentInfo[i] = ProfileCommentInfo{Comment: n}
		}
		c.Comments = notes
		return &c
	}
	out.ProfileDetails, out.CompanyDetails = strip(b.ProfileDetails), strip(b.CompanyDetails)
	return &out
}

// NoteKey is the content key of a note: type, title and text normalised as the profile update
// compares them (case and spaces do not count). The same key in the cloud = the same note.
func NoteKey(cloudType, title, text string) string {
	return noteKey(ProfileNote{Type: cloudType, CommentTitle: title}) + "|" + norm(text)
}

// CloudNoteKey is NoteKey of a note read with ParseCloudProfile.
func CloudNoteKey(r CloudRecord) string { return r.Key + "|" + r.Content }
