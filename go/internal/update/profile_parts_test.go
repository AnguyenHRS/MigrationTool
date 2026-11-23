package update

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// profCloud is a fake OPERA Cloud for the profile parts of phase 24e: addresses and phones with
// ids (getProfile shape), and preferences. A putProfile adds its address or phone with a new id;
// a postPreference adds its preferences. dropOthers makes a putProfile lose every earlier one.
type profCloud struct {
	mu         sync.Mutex
	addr       map[string][]map[string]any
	tel        map[string][]map[string]any
	prefs      map[string][]ohip.ProfilePreference
	puts       []string
	nextID     int
	dropOthers bool
}

func newProfCloud() *profCloud {
	return &profCloud{
		addr: map[string][]map[string]any{"C1": {{"id": "301", "type": "Address", "address": map[string]any{
			"type": "HOME", "addressLine": []string{"1 Old Street"}, "cityName": "Singapore", "postalCode": "100001", "primaryInd": true}}}},
		tel: map[string][]map[string]any{"C1": {{"id": "601", "type": "Telephone", "telephone": map[string]any{
			"phoneTechType": "PHONE", "phoneUseType": "HOME", "phoneNumber": "+65 6000 0000", "primaryInd": true}}}},
		prefs: map[string][]ohip.ProfilePreference{"C1": {{PreferenceKey: ohip.PreferenceKey{Type: "FLOOR", Value: "HIGH"}}}},
	}
}

func (c *profCloud) ProfileForUpdate(_ context.Context, id string) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return json.Marshal(map[string]any{"addresses": map[string]any{"addressInfo": c.addr[id]}, "telephones": map[string]any{"telephoneInfo": c.tel[id]}})
}

func (c *profCloud) UpdateProfile(_ context.Context, id string, body []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.puts = append(c.puts, string(body))
	var b transform.ProfilePartAddBody
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	c.nextID++
	nid := fmt.Sprint(900 + c.nextID)
	if b.ProfileDetails.Addresses != nil {
		if c.dropOthers {
			c.addr[id] = nil
		}
		a := b.ProfileDetails.Addresses.AddressInfo[0].Address
		c.addr[id] = append(c.addr[id], map[string]any{"id": nid, "type": "Address", "address": a})
	}
	if b.ProfileDetails.Telephones != nil {
		t := b.ProfileDetails.Telephones.TelephoneInfo[0].Telephone
		c.tel[id] = append(c.tel[id], map[string]any{"id": nid, "type": "Telephone", "telephone": t})
	}
	return nil
}

func (c *profCloud) ProfilePreferences(_ context.Context, id string) ([]ohip.ProfilePreference, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]ohip.ProfilePreference(nil), c.prefs[id]...), nil
}

func (c *profCloud) AddProfilePreferences(_ context.Context, id string, body []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.puts = append(c.puts, string(body))
	var b transform.PreferencesBody
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	for _, g := range b.PreferenceCollections {
		for _, p := range g.Preference {
			c.prefs[id] = append(c.prefs[id], ohip.ProfilePreference{PreferenceKey: ohip.PreferenceKey{Type: g.PreferenceType, Value: p.PreferenceValue}, Global: &p.Global})
		}
	}
	return nil
}

// prefCatalogue is the testdata snapshot with preferences in groups: NS in SMOKING, HIGH in
// FLOOR, DUP in FLOOR and SPECIALS.
func prefCatalogue(t *testing.T) *catalogue.Catalogue {
	t.Helper()
	return prefCatalogueWith(t, `{"code":"NS","description":"","group":"SMOKING"},{"code":"HIGH","description":"","group":"FLOOR"},`+
		`{"code":"DUP","description":"","group":"FLOOR"},{"code":"DUP","description":"","group":"SPECIALS"}`)
}

// prefCatalogueWith is prefCatalogue with these preference items (JSON, without brackets).
func prefCatalogueWith(t *testing.T, items string) *catalogue.Catalogue {
	t.Helper()
	src, dir := "../../../testdata/catalogue", t.TempDir()
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		b, _ := os.ReadFile(filepath.Join(src, e.Name()))
		os.WriteFile(filepath.Join(dir, e.Name()), b, 0o644)
	}
	os.WriteFile(filepath.Join(dir, "preferences.json"), []byte(`{"items":[`+items+`],"list":"preferences","source":"cloud"}`), 0o644)
	os.WriteFile(filepath.Join(dir, "preferenceGroups.json"), []byte(`{"items":[{"code":"FLOOR","description":""},{"code":"SMOKING","description":""},{"code":"SPECIALS","description":""}],"list":"preferenceGroups","source":"cloud"}`), 0o644)
	cat, err := catalogue.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

func profEnv(t *testing.T, a FieldAction, csv string, cloud *profCloud, defaultLang string) Env {
	t.Helper()
	env := commentEnv(t, a, store.EntityProfile, csv, cloud)
	env.Resolver.Catalogue = prefCatalogue(t)
	if defaultLang != "" {
		env.Settings.DefaultLanguage = &defaultLang
	}
	return env
}

var addrAction, phoneAction, prefAction = FieldAction{ProfileAddress}, FieldAction{ProfilePhone}, FieldAction{ProfilePreference}

// TestProfileAddressCheckAndBody: the type through AddressTypesMapping (same code), the language
// through LanguageMappings or the setting defaultLanguage (unset = Error), the same address =
// Done, PRIMARY_YN Y while the profile has a primary address = Differs; the body is the
// collection's without empty lines or fields.
func TestProfileAddressCheckAndBody(t *testing.T) {
	cloud := newProfCloud()
	csv := "NAME_ID,ADDRESS_TYPE,ADDRESS1,ADDRESS2,ADDRESS3,CITY,ZIP_CODE,STATE,COUNTRY,LANGUAGE,PRIMARY_YN\n" +
		"V1,BUSINESS,9 Raffles Place,,,Singapore,048619,,sg,CS,N\n" + // 2: new, language CS -> E
		"V1,HOME,1  old street,,,SINGAPORE,100001,,SG,E,\n" + // 3: the cloud's address
		"V1,BILLING,5 Bay Road,,,Singapore,018956,,SG,E,Y\n" + // 4: primary asked, one exists
		"V1,NOPE,x,,,,,,,E,\n" + // 5: unmapped type
		"V1,BUSINESS,,,,Singapore,,,SG,E,\n" + // 6: no line
		"V1,BUSINESS,2 Road,,,Singapore,,,SG,XX,\n" + // 7: unmapped language
		"V1,BUSINESS,3 Road,,,Singapore,,,SG,,\n" // 8: no language, no default
	env := profEnv(t, addrAction, csv, cloud, "")
	rows := runCheck(t, addrAction, env)
	if got, want := lineStatuses(rows), "2:Ready 3:Done 4:Differs 5:Error 6:Error 7:Error 8:Error"; got != want {
		t.Fatalf("statuses = %s, want %s", got, want)
	}
	if rows[2].Cloud != "address id 301 (HOME)" || !strings.Contains(rows[6].Problem, "defaultLanguage") {
		t.Errorf("rows = %+v / %+v", rows[2], rows[6])
	}
	reqs, _ := addrAction.Plan(env, rows)
	want := `{"profileDetails":{"addresses":{"addressInfo":[{"address":{"addressLine":["9 Raffles Place"],"cityName":"Singapore","country":{"value":"SG"},"language":"E","postalCode":"048619","primaryInd":false,"type":"BUSINESS"}}]},"registeredProperty":"HRSSG"},"profileIdList":[{"id":"C1","type":"Profile"}]}`
	if len(reqs) != 1 || string(reqs[0].Body) != want || reqs[0].Path != "/crm/v1/profiles/C1" || reqs[0].Operation != "putProfile" {
		t.Fatalf("plan %+v\nwant %s", reqs, want)
	}

	env = profEnv(t, addrAction, "NAME_ID,ADDRESS_TYPE,ADDRESS1,LANGUAGE\nV1,BUSINESS,3 Road,\n", cloud, "E")
	rows = runCheck(t, addrAction, env)
	if rows[0].Status != "Ready" || !strings.Contains(rows[0].Target, "language E (defaultLanguage)") {
		t.Errorf("default language: %+v", rows[0])
	}
}

// TestProfileAddressPostLostStops: post and read-back (the earlier address still there by id);
// an earlier address lost fails the line and stops the run; a re-run sends nothing.
func TestProfileAddressPostLostStops(t *testing.T) {
	csv := "NAME_ID,ADDRESS_TYPE,ADDRESS1,CITY,LANGUAGE\nV1,BUSINESS,9 Raffles Place,Singapore,E\nV1,BILLING,5 Bay Road,Singapore,E\n"
	cloud := newProfCloud()
	env := profEnv(t, addrAction, csv, cloud, "")
	env.Settings.Workers = 1
	rows := runCheck(t, addrAction, env)
	addrAction.Post(context.Background(), env, rows)
	if lineStatuses(rows) != "2:Changed 3:Changed" || len(cloud.addr["C1"]) != 3 {
		t.Fatalf("post %s, %d addresses", lineStatuses(rows), len(cloud.addr["C1"]))
	}
	puts := len(cloud.puts)
	rows = runCheck(t, addrAction, env)
	addrAction.Post(context.Background(), env, rows)
	if lineStatuses(rows) != "2:Done 3:Done" || len(cloud.puts) != puts {
		t.Errorf("re-run %s, %d sent", lineStatuses(rows), len(cloud.puts)-puts)
	}

	cloud = newProfCloud()
	cloud.dropOthers = true
	env = profEnv(t, addrAction, csv, cloud, "")
	env.Settings.Workers = 1
	rows = runCheck(t, addrAction, env)
	addrAction.Post(context.Background(), env, rows)
	if lineStatuses(rows) != "2:Failed 3:Ready" || !strings.Contains(rows[0].Problem, "id 301") || len(cloud.puts) != 1 {
		t.Errorf("lost: %s %q, %d sent", lineStatuses(rows), rows[0].Problem, len(cloud.puts))
	}
}

// TestProfilePhone: the use type through PhoneMappings, the tech type given or derived (FAX for a
// fax use type), WEB refused, the same phone (digits) = Done, primary asked while one exists =
// Differs; putProfile telephones body; post, read-back and a re-run that sends nothing.
func TestProfilePhone(t *testing.T) {
	cloud := newProfCloud()
	env := profEnv(t, phoneAction, "NAME_ID,PHONE_TECH_TYPE,PHONE_USE_TYPE,PHONE_NUMBER,PHONE_EXT,PRIMARY_YN\n"+
		"V1,,BUSINESS,+65 6123 4567,204,N\n"+ // 2: PHONE derived
		"V1,,HOME FAX,+65 6123 0000,,\n"+ // 3: FAX derived
		"V1,PHONE,HOME,+6560000000,,\n"+ // 4: the cloud's phone (spaces aside)
		"V1,PHONE,MOBILE,+65 9000 0000,,Y\n"+ // 5: primary asked, one exists
		"V1,,WEB,www.x.com,,\n"+ // 6: a web address
		"V1,PAGER,HOME,1,,\n"+ // 7: tech type
		"V1,,NOPE,1,,\n", cloud, "") // 8: unmapped
	rows := runCheck(t, phoneAction, env)
	if got, want := lineStatuses(rows), "2:Ready 3:Ready 4:Done 5:Differs 6:Error 7:Error 8:Error"; got != want {
		t.Fatalf("statuses = %s, want %s", got, want)
	}
	if rows[1].Target != "FAX HOME FAX" || rows[3].Cloud != "phone id 601 (HOME)" {
		t.Errorf("rows = %+v / %+v", rows[1], rows[3])
	}
	reqs, _ := phoneAction.Plan(env, rows)
	want := `{"profileDetails":{"telephones":{"telephoneInfo":[{"telephone":{"extension":"204","phoneNumber":"+65 6123 4567","phoneTechType":"PHONE","phoneUseType":"BUSINESS","primaryInd":false}}]}},"profileIdList":[{"id":"C1","type":"Profile"}]}`
	if len(reqs) != 2 || string(reqs[0].Body) != want {
		t.Fatalf("plan %d\n got %s\nwant %s", len(reqs), reqs[0].Body, want)
	}
	if strings.Contains(string(reqs[1].Body), "extension") {
		t.Errorf("empty extension sent: %s", reqs[1].Body)
	}
	sum, err := phoneAction.Post(context.Background(), env, rows)
	if err != nil || sum.Changed != 2 || sum.Differs != 1 || len(cloud.tel["C1"]) != 3 {
		t.Fatalf("post %v %+v, %d phones", err, sum, len(cloud.tel["C1"]))
	}
	puts := len(cloud.puts)
	rows = runCheck(t, phoneAction, env)
	phoneAction.Post(context.Background(), env, rows)
	if rows[0].Status != "Done" || rows[1].Status != "Done" || len(cloud.puts) != puts {
		t.Errorf("re-run %s, %d sent", lineStatuses(rows), len(cloud.puts)-puts)
	}
}

// TestProfilePreference: the group from the V5 type and the code as the migration resolves them
// (a code not in the type's group = Error, known bug 5); the same group and code = Done; GLOBAL_YN;
// the migration's postPreference body; post and a re-run that sends nothing.
func TestProfilePreference(t *testing.T) {
	cloud := newProfCloud()
	env := profEnv(t, prefAction, "NAME_ID,PREFERENCE_TYPE,PREFERENCE,GLOBAL_YN\n"+
		"V1,PRS,NS,\n"+ // 2: SMOKING NS
		"V1,FLOOR,HIGH,\n"+ // 3: the cloud's
		"V1,SPE,NS,\n"+ // 4: NS is not in SPECIALS
		"V1,PRS,NS,Y\n"+ // 5: repeats 2's group and code (another GLOBAL_YN): same item
		"V1,,NS,\n"+ // 6: no type
		"V1,PRS,NS,maybe\n", cloud, "") // 7: GLOBAL_YN
	rows := runCheck(t, prefAction, env)
	if got, want := lineStatuses(rows), "2:Ready 3:Done 4:Error 5:Ignore 6:Error 7:Error"; got != want {
		t.Fatalf("statuses = %s, want %s", got, want)
	}
	if rows[0].Target != "SMOKING NS" || !strings.Contains(rows[2].Problem, "not in group SPECIALS") {
		t.Errorf("rows = %+v / %+v", rows[0], rows[2])
	}
	reqs, _ := prefAction.Plan(env, rows)
	want := `{"preferenceCollections":[{"preference":[{"global":false,"hotels":"HRSSG","preferenceValue":"NS"}],"preferenceType":"SMOKING"}],"profileIdList":{"id":"C1","type":"Profile"}}`
	if len(reqs) != 1 || string(reqs[0].Body) != want || reqs[0].Method != "POST" || reqs[0].Path != "/crm/v1/profiles/C1/preferences" {
		t.Fatalf("plan %+v\nwant %s", reqs, want)
	}
	if _, err := prefAction.Post(context.Background(), env, rows); err != nil || rows[0].Status != "Changed" || len(cloud.prefs["C1"]) != 2 {
		t.Fatalf("post %v: %s %v", err, lineStatuses(rows), cloud.prefs["C1"])
	}
	rows = runCheck(t, prefAction, env)
	prefAction.Post(context.Background(), env, rows)
	if rows[0].Status != "Done" || len(cloud.puts) != 1 {
		t.Errorf("re-run %s, %d sent", lineStatuses(rows), len(cloud.puts))
	}

	env = profEnv(t, prefAction, "NAME_ID,PREFERENCE_TYPE,PREFERENCE,GLOBAL_YN\nV1,PRS,NS,Y\n", newProfCloud(), "")
	rows = runCheck(t, prefAction, env)
	reqs, _ = prefAction.Plan(env, rows)
	if len(reqs) != 1 || !strings.Contains(string(reqs[0].Body), `"global":true`) || rows[0].Target != "SMOKING NS, global" {
		t.Errorf("global: %+v %s", rows[0], reqs)
	}
}

// TestProfilePreferenceGlobal (decisions.md 2026-11-23): an empty GLOBAL_YN takes OPERA Cloud's
// Global flag of the code; a Y or N that differs is sent as given and the target says so.
func TestProfilePreferenceGlobal(t *testing.T) {
	env := profEnv(t, prefAction, "NAME_ID,PREFERENCE_TYPE,PREFERENCE,GLOBAL_YN\n"+
		"V1,PRS,NS,\n"+ // 2: global in the cloud
		"V2,FLOOR,HIGH,Y\n"+ // 3: not global in the cloud, Y given
		"V3,PRS,NS,Y\n", newProfCloud(), "") // 4: Y, as the cloud
	env.Resolver.Catalogue = prefCatalogueWith(t, `{"code":"NS","description":"","global":true,"group":"SMOKING"},{"code":"HIGH","description":"","global":false,"group":"FLOOR"}`)
	rows := runCheck(t, prefAction, env)
	targets := []string{}
	for _, r := range rows {
		targets = append(targets, r.Target)
	}
	if got, want := strings.Join(targets, " / "), "SMOKING NS, global / FLOOR HIGH, global (OPERA Cloud: not global) / SMOKING NS, global"; got != want {
		t.Errorf("targets %s\nwant    %s", got, want)
	}
	reqs, _ := prefAction.Plan(env, rows)
	for _, r := range reqs {
		if !strings.Contains(string(r.Body), `"global":true`) {
			t.Errorf("%s: %s", r.Path, r.Body)
		}
	}
}
