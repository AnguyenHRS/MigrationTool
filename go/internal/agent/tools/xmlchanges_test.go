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

// TestXMLChangesBulk: a bulk proposal applies every field together with one backup; one bad
// item refuses the whole proposal.
func TestXMLChangesBulk(t *testing.T) {
	env, file, raw := xmlEnv(t)
	from := startTime(t, raw)
	end, err := xmledit.Locate(raw, "RoomStays/RoomStay[1]/TimeSpan/endTime")
	if err != nil {
		t.Skip("sample has no endTime")
	}
	item := func(path, f, to string) string {
		return `{"path":` + jsonString(path) + `,"from":` + jsonString(f) + `,"to":` + jsonString(to) + `}`
	}
	good := item(stayStart, from, "2027"+from[4:]) + `,` + item("RoomStays/RoomStay[1]/TimeSpan/endTime", end.Value, "2027"+end.Value[4:])
	bad := good + `,` + item("ResProfiles/ResProfile[1]/Profile/IndividualName/nameSur", "x", "y")
	if _, err := call(t, env, "propose_xml_changes", `{"file":`+jsonString(file)+`,"changes":[`+bad+`],"reason":"x"}`); err == nil || !strings.Contains(err.Error(), "personal") {
		t.Fatalf("a personal item was accepted: %v", err)
	}
	if out, err := call(t, env, "propose_xml_changes", `{"file":`+jsonString(file)+`,"changes":[`+good+`],"reason":"x"}`); err != nil || !strings.Contains(out, "2 changes") {
		t.Fatalf("propose: %s %v", out, err)
	}
	list, _ := LoadXMLChanges(env.RunsDir)
	if len(list) != 1 || len(list[0].Items) != 2 {
		t.Fatalf("proposals %+v", list)
	}
	_, backup, err := ApplyXMLChange(env.RunsDir, list[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(backup); !bytes.Equal(b, raw) {
		t.Error("backup is not the original")
	}
	now, _ := os.ReadFile(file)
	if startTime(t, now)[:4] != "2027" {
		t.Error("start not changed")
	}
	if f, _ := xmledit.Locate(now, "RoomStays/RoomStay[1]/TimeSpan/endTime"); f.Value[:4] != "2027" {
		t.Error("end not changed")
	}
}

// TestXMLChangesElements: replace_all, remove and add on a small file; personal blocks, card
// text and non-well-formed XML refuse the whole proposal.
func TestXMLChangesElements(t *testing.T) {
	env := testEnv(t)
	src := "<Root>\r\n  <Stays>\r\n    <Stay><code>A</code></Stay>\r\n    <Stay><code>B</code></Stay>\r\n    <Stay><code>A</code></Stay>\r\n  </Stays>\r\n  <IndividualName><nameSur>X</nameSur></IndividualName>\r\n</Root>\r\n"
	file := filepath.Join(t.TempDir(), "r.xml")
	run := func(changes string) (string, error) {
		os.WriteFile(file, []byte(src), 0o644)
		return call(t, env, "propose_xml_changes", `{"file":`+jsonString(file)+`,"changes":[`+changes+`],"reason":"x"}`)
	}
	apply := func() string {
		list, _ := LoadXMLChanges(env.RunsDir)
		if _, _, err := ApplyXMLChange(env.RunsDir, list[len(list)-1].ID); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(file)
		return string(b)
	}
	if _, err := run(`{"op":"replace_all","path":"Stays/Stay/code","from":"A","to":"Z"}`); err != nil {
		t.Fatal(err)
	}
	if got := apply(); strings.Count(got, "<code>Z</code>") != 2 || !strings.Contains(got, "<code>B</code>") {
		t.Errorf("replace_all: %s", got)
	}
	if _, err := run(`{"op":"remove","path":"Stays/Stay[2]"}`); err != nil {
		t.Fatal(err)
	}
	if got := apply(); strings.Contains(got, "<code>B</code>") || strings.Contains(got, "\r\n\r\n") || strings.Count(got, "<Stay>") != 2 {
		t.Errorf("remove: %q", got)
	}
	if _, err := run(`{"op":"add","path":"Stays","xml":"<Stay><code>C</code></Stay>"}`); err != nil {
		t.Fatal(err)
	}
	if got := apply(); !strings.Contains(got, "<code>C</code></Stay>  </Stays>") && !strings.Contains(got, "<code>C</code></Stay>\r\n  </Stays>") {
		t.Errorf("add: %q", got)
	}
	for _, c := range []struct{ changes, want string }{
		{`{"op":"remove","path":"IndividualName"}`, "personal"},
		{`{"op":"add","path":"Stays","xml":"<Stay><creditCardCode>VA</creditCardCode></Stay>"}`, "personal"},
		{`{"op":"add","path":"Stays","xml":"<Stay><code>4111111111111111</code></Stay>"}`, "card"},
		{`{"op":"add","path":"Stays","xml":"<Stay><code>C</Stay>"}`, "well-formed"},
		{`{"op":"remove","path":"Root"}`, "no such element"},
		{`{"op":"replace_all","path":"Stays/Stay/code","from":"Q","to":"Z"}`, "no field holds"},
		{`{"op":"remove","path":"Stays/Stay[1]"},{"op":"remove","path":"Stays"}`, "same part"},
		{`{"op":"zap","path":"Stays"}`, "unknown op"},
	} {
		if _, err := run(c.changes); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.changes, err, c.want)
		}
	}
}

// TestXMLChangesWindows1252: an export that declares UTF-8 but holds Windows-1252 bytes (as in
// HRSSG profiles) can be read and changed; the edit touches only its value and the file keeps
// its Windows-1252 bytes.
func TestXMLChangesWindows1252(t *testing.T) {
	env := testEnv(t)
	src := "<Root>\n  <Stays>\n    <Stay><code>A</code><note>M\xfcller\xa0\xab</note></Stay>\n    <Stay><code>B</code></Stay>\n  </Stays>\n</Root>\n"
	file := filepath.Join(t.TempDir(), "r.xml")
	if out, err := call(t, env, "read_xml", `{"file":`+jsonString(file)+`}`); err == nil {
		t.Fatalf("missing file read: %s", out)
	}
	os.WriteFile(file, []byte(src), 0o644)
	if out, err := call(t, env, "read_xml", `{"file":`+jsonString(file)+`}`); err != nil || !strings.Contains(out, "M\u00fcller") {
		t.Fatalf("read_xml: %v %q", err, out)
	}
	for _, c := range []struct{ changes, want string }{
		{`{"op":"set","path":"Stays/Stay[1]/code","from":"A","to":"Z"}`, strings.Replace(src, "<code>A</code>", "<code>Z</code>", 1)},
		{`{"op":"remove","path":"Stays/Stay[2]"}`, strings.Replace(src, "    <Stay><code>B</code></Stay>\n", "", 1)},
		{`{"op":"add","path":"Stays","xml":"<Stay><code>C</code></Stay>"}`, strings.Replace(src, "  </Stays>", "    <Stay><code>C</code></Stay>\n  </Stays>", 1)},
	} {
		os.WriteFile(file, []byte(src), 0o644)
		if _, err := call(t, env, "propose_xml_changes", `{"file":`+jsonString(file)+`,"changes":[`+c.changes+`],"reason":"x"}`); err != nil {
			t.Fatalf("%s: %v", c.changes, err)
		}
		list, _ := LoadXMLChanges(env.RunsDir)
		if _, _, err := ApplyXMLChange(env.RunsDir, list[len(list)-1].ID); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(file); string(got) != c.want {
			t.Errorf("%s:\n%q\nwant\n%q", c.changes, got, c.want)
		}
	}
}
