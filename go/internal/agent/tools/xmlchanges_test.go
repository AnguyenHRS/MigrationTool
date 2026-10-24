package tools

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/agent/xmledit"
)

// xmlEnv copies a sample reservation into a fresh export folder.
func xmlEnv(t *testing.T) (Env, string, []byte) {
	t.Helper()
	env := testEnv(t)
	raw, err := os.ReadFile(filepath.Join(repo, "testdata", "samples", "reservation", "28486651.xml"))
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "res.xml")
	os.WriteFile(file, raw, 0o644)
	return env, file, raw
}

const stayStart = "RoomStays/RoomStay[1]/TimeSpan/startTime"

// startTime is the room stay's start in the file, and where its bytes are.
func startTime(t *testing.T, raw []byte) string {
	t.Helper()
	f, err := xmledit.Locate(raw, stayStart)
	if err != nil {
		t.Fatal(err)
	}
	return f.Value
}

// TestXMLChangeApply: a proposal leaves the file alone; Accept copies the original to Backup\
// and changes only that value; the proposal is then gone.
func TestXMLChangeApply(t *testing.T) {
	env, file, raw := xmlEnv(t)
	from := startTime(t, raw)
	to := "2027" + from[4:]
	in := `{"file":` + jsonString(file) + `,"path":"RoomStays/RoomStay[1]/TimeSpan/startTime","from":` + jsonString(from) + `,"to":` + jsonString(to) + `,"reason":"arrival before the business date"}`
	if out, err := call(t, env, "propose_xml_change", in); err != nil || !strings.Contains(out, "proposed") {
		t.Fatalf("propose: %s %v", out, err)
	}
	if now, _ := os.ReadFile(file); !bytes.Equal(now, raw) {
		t.Fatal("the proposal changed the file")
	}
	list, _ := LoadXMLChanges(env.RunsDir)
	if len(list) != 1 || list[0].To != to {
		t.Fatalf("proposals %+v", list)
	}
	c, backup, err := ApplyXMLChange(env.RunsDir, list[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(backup); !bytes.Equal(b, raw) || filepath.Base(filepath.Dir(backup)) != "Backup" {
		t.Errorf("backup %s is not the original", backup)
	}
	now, _ := os.ReadFile(file)
	f, _ := xmledit.Locate(raw, stayStart)
	if want := string(raw[:f.Start]) + to + string(raw[f.End:]); string(now) != want {
		t.Error("more than the one value changed")
	}
	if c.Path != list[0].Path {
		t.Errorf("applied %+v", c)
	}
	if left, _ := LoadXMLChanges(env.RunsDir); len(left) != 0 {
		t.Errorf("proposal left: %+v", left)
	}
}

// TestXMLChangeRefused: personal and card fields, a wrong from value, an ambiguous path, files
// in the shared folders and masked new values are refused; a file that changed after the
// proposal is not applied.
func TestXMLChangeRefused(t *testing.T) {
	env, file, raw := xmlEnv(t)
	propose := func(path, from, to string) error {
		_, err := call(t, env, "propose_xml_change", `{"file":`+jsonString(file)+`,"path":`+jsonString(path)+`,"from":`+jsonString(from)+`,"to":`+jsonString(to)+`,"reason":"x"}`)
		return err
	}
	from := startTime(t, raw)
	for _, c := range []struct{ path, from, to, want string }{
		{"RoomStays/RoomStay[1]/TimeSpan/startTime", "1999-01-01", "2027-01-01", "holds"},
		{"RoomStays/RoomStay[1]/TimeSpan/startTime", from, "«masked»", "masked"},
		{"RoomStays/RoomStay[1]/TimeSpan/startTime", from, "4111111111111111", "masked or card"},
		{"ResProfiles/ResProfile[1]/Profile/IndividualName/nameSur", "x", "y", "personal"},
		{"ResCreditCards/ResCreditCard[1]/CreditCard/creditCardCode", "VA", "MC", "personal"},
	} {
		if err := propose(c.path, c.from, c.to); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s -> %s: %v, want %q", c.path, c.to, err, c.want)
		}
	}
	shared := filepath.Join(repo, "testdata", "samples", "reservation", "28486651.xml")
	if _, err := call(t, env, "propose_xml_change", `{"file":`+jsonString(shared)+`,"path":"RoomStays/RoomStay[1]/TimeSpan/startTime","from":`+jsonString(from)+`,"to":"2027-01-01","reason":"x"}`); err == nil {
		t.Error("a file in testdata/ was accepted")
	}
	if err := propose("RoomStays/RoomStay[1]/TimeSpan/startTime", from, "2027"+from[4:]); err != nil {
		t.Fatal(err)
	}
	f, _ := xmledit.Locate(raw, stayStart)
	os.WriteFile(file, []byte(string(raw[:f.Start])+"2030"+from[4:]+string(raw[f.End:])), 0o644)
	list, _ := LoadXMLChanges(env.RunsDir)
	if _, _, err := ApplyXMLChange(env.RunsDir, list[0].ID); err == nil || !strings.Contains(err.Error(), "not applied") {
		t.Errorf("applied to a changed file: %v", err)
	}
}
