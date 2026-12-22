package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"oxi2ohip/internal/store"
	"oxi2ohip/internal/utility"
	"oxi2ohip/internal/v5report/v5reporttest"
)

// fakeHousekeeping is an OPERA Cloud with rooms 0101-0103: the overview pages them, the PUT
// sets their status. puts lists the PUT bodies.
type fakeHousekeeping struct {
	mu    sync.Mutex
	rooms map[string]string
	puts  []string
}

func newFakeHousekeeping(t *testing.T) (*fakeHousekeeping, string) {
	f := &fakeHousekeeping{rooms: map[string]string{"0101": "Clean", "0102": "Clean", "0103": "OutOfOrder"}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/v1/tokens", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
	})
	mux.HandleFunc("GET /hsk/v1/hotels/AJM/housekeepingOverview", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		var rooms []string
		for id, st := range f.rooms {
			rooms = append(rooms, fmt.Sprintf(`{"roomId":%q,"housekeeping":{"housekeepingRoomStatus":{"housekeepingRoomStatus":%q}}}`, id, st))
		}
		fmt.Fprintf(w, `{"housekeepingRoomInfo":{"hasMore":false,"housekeepingRooms":{"room":[%s]}}}`, strings.Join(rooms, ","))
	})
	mux.HandleFunc("PUT /hsk/v1/hotels/AJM/rooms/status", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body struct {
			RoomList []struct {
				RoomID string `json:"roomId"`
			} `json:"roomList"`
			HousekeepingRoomStatus string `json:"housekeepingRoomStatus"`
		}
		json.Unmarshal(b, &body)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.puts = append(f.puts, string(b))
		for _, rm := range body.RoomList {
			f.rooms[rm.RoomID] = body.HousekeepingRoomStatus
		}
		fmt.Fprint(w, `{}`)
	})
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	old := newHTTPClient
	// A copy per connect: connectWith wraps the transport, and the read-only check must not
	// leave its wrapper on the client the live post gets.
	newHTTPClient = func() *http.Client { c := *srv.Client(); return &c }
	t.Cleanup(func() { newHTTPClient = old })
	return f, srv.URL
}

// TestUtilityRoomStatus: check is read-only and reports the bad lines; the dry run writes one
// request per status and changes nothing; the post sets the rooms and reads them back; a
// re-post sends nothing.
func TestUtilityRoomStatus(t *testing.T) {
	f, url := newFakeHousekeeping(t)
	env := writeEnv(t, url, "ALLOW_PRODUCTION=true\n")
	dir := t.TempDir()
	storePath := filepath.Join(dir, "runs", "store.db")
	base := []string{"--env", env, "--settings", filepath.Join(dir, "none.json"), "--mapping", t.TempDir(), "--store", storePath, "utility"}
	csv := filepath.Join(dir, "Room_Status.csv")
	write := func(s string) {
		if err := os.WriteFile(csv, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runU := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), append(append([]string{}, base...), args...), &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}

	// Check: one unknown status code and one unknown room are errors; nothing is written.
	write("RESORT,ROOM,ROOM_STATUS\nH,0101,DI\nH,0102,ZZ\nH,9999,DI\nH,0103,DI\n")
	code, out, errOut := runU("check", "room-status", csv)
	if code != exitProblems {
		t.Fatalf("check exit %d; %s %s", code, out, errOut)
	}
	for _, want := range []string{`"status": "Ready"`, `ROOM_STATUS \"ZZ\" is not one of`, `room \"9999\" is not in OPERA Cloud`, `"status": "Ignore"`} {
		if !strings.Contains(out, want) {
			t.Errorf("check output lacks %s:\n%s", want, out)
		}
	}
	if _, err := os.Stat(storePath); !os.IsNotExist(err) {
		t.Error("check created the job store")
	}

	// Dry run: one request per status, no PUT.
	write("RESORT,ROOM,ROOM_STATUS\nH,0101,DI\nH,0102,IP\nH,0103,DI\n")
	code, out, errOut = runU("post", "--dry-run", "room-status", csv)
	if code != exitOK {
		t.Fatalf("dry run exit %d; %s %s", code, out, errOut)
	}
	var dry utilityRun
	if err := json.Unmarshal([]byte(out), &dry); err != nil {
		t.Fatal(err)
	}
	reqs, _ := filepath.Glob(filepath.Join(dry.Out, "requests", "*.json"))
	if dry.Summary.Changed != 2 || dry.Summary.Ignored != 1 || len(reqs) != 2 || len(f.puts) != 0 {
		t.Errorf("dry run %+v, %d requests, %d puts", dry.Summary, len(reqs), len(f.puts))
	}
	if b, _ := os.ReadFile(reqs[0]); !strings.Contains(string(b), `"roomId": "0101"`) || !strings.Contains(string(b), `"housekeepingRoomStatus": "Dirty"`) {
		t.Errorf("request %s", b)
	}

	// Post, then post again: the second run sends nothing.
	code, out, errOut = runU("post", "room-status", csv)
	if code != exitOK {
		t.Fatalf("post exit %d; %s %s", code, out, errOut)
	}
	var live utilityRun
	json.Unmarshal([]byte(out), &live)
	if live.Summary.Changed != 2 || len(f.puts) != 2 || f.rooms["0101"] != "Dirty" || f.rooms["0102"] != "Inspected" {
		t.Errorf("post %+v puts %v rooms %v", live.Summary, f.puts, f.rooms)
	}
	code, out, _ = runU("post", "room-status", csv)
	json.Unmarshal([]byte(out), &live)
	if code != exitOK || len(f.puts) != 2 || live.Summary.Done != 2 || live.Summary.Changed != 0 {
		t.Errorf("re-post exit %d summary %+v puts %d", code, live.Summary, len(f.puts))
	}
	// The re-post's call log holds the token request and its one read (the overview); the PUTs
	// stay with the first post.
	st, err := store.OpenReadOnly(storePath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if n, err := st.CallCount(context.Background(), live.Run); err != nil || len(n) != 1 || n[200] != 2 || len(f.puts) != 2 {
		t.Errorf("re-post calls %v %v", n, err)
	}
}

func TestUtilityUsage(t *testing.T) {
	for _, args := range [][]string{{"utility"}, {"utility", "check", "room-status"}, {"utility", "check", "--dry-run", "room-status", "x.csv"}} {
		var stdout, stderr bytes.Buffer
		if code := run(context.Background(), args, &stdout, &stderr); code != exitError || !strings.Contains(stderr.String(), "usage") {
			t.Errorf("%v: exit %d %s", args, code, stderr.String())
		}
	}
}

// TestUtilityOutOfOrder: check reports the unmapped reason and reads only; the dry run plans one
// POST; the post creates the range and reads it back; a re-post sends nothing.
func TestUtilityOutOfOrder(t *testing.T) {
	var mu sync.Mutex
	var ranges []string // stored OO ranges, as JSON items
	posts := 0
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/v1/tokens", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
	})
	mux.HandleFunc("GET /bof/v1/hotels/AJM/businessDate", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"hotels":[{"hotelId":"AJM","businessDate":"2025-11-20"}]}`)
	})
	mux.HandleFunc("GET /lov/v1/listOfValues/OOSReasonsConfig", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"listOfValues":{"items":[{"code":"RN","description":"Renovation"},{"code":"OOO"}]}}`)
	})
	mux.HandleFunc("GET /hsk/v1/hotels/AJM/housekeepingOverview", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"housekeepingRoomInfo":{"hasMore":false,"housekeepingRooms":{"room":[{"roomId":"0101"},{"roomId":"0102"}]}}}`)
	})
	mux.HandleFunc("GET /hsk/v1/hotels/AJM/rooms/outOfOrderRooms", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if len(ranges) == 0 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		fmt.Fprintf(w, `{"housekeepingRooms":{"room":[%s]}}`, strings.Join(ranges, ","))
	})
	mux.HandleFunc("GET /hsk/v1/hotels/AJM/rooms/outOfServiceRooms", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /hsk/v1/hotels/AJM/rooms/outOfOrderRooms", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Criteria struct {
				RoomRangeList struct {
					RoomIDs        []string
					RoomOutOfOrder struct{ ReasonCode, ReturnStatus, Start, End string }
				}
			}
		}
		json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		defer mu.Unlock()
		posts++
		o := b.Criteria.RoomRangeList.RoomOutOfOrder
		for _, room := range b.Criteria.RoomRangeList.RoomIDs {
			ranges = append(ranges, fmt.Sprintf(`{"roomId":%q,"outOfOrder":[{"reasonCode":%q,"start":%q,"end":%q,"returnStatus":%q}]}`, room, o.ReasonCode, o.Start, o.End, o.ReturnStatus))
		}
		w.WriteHeader(http.StatusCreated)
	})
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	old := newHTTPClient
	newHTTPClient = func() *http.Client { c := *srv.Client(); return &c }
	t.Cleanup(func() { newHTTPClient = old })

	env := writeEnv(t, srv.URL, "ALLOW_PRODUCTION=true\n")
	dir := t.TempDir()
	mapDir := t.TempDir()
	os.WriteFile(filepath.Join(mapDir, "OutOfOrderReasonsMapping.json"), []byte(`{"defaultValue":"DEFAULT","migrateAsIs":false,"collection":{"RN":["RR"]}}`), 0o644)
	storePath := filepath.Join(dir, "runs", "store.db")
	base := []string{"--env", env, "--settings", filepath.Join(dir, "none.json"), "--mapping", mapDir, "--store", storePath, "utility"}
	csv := filepath.Join(dir, "OO_OS.csv")
	header := "RESORT,ROOM,REASON_CODE,BEGIN_DATE,END_DATE,ROOM_STATUS,RETURN_STATUS,REPAIR_REMARKS,COMPLETED_DATE\n"
	runU := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), append(append([]string{}, base...), args...), &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}

	os.WriteFile(csv, []byte(header+"H,0101,RR,2025-12-01,2025-12-03,OO,DI,Repaint,\nH,0102,ZZ,2025-12-01,2025-12-03,OO,DI,,\n"), 0o644)
	code, out, errOut := runU("check", "ooo-oos", csv)
	if code != exitProblems || !strings.Contains(out, `reason \"ZZ\" is not in OPERA Cloud`) || !strings.Contains(out, `"target": "OO RN 2025-12-01..2025-12-03, returns Dirty"`) {
		t.Fatalf("check exit %d: %s %s", code, out, errOut)
	}

	os.WriteFile(csv, []byte(header+"H,0101,RR,2025-12-01,2025-12-03,OO,DI,Repaint,\n"), 0o644)
	code, out, errOut = runU("post", "--dry-run", "ooo-oos", csv)
	var dry utilityRun
	json.Unmarshal([]byte(out), &dry)
	reqs, _ := filepath.Glob(filepath.Join(dry.Out, "requests", "*.json"))
	if code != exitOK || dry.Summary.Changed != 1 || len(reqs) != 1 || posts != 0 {
		t.Fatalf("dry run exit %d %+v %v posts %d: %s", code, dry.Summary, reqs, posts, errOut)
	}
	if b, _ := os.ReadFile(reqs[0]); !strings.Contains(string(b), `"operation": "postOutOfOrderRooms"`) || !strings.Contains(string(b), `"reasonCode": "RN"`) {
		t.Errorf("request %s", b)
	}

	code, out, errOut = runU("post", "ooo-oos", csv)
	var live utilityRun
	json.Unmarshal([]byte(out), &live)
	if code != exitOK || live.Summary.Changed != 1 || posts != 1 || live.Rows[0].Status != "Changed" {
		t.Fatalf("post exit %d %+v posts %d: %s %s", code, live.Summary, posts, out, errOut)
	}
	code, out, _ = runU("post", "ooo-oos", csv)
	json.Unmarshal([]byte(out), &live)
	if code != exitOK || posts != 1 || live.Summary.Done != 1 {
		t.Errorf("re-post exit %d %+v posts %d", code, live.Summary, posts)
	}
}

// TestUtilityDeposit: the check maps CS, finds one reservation (PMSID) and reports the other as
// waiting (exit 1); the dry run plans one POST; the post sends it and reads it back; a re-post
// sends nothing.
func TestUtilityDeposit(t *testing.T) {
	var mu sync.Mutex
	paid := 0.0
	posts := 0
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/v1/tokens", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
	})
	mux.HandleFunc("GET /bof/v1/hotels/AJM/businessDate", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"hotels":[{"hotelId":"AJM","businessDate":"2025-11-20"}]}`)
	})
	mux.HandleFunc("GET /lov/v1/listOfValues/Cashiers", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"listOfValues":{"items":[{"code":"7","description":"MIGRATION"}]}}`)
	})
	mux.HandleFunc("GET /lov/v1/listOfValues/hotels/AJM/paymentMethods", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"listOfValues":{"items":[{"code":"CA","description":"Cash"},{"code":"BK"}]}}`)
	})
	mux.HandleFunc("GET /rsv/v1/hotels/AJM/reservations", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("externalReferenceIds") != "111" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		fmt.Fprint(w, `{"reservations":{"reservationInfo":[{"reservationIdList":[{"id":"901","type":"Reservation"}],"externalReferences":[{"id":"111","idContext":"PMSID"}]}]}}`)
	})
	mux.HandleFunc("GET /rsv/v1/hotels/AJM/reservations/901", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		fmt.Fprintf(w, `{"reservations":{"reservation":[{"roomStay":{"arrivalDate":"2025-12-01","total":{"currencyCode":"SGD"}},"cashiering":{"revenuesAndBalances":{"totalDepositPaid":{"amount":%v}}}}]}}`, paid)
	})
	mux.HandleFunc("POST /csh/v1/hotels/AJM/reservations/901/depositPayments", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Criteria struct {
				PostingAmount struct{ Amount float64 }
				CashierID     int
			}
		}
		json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		defer mu.Unlock()
		posts++
		if b.Criteria.CashierID != 7 { // as UAT: no or another cashier is refused
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"title":"Invalid Cashier","o:errorCode":"FOF00094"}`)
			return
		}
		paid += b.Criteria.PostingAmount.Amount
		w.WriteHeader(http.StatusCreated)
	})
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	old := newHTTPClient
	newHTTPClient = func() *http.Client { c := *srv.Client(); return &c }
	t.Cleanup(func() { newHTTPClient = old })

	env := writeEnv(t, srv.URL, "ALLOW_PRODUCTION=true\n")
	dir := t.TempDir()
	mapDir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(`{"cashierId": 7, "migrationPaymentMethod": "CA", "extractIdColumn": "RESV_NAME_ID"}`), 0o644)
	storePath := filepath.Join(dir, "runs", "store.db")
	base := []string{"--env", env, "--settings", settings, "--mapping", mapDir, "--store", storePath, "utility"}
	csv := filepath.Join(dir, "Deposit_Ledger.csv")
	header := `"RESORT","RESV_NAME_ID","GUEST_NAME","ARRIVAL","CONFIRMATION_NO","CURRENCY","TOTAL_PAID_AMT","LAST_PAID_DATE","PAYMENT_METHOD"` + "\n"
	runU := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), append(append([]string{}, base...), args...), &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}

	os.WriteFile(csv, []byte(header+`"H","111","Guest","01-DEC-25","C1","SGD","10","30-OCT-25","CS"`+"\n"+`"H","222","Guest","01-DEC-25","C2","SGD","5","","CS"`+"\n"), 0o644)
	code, out, errOut := runU("check", "ooo-oos", csv)
	if code != exitError {
		t.Errorf("wrong kind accepted: %d %s", code, errOut)
	}
	code, out, errOut = runU("check", "deposit-ledger", csv)
	if code != exitOK || !strings.Contains(out, `"status": "Waiting"`) || !strings.Contains(out, `"reservation": "901"`) || !strings.Contains(out, `"target": "CA 10.00 SGD"`) || strings.Contains(out, "Guest") {
		t.Fatalf("check exit %d: %s %s", code, out, errOut)
	}

	code, out, errOut = runU("post", "--dry-run", "deposit-ledger", csv)
	var dry utilityRun
	json.Unmarshal([]byte(out), &dry)
	reqs, _ := filepath.Glob(filepath.Join(dry.Out, "requests", "*.json"))
	if code != exitProblems || dry.Summary.Changed != 1 || dry.Summary.Waiting != 1 || len(reqs) != 1 || posts != 0 {
		t.Fatalf("dry run exit %d %+v %v posts %d: %s", code, dry.Summary, reqs, posts, errOut)
	}

	code, out, errOut = runU("post", "deposit-ledger", csv)
	var live utilityRun
	json.Unmarshal([]byte(out), &live)
	if code != exitProblems || live.Summary.Changed != 1 || live.Summary.Waiting != 1 || posts != 1 || paid != 10 {
		t.Fatalf("post exit %d %+v posts %d paid %v: %s %s", code, live.Summary, posts, paid, out, errOut)
	}
	code, out, _ = runU("post", "deposit-ledger", csv)
	json.Unmarshal([]byte(out), &live)
	if posts != 1 || live.Summary.Done != 1 || live.Summary.Waiting != 1 {
		t.Errorf("re-post exit %d %+v posts %d", code, live.Summary, posts)
	}
}

// TestUtilityGuestLedger: lines without RESV_NAME_ID find the reservation in house in their room;
// the dry run plans two charges, the credit a negative one on the balance-forward code (no
// payment, no payment method needed, decisions.md 2026-12-01); the post sends both and finds them
// again by reference; a re-post sends nothing.
func TestUtilityGuestLedger(t *testing.T) {
	var mu sync.Mutex
	var refs []string
	var amounts []float64
	posts := map[string]int{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/v1/tokens", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
	})
	mux.HandleFunc("GET /lov/v1/listOfValues/Cashiers", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"listOfValues":{"items":[{"code":"24","description":"DEMO"}]}}`)
	})
	mux.HandleFunc("GET /lov/v1/listOfValues/hotels/AJM/paymentMethods", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"listOfValues":{"items":[{"code":"CA"}]}}`)
	})
	mux.HandleFunc("GET /bof/v1/hotels/AJM/businessDate", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"hotels":[{"hotelId":"AJM","businessDate":"2025-11-20"}]}`)
	})
	mux.HandleFunc("GET /lov/v1/listOfValues/hotels/AJM/transactionCodes", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"listOfValues":{"items":[{"code":"9451"}]}}`)
	})
	mux.HandleFunc("GET /hsk/v1/hotels/AJM/housekeepingOverview", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"housekeepingRoomInfo":{"hasMore":false,"housekeepingRooms":{"room":[{"roomId":"0101"}]}}}`)
	})
	mux.HandleFunc("GET /rsv/v1/hotels/AJM/reservations", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("roomId") != "0101" || r.URL.Query().Get("searchType") != "InHouse" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		fmt.Fprint(w, `{"reservations":{"reservationInfo":[{"reservationIdList":[{"id":"905155","type":"Reservation"}],"roomStay":{"roomId":"0101"}}]}}`)
	})
	mux.HandleFunc("GET /rsv/v1/hotels/AJM/reservations/905155", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"reservations":{"reservation":[{"reservationStatus":"InHouse","roomStay":{"total":{"currencyCode":"SGD"},"currentRoomInfo":{"roomId":"0101"}}}]}}`)
	})
	mux.HandleFunc("GET /csh/v1/hotels/AJM/transactions", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if len(refs) == 0 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var ps []string
		for i, ref := range refs {
			ps = append(ps, fmt.Sprintf(`{"reference":%q,"postedAmount":{"amount":%v}}`, ref, amounts[i]))
		}
		fmt.Fprintf(w, `{"reservationFolioInformation":[{"folioWindows":[{"folioWindowNo":1,"folios":[{"postings":[%s]}]}]}]}`, strings.Join(ps, ","))
	})
	post := func(kind string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var b struct {
				Criteria struct {
					CashierID        int
					PostingReference string
					Charges          *struct {
						PostingReference string
						Price            struct{ Amount float64 }
					} // one object, as the hotel's template
				}
			}
			json.NewDecoder(r.Body).Decode(&b)
			mu.Lock()
			defer mu.Unlock()
			posts[kind]++
			ref := b.Criteria.PostingReference
			if b.Criteria.Charges != nil {
				ref = b.Criteria.Charges.PostingReference
				amounts = append(amounts, b.Criteria.Charges.Price.Amount)
			}
			if b.Criteria.CashierID != 24 {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			refs = append(refs, ref)
			w.WriteHeader(http.StatusCreated)
		}
	}
	mux.HandleFunc("POST /csh/v1/hotels/AJM/reservations/905155/charges", post("charge"))
	mux.HandleFunc("POST /csh/v1/hotels/AJM/reservations/905155/payments", post("payment"))
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	old := newHTTPClient
	newHTTPClient = func() *http.Client { c := *srv.Client(); return &c }
	t.Cleanup(func() { newHTTPClient = old })

	env := writeEnv(t, srv.URL, "ALLOW_PRODUCTION=true\n")
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(`{"cashierId": 24, "migrationTransactionCode": "9451", "extractIdColumn": "RESV_NAME_ID"}`), 0o644)
	base := []string{"--env", env, "--settings", settings, "--mapping", t.TempDir(), "--store", filepath.Join(dir, "runs", "store.db"), "utility"}
	csv := filepath.Join(dir, "Guest_Ledger.csv")
	os.WriteFile(csv, []byte(`"CONFIRMATION_NO","EXTERNAL_REFERENCE","CURRENCY","GUEST_BALANCE","FOLIO_VIEW","GUEST_NAME","ROOM"`+"\n"+
		`"UAT16D","1","SGD","10","1","Smithersqz","0101"`+"\n"+`"UAT16D","1","SGD","-10","2","Smithersqz","0101"`+"\n"), 0o644)
	runU := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), append(append([]string{}, base...), args...), &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}
	code, out, errOut := runU("post", "--dry-run", "guest-ledger", csv)
	var dry utilityRun
	json.Unmarshal([]byte(out), &dry)
	reqs, _ := filepath.Glob(filepath.Join(dry.Out, "requests", "*.json"))
	if code != exitOK || dry.Summary.Changed != 2 || len(reqs) != 2 || len(posts) != 0 || strings.Contains(out, "Smithersqz") {
		t.Fatalf("dry run exit %d %+v %v: %s %s", code, dry.Summary, reqs, out, errOut)
	}
	code, out, errOut = runU("post", "guest-ledger", csv)
	var live utilityRun
	json.Unmarshal([]byte(out), &live)
	if code != exitOK || live.Summary.Changed != 2 || posts["charge"] != 2 || posts["payment"] != 0 || fmt.Sprint(amounts) != "[10 -10]" {
		t.Fatalf("post exit %d %+v posts %v amounts %v: %s %s", code, live.Summary, posts, amounts, out, errOut)
	}
	code, out, _ = runU("post", "guest-ledger", csv)
	json.Unmarshal([]byte(out), &live)
	if code != exitOK || live.Summary.Done != 2 || posts["charge"] != 2 || posts["payment"] != 0 {
		t.Errorf("re-post exit %d %+v posts %v", code, live.Summary, posts)
	}
}

// TestUtilityARLedger: the AR ledger end to end against a fake OPERA Cloud: the dry run writes one
// postAROldBalances request (the open part of the partly paid invoice; the account name from the
// cloud, never the CSV's); the post sends it once and reads it back; a re-post sends nothing.
func TestUtilityARLedger(t *testing.T) {
	var mu sync.Mutex
	var refs []string
	var amounts []float64
	posts := 0
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/v1/tokens", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
	})
	mux.HandleFunc("GET /lov/v1/listOfValues/Cashiers", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"listOfValues":{"items":[{"code":"24","description":"DEMO"}]}}`)
	})
	mux.HandleFunc("GET /lov/v1/listOfValues/hotels/AJM/paymentMethods", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"listOfValues":{"items":[{"code":"CA"}]}}`)
	})
	mux.HandleFunc("GET /ars/v1/accounts", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("accountNo") != "CO001" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		fmt.Fprint(w, `{"accountsDetails":[{"accountId":{"id":"4021","type":"AccountId"},"accountNo":"CO001","accountName":"Cloud Name","profileId":{"id":"77"}}]}`)
	})
	mux.HandleFunc("GET /ars/v1/invoicePayments/accounts/4021", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var ps []string
		for i, ref := range refs {
			ps = append(ps, fmt.Sprintf(`{"reference":"[Folio No. :13190876] %s ","amount":{"amount":%v}}`, ref, amounts[i])) // as UAT stores it
		}
		if len(ps) == 0 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		fmt.Fprintf(w, `{"details":[{"invoices":[%s]}]}`, strings.Join(ps, ","))
	})
	mux.HandleFunc("POST /ars/v1/oldBalances", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			OldBalances []struct {
				Posting struct {
					PostingReference string
					Amount           struct{ Amount float64 }
				}
			}
		}
		json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		defer mu.Unlock()
		posts++
		refs = append(refs, b.OldBalances[0].Posting.PostingReference)
		amounts = append(amounts, b.OldBalances[0].Posting.Amount.Amount)
		w.WriteHeader(http.StatusCreated)
	})
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	old := newHTTPClient
	newHTTPClient = func() *http.Client { c := *srv.Client(); return &c }
	t.Cleanup(func() { newHTTPClient = old })

	env := writeEnv(t, srv.URL, "ALLOW_PRODUCTION=true\n")
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(`{"cashierId": 24}`), 0o644)
	base := []string{"--env", env, "--settings", settings, "--mapping", t.TempDir(), "--store", filepath.Join(dir, "runs", "store.db"), "utility"}
	csv := filepath.Join(dir, "AR_Ledger.csv")
	os.WriteFile(csv, []byte("RESORT,ACCOUNT_NO,ACCOUNT_NAME,TRX_DATE,INVOICE_NO,FOLIO_NO,AMOUNT,CURRENCY,OPEN\n"+
		`AJM,CO001,"Csv,Name",2026-08-12,41100,13190876,20,SGD,10`+"\n"+`AJM,CO999,Later,2026-08-12,41101,13190877,5,SGD,5`+"\n"), 0o644)
	runU := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), append(append([]string{}, base...), args...), &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}
	code, out, errOut := runU("post", "--dry-run", "ar-ledger", csv)
	var dry utilityRun
	json.Unmarshal([]byte(out), &dry)
	reqs, _ := filepath.Glob(filepath.Join(dry.Out, "requests", "*.json"))
	// CO999 is not in the cloud: waiting, so the exit code reports a problem.
	if code != exitProblems || dry.Summary.Changed != 1 || dry.Summary.Waiting != 1 || len(reqs) != 1 || posts != 0 {
		t.Fatalf("dry run exit %d %+v %v: %s %s", code, dry.Summary, reqs, out, errOut)
	}
	b, _ := os.ReadFile(reqs[0])
	var req struct {
		Body struct {
			OldBalances []struct {
				AccountID struct{ AccountName string }
				Posting   struct {
					PostingReference string
					FolioNo          int64
					Amount           struct{ Amount float64 }
				}
				CashierID int
			}
		}
	}
	json.Unmarshal(b, &req)
	ob := req.Body.OldBalances
	if len(ob) != 1 || ob[0].AccountID.AccountName != "Cloud Name" || ob[0].Posting.Amount.Amount != 10 ||
		ob[0].Posting.PostingReference != "MIG-AR 41100" || ob[0].Posting.FolioNo != 13190876 || ob[0].CashierID != 24 {
		t.Errorf("request %s", b)
	}
	code, out, errOut = runU("post", "ar-ledger", csv)
	var live utilityRun
	json.Unmarshal([]byte(out), &live)
	if code != exitProblems || live.Summary.Changed != 1 || posts != 1 {
		t.Fatalf("post exit %d %+v posts %d: %s %s", code, live.Summary, posts, out, errOut)
	}
	_, out, _ = runU("post", "ar-ledger", csv)
	json.Unmarshal([]byte(out), &live)
	if live.Summary.Done != 1 || live.Summary.Waiting != 1 || posts != 1 {
		t.Errorf("re-post %+v posts %d", live.Summary, posts)
	}
}

// TestUtilityCompareAR: `utility compare` reads the V5 report, checks the export read-only and
// prints each report line with what the export and OPERA Cloud hold, then an invoice an earlier
// run posted that V5 no longer has (phase 62b); compare.json names the files compared by their
// hashes and when OPERA Cloud was read; the job store stays as it was. A report that does not add
// up is refused before any OPERA Cloud call.
func TestUtilityCompareAR(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	mux := http.NewServeMux()
	count := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			calls++
			mu.Unlock()
			h(w, r)
		}
	}
	mux.HandleFunc("POST /oauth/v1/tokens", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
	})
	mux.HandleFunc("GET /ars/v1/accounts", count(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("accountNo") != "CO001" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		fmt.Fprint(w, `{"accountsDetails":[{"accountId":{"id":"4021","type":"AccountId"},"accountNo":"CO001","accountName":"Cloud Name","profileId":{"id":"77"}}]}`)
	}))
	mux.HandleFunc("GET /ars/v1/invoicePayments/accounts/4021", count(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"details":[{"invoices":[{"reference":"[Folio No. :1] MIG-AR 41100 ","amount":{"amount":10}},{"reference":"[Folio No. :9] MIG-AR 41099 ","amount":{"amount":4}}]}]}`)
	}))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected call %s %s", r.Method, r.URL.Path) // nothing is posted
		w.WriteHeader(http.StatusNotFound)
	})
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	old := newHTTPClient
	newHTTPClient = func() *http.Client { c := *srv.Client(); return &c }
	t.Cleanup(func() { newHTTPClient = old })

	env := writeEnv(t, srv.URL, "ALLOW_PRODUCTION=true\n")
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(`{}`), 0o644) // no cashier: a comparison posts nothing
	csvPath := filepath.Join(dir, "AR_Ledger.csv")
	os.WriteFile(csvPath, []byte("RESORT,ACCOUNT_NO,ACCOUNT_NAME,TRX_DATE,INVOICE_NO,FOLIO_NO,AMOUNT,CURRENCY,OPEN\n"+
		"AJM,CO001,A,2026-08-12,41100,1,10,THB,10\nAJM,CO001,A,2026-08-12,41101,2,5,THB,5\nAJM,CO999,B,2026-08-12,41102,3,7,THB,7\n"), 0o644)
	// 41099 was posted by an earlier run and paid in V5 since: neither the report nor the export has it.
	storePath := filepath.Join(dir, "runs", "store.db")
	postedInvoice(t, storePath, "CO001/41099", "4021")
	jobsBefore := storeJobs(t, storePath)
	report := func(grand string) string {
		p := filepath.Join(t.TempDir(), "AR Detailed Aging.pdf")
		err := v5reporttest.WritePDF(p, []v5reporttest.Text{
			{X: 332, Y: 550, S: "AR Detailed Aging"},
			{X: 9, Y: 511, S: "Guest Name"}, {X: 116, Y: 511, S: "Invoice No."}, {X: 223, Y: 511, S: "Post Date"}, {X: 500, Y: 511, S: "Total"},
			{X: 7, Y: 477, S: "Name One"}, {X: 116, Y: 477, S: "CO001"},
			{X: 9, Y: 461, S: "Guest A"}, {X: 116, Y: 461, S: "41100"}, {X: 223, Y: 461, S: "12/08/26"}, {X: 500, Y: 461, S: "10.00"},
			{X: 9, Y: 448, S: "Guest B"}, {X: 116, Y: 448, S: "41101"}, {X: 223, Y: 448, S: "12/08/26"}, {X: 500, Y: 448, S: "6.00"},
			{X: 185, Y: 433, S: "Total"}, {X: 500, Y: 433, S: "16.00"},
			{X: 7, Y: 418, S: "Name Two"}, {X: 116, Y: 418, S: "CO999"},
			{X: 9, Y: 403, S: "Guest C"}, {X: 116, Y: 403, S: "41102"}, {X: 223, Y: 403, S: "12/08/26"}, {X: 500, Y: 403, S: "7.00"},
			{X: 185, Y: 390, S: "Total"}, {X: 500, Y: 390, S: "7.00"},
			{X: 185, Y: 370, S: "Grand Total"}, {X: 500, Y: 370, S: grand},
		})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	runU := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		base := []string{"--env", env, "--settings", settings, "--mapping", t.TempDir(), "--store", filepath.Join(dir, "runs", "store.db"), "utility", "compare"}
		code := run(context.Background(), append(base, args...), &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}
	reportPath, start := report("23.00"), time.Now().UTC().Truncate(time.Second)
	code, out, errOut := runU("ar-ledger", csvPath, reportPath)
	var got utilityComparison
	json.Unmarshal([]byte(out), &got)
	status := map[string]string{}
	for _, r := range got.Rows {
		status[r.Key] = r.Status + "|" + r.Report + "|" + r.CSV + "|" + r.Cloud
	}
	want := map[string]string{"41100": "Match|10.00|10.00|10.00", "41101": "CSV differs|6.00|5.00|", "41102": "Not in OPERA Cloud|7.00|7.00|",
		"41099": "Only in OPERA Cloud|||4.00"}
	if code != exitProblems || fmt.Sprint(status) != fmt.Sprint(want) {
		t.Fatalf("exit %d rows %v: %s %s", code, status, out, errOut)
	}
	if last := got.Totals[len(got.Totals)-1]; last.Printed != "23.00" || last.CSV != "22.00" || last.Cloud != "14.00" {
		t.Errorf("totals %+v", got.Totals)
	}
	csvHash, _ := utility.FileHash(csvPath)
	reportHash, _ := utility.FileHash(reportPath)
	readAt, err := time.Parse(time.RFC3339, got.ReadAt)
	if got.CSVFile != csvPath || got.CSVHash != csvHash || got.Report != reportPath || got.ReportHash != reportHash || csvHash == reportHash ||
		err != nil || readAt.Before(start) || readAt.After(time.Now()) {
		t.Errorf("files and time %+v (%v)", got, err)
	}
	if after := storeJobs(t, storePath); after != jobsBefore {
		t.Errorf("job store changed:\n%s\nwas\n%s", after, jobsBefore)
	}
	b, err := os.ReadFile(filepath.Join(got.Out, "compare.csv"))
	if err != nil || !strings.Contains(string(b), "CSV differs,CO001,41101") || strings.Contains(string(b), "Guest") {
		t.Errorf("compare.csv %v:\n%s", err, b)
	}
	before := calls
	code, _, errOut = runU("ar-ledger", csvPath, report("24.00"))
	if code != exitError || !strings.Contains(errOut, "report not read completely") || calls != before {
		t.Errorf("bad report: exit %d calls %d->%d %s", code, before, calls, errOut)
	}
	if code, _, errOut = runU("room-status", csvPath, report("23.00")); code != exitError || !strings.Contains(errOut, "not the PDF") {
		t.Errorf("room-status: exit %d %s", code, errOut)
	}
	if code, _, _ = runU("ar-ledger", csvPath); code != exitError {
		t.Errorf("missing report: exit %d", code)
	}
}

// postedInvoice records an AR invoice as posted by an earlier run on the cloud account dst.
func postedInvoice(t *testing.T, path, key, dst string) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	j, err := st.Enqueue(ctx, store.EntityARLedger, key, store.StepPosting, "earlier.csv", "h0")
	if err == nil {
		j, err = st.Begin(ctx, j)
	}
	if err == nil {
		_, err = st.Done(ctx, j, dst)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// storeJobs prints every job of a store, to see that a command left it as it was.
func storeJobs(t *testing.T, path string) string {
	t.Helper()
	st, err := store.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	jobs, err := st.Jobs(context.Background(), time.Time{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%+v", jobs)
}

// TestUtilityPostLines: a ledger post sends its Ready lines even when other lines are in error
// or wait; --lines sends only the chosen lines; a chosen line that is not Ready stops the post
// with nothing sent; --lines is for the ledger kinds only.
func TestUtilityPostLines(t *testing.T) {
	var mu sync.Mutex
	var refs []string
	var amounts []float64
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/v1/tokens", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
	})
	mux.HandleFunc("GET /lov/v1/listOfValues/Cashiers", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"listOfValues":{"items":[{"code":"24","description":"DEMO"}]}}`)
	})
	mux.HandleFunc("GET /lov/v1/listOfValues/hotels/AJM/paymentMethods", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"listOfValues":{"items":[{"code":"CA"}]}}`)
	})
	mux.HandleFunc("GET /ars/v1/accounts", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("accountNo") != "CO001" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		fmt.Fprint(w, `{"accountsDetails":[{"accountId":{"id":"4021","type":"AccountId"},"accountNo":"CO001","accountName":"Cloud Name","profileId":{"id":"77"}}]}`)
	})
	mux.HandleFunc("GET /ars/v1/invoicePayments/accounts/4021", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var ps []string
		for i, ref := range refs {
			ps = append(ps, fmt.Sprintf(`{"reference":"[Folio No. :1] %s ","amount":{"amount":%v}}`, ref, amounts[i]))
		}
		if len(ps) == 0 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		fmt.Fprintf(w, `{"details":[{"invoices":[%s]}]}`, strings.Join(ps, ","))
	})
	mux.HandleFunc("POST /ars/v1/oldBalances", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			OldBalances []struct {
				Posting struct {
					PostingReference string
					Amount           struct{ Amount float64 }
				}
			}
		}
		json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		defer mu.Unlock()
		refs = append(refs, b.OldBalances[0].Posting.PostingReference)
		amounts = append(amounts, b.OldBalances[0].Posting.Amount.Amount)
		w.WriteHeader(http.StatusCreated)
	})
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	old := newHTTPClient
	newHTTPClient = func() *http.Client { c := *srv.Client(); return &c }
	t.Cleanup(func() { newHTTPClient = old })

	env := writeEnv(t, srv.URL, "ALLOW_PRODUCTION=true\n")
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(`{"cashierId": 24}`), 0o644)
	csvPath := filepath.Join(dir, "AR_Ledger.csv")
	// Line 2 Ready, line 3 Ready, line 4 Error (folio number not a number), line 5 waits (account not in OC).
	os.WriteFile(csvPath, []byte("RESORT,ACCOUNT_NO,ACCOUNT_NAME,TRX_DATE,INVOICE_NO,FOLIO_NO,AMOUNT,CURRENCY,OPEN\n"+
		"AJM,CO001,A,2026-08-12,41100,1,10,SGD,10\nAJM,CO001,A,2026-08-12,41101,2,5,SGD,5\n"+
		"AJM,CO001,A,2026-08-12,41102,F3,5,SGD,5\nAJM,CO999,B,2026-08-12,41103,4,7,SGD,7\n"), 0o644)
	runU := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		base := []string{"--env", env, "--settings", settings, "--mapping", t.TempDir(), "--store", filepath.Join(dir, "runs", "store.db"), "utility"}
		code := run(context.Background(), append(base, args...), &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}
	sent := func() string { mu.Lock(); defer mu.Unlock(); return strings.Join(refs, ",") }

	if code, _, errOut := runU("post", "ar-ledger", csvPath, "--lines", "4"); code != exitError || !strings.Contains(errOut, "line 4 is Error") || sent() != "" {
		t.Fatalf("error line chosen: exit %d sent %q: %s", code, sent(), errOut)
	}
	code, out, errOut := runU("post", "ar-ledger", csvPath, "--lines", "3")
	var got utilityRun
	json.Unmarshal([]byte(out), &got)
	if code != exitProblems || sent() != "MIG-AR 41101" || got.Summary.Changed != 1 || got.Summary.Invalid != 1 || got.Summary.Waiting != 1 {
		t.Fatalf("one line: exit %d sent %q %+v: %s", code, sent(), got.Summary, errOut)
	}
	if got.Rows[0].Status != "Ignore" || !strings.Contains(got.Rows[0].Problem, "not selected") {
		t.Errorf("line 2 %+v", got.Rows[0])
	}
	// Post all ready: the error and the waiting line do not stop line 2; line 3 is done.
	code, out, _ = runU("post", "ar-ledger", csvPath)
	json.Unmarshal([]byte(out), &got)
	if sent() != "MIG-AR 41101,MIG-AR 41100" || got.Summary.Changed != 1 || got.Summary.Done != 1 {
		t.Errorf("all ready: exit %d sent %q %+v", code, sent(), got.Summary)
	}
	if code, _, errOut := runU("post", "ar-ledger", csvPath, "--lines", "x"); code != exitError || !strings.Contains(errOut, "CSV line numbers") {
		t.Errorf("bad --lines: %d %s", code, errOut)
	}
	if code, _, errOut := runU("post", "room-status", csvPath, "--lines", "2"); code != exitError || !strings.Contains(errOut, "--lines is for the ledger kinds") {
		t.Errorf("room-status --lines: %d %s", code, errOut)
	}
	if code, _, _ := runU("check", "ar-ledger", csvPath, "--lines", "2"); code != exitError {
		t.Errorf("check --lines: %d", code)
	}
}
