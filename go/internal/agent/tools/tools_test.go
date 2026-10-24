package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const repo = "../../../.."

func testEnv(t *testing.T) Env {
	t.Helper()
	dir := t.TempDir()
	for _, n := range []string{"LanguageMappings.json", "MarketCodesMapping.json"} {
		b, err := os.ReadFile(filepath.Join(repo, "mapping", n))
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(dir, n), b, 0o644)
	}
	runs := t.TempDir()
	os.MkdirAll(filepath.Join(runs, "20261024-1"), 0o755)
	os.WriteFile(filepath.Join(runs, "20261024-1", "problems.json"), []byte(`[{"problem":"not an e-mail: a.b@example.com"}]`), 0o644)
	return Env{Root: repo, MappingDir: dir, RunsDir: runs, XMLAccess: true,
		Run: func(_ context.Context, args []string) ([]byte, string, int) {
			return []byte(`{"args":"` + strings.Join(args, " ") + `"}`), "", 0
		}}
}

func call(t *testing.T, env Env, name, input string) (string, error) {
	t.Helper()
	return Call(context.Background(), env, name, json.RawMessage(input))
}

// TestTools: each read-only tool answers from the tool's state; results are masked.
func TestTools(t *testing.T) {
	env := testEnv(t)
	if out, err := call(t, env, "list_mapping_files", `{}`); err != nil || !strings.Contains(out, "LanguageMappings.json") || !strings.Contains(out, "MarketCodesMapping.json") {
		t.Errorf("list: %s %v", out, err)
	}
	if out, err := call(t, env, "read_mapping", `{"file":"LanguageMappings"}`); err != nil || !strings.Contains(out, `"collection"`) {
		t.Errorf("read: %s %v", out, err)
	}
	if out, err := call(t, env, "validate", `{"folder":"runs/x"}`); err != nil || !strings.Contains(out, "validate runs/x --offline") {
		t.Errorf("validate is offline unless asked: %s %v", out, err)
	}
	if out, err := call(t, env, "validate", `{"folder":"runs/x","online":true}`); err != nil || strings.Contains(out, "--offline") {
		t.Errorf("validate online: %s %v", out, err)
	}
	if out, err := call(t, env, "run_problems", `{"run":"20261024-1"}`); err != nil || strings.Contains(out, "a.b@example.com") {
		t.Errorf("problems not masked: %s %v", out, err)
	}
	if out, err := call(t, env, "search_specs", `{"query":"getReservation"}`); err != nil || !strings.Contains(out, "ohip") {
		t.Errorf("search: %s %v", out, err)
	}
	if out, err := call(t, env, "cloud_list", `{"file":"LanguageMappings"}`); err == nil {
		t.Errorf("cloud list without a snapshot: %s", out)
	}
}

// TestReadXML: the XML is masked; other files and paths are refused.
func TestReadXML(t *testing.T) {
	env := testEnv(t)
	f := filepath.Join(t.TempDir(), "p.xml")
	os.WriteFile(f, []byte(`<Profile><IndividualName><nameSur>Smith</nameSur></IndividualName><creditCardNumber>4111111111111111</creditCardNumber></Profile>`), 0o644)
	out, err := call(t, env, "read_xml", `{"file":`+jsonString(f)+`}`)
	if err != nil || strings.Contains(out, "Smith") || strings.Contains(out, "4111111111111111") || !strings.Contains(out, "****1111") {
		t.Errorf("read_xml: %s %v", out, err)
	}
	if _, err := call(t, env, "read_xml", `{"file":"../../.env"}`); err == nil {
		t.Error("a non-XML file was read")
	}
}

// TestInputChecks: unknown inputs, wrong types, missing required inputs and path tricks are
// refused before the tool runs.
func TestInputChecks(t *testing.T) {
	env := testEnv(t)
	for name, input := range map[string]string{
		"read_mapping": `{"file":"../secret.json"}`,
		"validate":     `{"folder":"x","online":"yes"}`,
		"export_codes": `{}`,
		"run_problems": `{"run":".."}`,
		"report":       `{"run":"x","extra":1}`,
		"nope":         `{}`,
	} {
		if out, err := call(t, env, name, input); err == nil {
			t.Errorf("%s %s accepted: %s", name, input, out)
		}
	}
	if _, err := call(t, env, "list_mapping_files", `{"x"`); err == nil {
		t.Error("truncated JSON accepted")
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// TestAppStatus: the setup as the screens show it - plain connection values and which keys are
// set - never a credential's value.
func TestAppStatus(t *testing.T) {
	env := testEnv(t)
	env.EnvFile = filepath.Join(t.TempDir(), ".env")
	os.WriteFile(env.EnvFile, []byte("OHIP_URL=https://x.oc-test.com\nOHIP_CLIENT_ID=id-secret-1\nOHIP_CLIENT_SECRET=pw-secret-2\nOHIP_APP_KEY=key-secret-3\nOHIP_ENTERPRISE_ID=ENT\nOHIP_HOTEL_ID=HRSSG\nAI_API_KEY=sk-ant-secret-4\n"), 0o644)
	out, err := call(t, env, "app_status", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"id-secret-1", "pw-secret-2", "key-secret-3", "sk-ant-secret-4"} {
		if strings.Contains(out, secret) {
			t.Fatalf("app_status shows a credential: %s", out)
		}
	}
	for _, want := range []string{`"hotelId": "HRSSG"`, `"uat": true`, `"OHIP_CLIENT_SECRET": true`, `"aiApiKeySet": true`, `"20261024-1"`} {
		if !strings.Contains(out, want) {
			t.Errorf("app_status lacks %s: %s", want, out)
		}
	}
}

// TestSaveFile: a file goes into the conversation's folder only, masked, never over another;
// folders, other types and hidden names are refused; without a folder saving is off.
func TestSaveFile(t *testing.T) {
	env := testEnv(t)
	env.OutDir = t.TempDir()
	out, err := call(t, env, "save_file", `{"name":"problems_1.csv","content":"srcId,problem\n1652218,bad e-mail jane@example.com card 4111111111111111\n"}`)
	if err != nil || !strings.Contains(out, filepath.Join(env.OutDir, "problems_1.csv")) {
		t.Fatalf("save: %s %v", out, err)
	}
	b, _ := os.ReadFile(filepath.Join(env.OutDir, "problems_1.csv"))
	if strings.Contains(string(b), "jane@example.com") || strings.Contains(string(b), "4111111111111111") || !strings.Contains(string(b), "1652218") {
		t.Errorf("saved content not masked: %s", b)
	}
	if out, _ := call(t, env, "save_file", `{"name":"problems_1.csv","content":"again"}`); !strings.Contains(out, "problems_1-2.csv") {
		t.Errorf("overwrote or failed: %s", out)
	}
	for _, name := range []string{`../x.csv`, `C:\x.csv`, `run.bat`, `x.exe`, `.hidden.md`, `a/b.md`} {
		if out, err := call(t, env, "save_file", `{"name":`+jsonString(name)+`,"content":"x"}`); err == nil {
			t.Errorf("%s saved: %s", name, out)
		}
	}
	env.OutDir = ""
	if _, err := call(t, env, "save_file", `{"name":"x.md","content":"x"}`); err == nil {
		t.Error("saved without a conversation folder")
	}
}

// TestDryRun: the dry run is the CLI's post --dry-run (no cloud call); there is no live post.
func TestDryRun(t *testing.T) {
	env := testEnv(t)
	if out, err := call(t, env, "dry_run", `{"folder":"runs/Migration"}`); err != nil || !strings.Contains(out, "post --dry-run runs/Migration") {
		t.Errorf("dry_run: %s %v", out, err)
	}
	for _, tool := range All() {
		if strings.Contains(tool.Name, "post") || strings.Contains(tool.Description, "--live") {
			t.Errorf("a tool that posts: %s", tool.Name)
		}
	}
}

// TestXMLAccessOff: without XML access the XML tools are not offered and refuse to run.
func TestXMLAccessOff(t *testing.T) {
	env := testEnv(t)
	env.XMLAccess = false
	for _, tool := range AllFor(env) {
		if tool.Name == "read_xml" || tool.Name == "propose_xml_change" {
			t.Errorf("%s offered without XML access", tool.Name)
		}
	}
	if len(AllFor(env)) != len(All())-2 {
		t.Errorf("%d tools offered", len(AllFor(env)))
	}
	f := filepath.Join(t.TempDir(), "p.xml")
	os.WriteFile(f, []byte(`<P><a>1</a></P>`), 0o644)
	if _, err := call(t, env, "read_xml", `{"file":`+jsonString(f)+`}`); err == nil || !strings.Contains(err.Error(), "XML access is off") {
		t.Errorf("read_xml without access: %v", err)
	}
}
