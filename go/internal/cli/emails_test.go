package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const emailsDoc = `<?xml version="1.0" encoding="UTF-8"?>
<Profile xmlns="profile.fidelio.5.0">
  <ElectronicAddresses>
    <ElectronicAddress electronicAddressType="EMAIL"><eAddress>ann.lee@example,com</eAddress></ElectronicAddress>
    <ElectronicAddress electronicAddressType="EMAIL"><eAddress>bob@localhost</eAddress></ElectronicAddress>
    <ElectronicAddress electronicAddressType="EMAIL"><eAddress>cat@example.com</eAddress></ElectronicAddress>
  </ElectronicAddresses>
</Profile>
`

// TestEmailsCLIApplyBacksUp: check lists the problems with addresses shown partly; fix without
// --apply changes nothing; with --apply the file is backed up and only the repairable field
// changes; the shared testdata/ folder is refused.
func TestEmailsCLIApplyBacksUp(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "p.xml")
	os.WriteFile(file, []byte(emailsDoc), 0o644)
	cli := func(args ...string) (string, string, int) {
		var out, errb bytes.Buffer
		code := run(context.Background(), append([]string{"emails"}, args...), &out, &errb)
		return out.String(), errb.String(), code
	}
	out, _, code := cli("check", dir)
	if code != exitProblems || !strings.Contains(out, "ElectronicAddresses[1]/ElectronicAddress[1]/eAddress[1] | a***@example,com") ||
		!strings.Contains(out, "fix: a***@example.com") || !strings.Contains(out, "domain has no dot | no safe fix") ||
		!strings.Contains(out, "1 files checked: 1 e-mails with a safe fix, 1 to check by hand, 0 likely typos") || strings.Contains(out, "ann.lee") {
		t.Fatalf("check (%d):\n%s", code, out)
	}
	if out, _, code = cli("check", dir, "--json"); code != exitProblems || !strings.Contains(out, `"fix": "a***@example.com"`) {
		t.Errorf("json:\n%s", out)
	}
	if out, _, code = cli("fix", dir); code != exitOK || !strings.Contains(out, "1 e-mails would be fixed") {
		t.Errorf("fix preview (%d):\n%s", code, out)
	}
	if now, _ := os.ReadFile(file); string(now) != emailsDoc {
		t.Fatal("fix without --apply changed the file")
	}
	out, errs, code := cli("fix", dir, "--apply")
	if code != exitOK || !strings.Contains(out, "1 e-mails fixed in 1 files; 1 without a safe fix") {
		t.Fatalf("apply (%d):\n%s\n%s", code, out, errs)
	}
	if now, _ := os.ReadFile(file); string(now) != strings.Replace(emailsDoc, "ann.lee@example,com", "ann.lee@example.com", 1) {
		t.Errorf("applied:\n%s", now)
	}
	backups, _ := filepath.Glob(filepath.Join(dir, "Backup", "p-*.xml"))
	if len(backups) != 1 {
		t.Fatalf("backups %v", backups)
	}
	if b, _ := os.ReadFile(backups[0]); string(b) != emailsDoc {
		t.Error("the backup is not the original")
	}
	if _, errs, code = cli("fix", filepath.Join(repoRoot(t), "testdata", "samples", "profile"), "--apply"); code != exitError || !strings.Contains(errs, "shared testdata/") {
		t.Errorf("testdata must be refused (%d): %s", code, errs)
	}
}

func repoRoot(t *testing.T) string {
	t.Helper()
	abs, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return abs
}
