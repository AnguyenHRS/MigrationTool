package transform

import "testing"

// TestRemoveKeywordsBody (phase 22c): the verified removal shape (UAT HRSSG 2026-11-13): type and
// current value, no keywordDetail, statusCode ACTIVE and the profile ID.
func TestRemoveKeywordsBody(t *testing.T) {
	got := string(encode(t, NewRemoveKeywordsBody("7970519", []ProfileKeyword{{Type: "HRSHK_V5", Value: "29464"}})))
	want := `{
  "profileDetails": {
    "keywords": {
      "keyword": [
        {
          "keyword": "29464",
          "type": "HRSHK_V5"
        }
      ]
    },
    "statusCode": "ACTIVE"
  },
  "profileIdList": [
    {
      "id": "7970519",
      "type": "Profile"
    }
  ]
}`
	if got != want && got != want+"\n" {
		t.Errorf("body\n%s\nwant\n%s", got, want)
	}
}
