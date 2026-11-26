package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// packageSampleFolder copies the EH package samples into one folder.
func packageSampleFolder(t *testing.T) string {
	t.Helper()
	out := t.TempDir()
	files, err := filepath.Glob("../../../testdata/samples/package/*.xml")
	if err != nil || len(files) != 4 {
		t.Fatalf("package samples: %v %v", files, err)
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(out, filepath.Base(f)), mustReadFile(t, f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// packageCatalogue is the shared catalogue with the test-only EH transaction codes of the
// package samples merged in (go/internal/transform/testdata/package-catalogue/README.md).
func packageCatalogue(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files, err := filepath.Glob("../../../testdata/catalogue/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("catalogue: %v", err)
	}
	for _, f := range files {
		var l struct {
			Items  []map[string]any `json:"items"`
			List   string           `json:"list"`
			Source string           `json:"source"`
		}
		if err := json.Unmarshal(mustReadFile(t, f), &l); err != nil {
			t.Fatal(err)
		}
		extra := filepath.Join("..", "transform", "testdata", "package-catalogue", filepath.Base(f))
		if _, err := os.Stat(extra); err == nil {
			var x struct {
				Items []map[string]any `json:"items"`
			}
			if err := json.Unmarshal(mustReadFile(t, extra), &x); err != nil {
				t.Fatal(err)
			}
			l.Items = append(l.Items, x.Items...)
		}
		data, _ := json.Marshal(l)
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(f)), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func packageArgs(t *testing.T, catalogueDir string, cmd ...string) []string {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(`{"hotelTimeZone": "Asia/Bangkok"}`), 0o644)
	return append([]string{
		"--env", filepath.Join(dir, "missing.env"), "--settings", settings, "--store", filepath.Join(dir, "runs", "store.db"),
		"--mapping", "../../../mapping", "--catalogue", catalogueDir,
	}, cmd...)
}

func issuesOf(t *testing.T, out []byte) []map[string]any {
	t.Helper()
	var issues []map[string]any
	if err := json.Unmarshal(out, &issues); err != nil {
		t.Fatalf("output: %v\n%s", err, out)
	}
	return issues
}

// TestValidatePackagesOffline: phase 15b acceptance. Unmapped transaction codes are errors of
// entity package; with the EH codes known nothing blocks.
func TestValidatePackagesOffline(t *testing.T) {
	folder := packageSampleFolder(t)
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), packageArgs(t, "../../../testdata/catalogue", "validate", folder, "--offline"), &stdout, &stderr)
	if code != exitProblems {
		t.Fatalf("exit %d; stderr %s", code, stderr.String())
	}
	errs := 0
	for _, i := range issuesOf(t, stdout.Bytes()) {
		if i["severity"] == "error" {
			errs++
			if i["entity"] != "package" || !strings.Contains(i["problem"].(string), "TransactionCodesMapping") {
				t.Errorf("unexpected error %v", i)
			}
		}
	}
	// 10000 (BENARAS), 2006 (BF4$), 2006, 9029, 7701, 7700, 4500 (BFADV), 5234 (MINIBAR).
	if errs != 8 {
		t.Errorf("%d errors, want 8: %s", errs, stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run(context.Background(), packageArgs(t, packageCatalogue(t), "validate", folder, "--offline"), &stdout, &stderr); code != exitOK {
		t.Errorf("with EH codes: exit %d; %s %s", code, stdout.String(), stderr.String())
	}
}

// TestValidatePackagesOnline: online, a forecast group missing from the cloud list is an error;
// the business date neither moves nor drops a package detail (decisions.md 2026-11-24); the list
// is read once.
func TestValidatePackagesOnline(t *testing.T) {
	env, calls := fakePreflightOHIP(t, 0)
	args := packageArgs(t, packageCatalogue(t), "validate", packageSampleFolder(t))
	args[1] = env
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), args, &stdout, &stderr); code != exitProblems {
		t.Fatalf("exit %d; stderr %s", code, stderr.String())
	}
	forecast, moved, dropped := 0, 0, 0
	for _, i := range issuesOf(t, stdout.Bytes()) {
		if i["field"] == "forecastGroup" && i["code"] == "BKF" && i["severity"] == "error" {
			forecast++
		}
		switch p := i["problem"].(string); {
		case strings.Contains(p, "posted from 2026-01-01"):
			moved++
		case strings.Contains(p, "ends before the business date"):
			dropped++
		}
	}
	if forecast != 1 || moved != 0 || dropped != 0 {
		t.Errorf("forecast %d moved %d dropped %d: %s", forecast, moved, dropped, stdout.String())
	}
	reads := 0
	for _, c := range *calls {
		if c == "GET /rtp/v1/hotels/AJM/packageForecastGroups" {
			reads++
		}
	}
	if reads != 1 {
		t.Errorf("forecast group reads %d: %v", reads, *calls)
	}
}

// TestValidatePackageGroupMemberCheckedOnline (phase 39c): online validate reads each group
// member with getPackage after the inputs are loaded; a member the cloud does not have is an
// error. Before the fix the reads ran on a cancelled context, were reported "not checked" and
// taken as found, so validate passed a group whose members were never read.
func TestValidatePackageGroupMemberCheckedOnline(t *testing.T) {
	env, calls := fakePreflightOHIP(t, 0) // the fake has no hotel packages: getPackage answers 404
	folder := t.TempDir()
	src := `<?xml version = "1.0" encoding = "UTF-8"?><?Label EH|PACKAGES|1900|SUCCESS?>` +
		`<Package xmlns="packages.fidelio.3.0" packageAction="SYNCHRONIZE" packageElement="GROUP"><hotelCode>EH</hotelCode>` +
		`<packageCode>GRP</packageCode><packageDescription>Test group</packageDescription>` +
		`<packageList>BFA-IA2P</packageList><packageList>BFA-IBN</packageList>` +
		`<sellSeparate>1</sellSeparate><containsInactiveDetails>1</containsInactiveDetails></Package>`
	if err := os.WriteFile(filepath.Join(folder, "eh.packages.1900.xml"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	args := packageArgs(t, packageCatalogue(t), "validate", folder)
	args[1] = env
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), args, &stdout, &stderr); code != exitProblems {
		t.Fatalf("exit %d; stdout %s stderr %s", code, stdout.String(), stderr.String())
	}
	if strings.Contains(stderr.String(), "not checked") {
		t.Errorf("member reads failed: %s", stderr.String())
	}
	missing := map[string]bool{}
	for _, i := range issuesOf(t, stdout.Bytes()) {
		if p, _ := i["problem"].(string); i["severity"] == "error" && strings.Contains(p, "is not in OPERA Cloud") {
			missing[i["code"].(string)] = true
		}
	}
	if !missing["BFA-IA2P"] || !missing["BFA-IBN"] {
		t.Errorf("missing members %v: %s", missing, stdout.String())
	}
	reads := map[string]int{}
	for _, c := range *calls {
		if strings.HasPrefix(c, "GET /rtp/v1/hotels/AJM/packages/") {
			reads[c]++
		}
	}
	if len(reads) != 2 || reads["GET /rtp/v1/hotels/AJM/packages/BFA-IA2P"] != 1 || reads["GET /rtp/v1/hotels/AJM/packages/BFA-IBN"] != 1 {
		t.Errorf("member reads %v", reads)
	}
}

// TestPostDryRunPackages: the dry run plans getPackage and postPackage per package and
// reports the package counts.
func TestPostDryRunPackages(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), packageArgs(t, packageCatalogue(t), "post", "--dry-run", packageSampleFolder(t)), &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("exit %d; stderr %s", code, stderr.String())
	}
	var s struct {
		Out      string
		Requests int
		Packages *struct{ Invalid, Planned, Skipped, Superseded int }
	}
	if err := json.Unmarshal(stdout.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	if s.Requests != 8 || s.Packages == nil || s.Packages.Planned != 4 || s.Packages.Invalid != 0 {
		t.Errorf("summary %s", stdout.String())
	}
	reqs, _ := filepath.Glob(filepath.Join(s.Out, "requests", "*.json"))
	if len(reqs) != 8 || !strings.HasSuffix(reqs[1], "-package-BENARAS.json") {
		t.Errorf("request files %v", reqs)
	}
}
