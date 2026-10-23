package orchestrator

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"oxi2ohip/internal/store"
)

// taggingCloud is the fake cloud that also notes which job each create call was made for (the
// context tag the HttpRequest log reads).
type taggingCloud struct {
	*fakeCloud
	mu   sync.Mutex
	jobs []string
}

func (c *taggingCloud) note(ctx context.Context, call string) {
	j, _ := store.JobFrom(ctx)
	c.mu.Lock()
	c.jobs = append(c.jobs, call+" "+j.Entity+":"+j.SrcID+":"+j.Step)
	c.mu.Unlock()
}

func (c *taggingCloud) CreateProfile(ctx context.Context, op string, body []byte) (string, error) {
	c.note(ctx, "profile")
	return c.fakeCloud.CreateProfile(ctx, op, body)
}

func (c *taggingCloud) CreateReservation(ctx context.Context, body []byte) (string, error) {
	c.note(ctx, "reservation")
	return c.fakeCloud.CreateReservation(ctx, body)
}

func (c *taggingCloud) CreateRouting(ctx context.Context, id string, body []byte) error {
	c.note(ctx, "routing")
	return c.fakeCloud.CreateRouting(ctx, id, body)
}

// TestPostRecords: each job's calls carry its entity, V5 ID and step; a created reservation gets
// its confirmation number; the run's files are in RawFile (Create, then Update after the file
// changed: NotUpdated, as posted records are not updated), with their status.
func TestPostRecords(t *testing.T) {
	ctx := context.Background()
	cloud := &taggingCloud{fakeCloud: newFakeCloud()}
	files := copyReservations(t, "30081651")
	path := filepath.Join(t.TempDir(), "store.db")
	st := openStore(t, path)
	res, err := Post(ctx, files, postOptions(t, st, cloud))
	if err != nil || res.Reservations.Created != 1 {
		t.Fatalf("%+v %v", res.Reservations, err)
	}
	got := strings.Join(cloud.jobs, ",")
	if !strings.Contains(got, "reservation reservation:30081651:create") || !strings.Contains(got, "profile profile:") {
		t.Errorf("tags %s", got)
	}
	for _, j := range cloud.jobs {
		if strings.HasSuffix(j, "::") {
			t.Errorf("call outside a job: %s", j)
		}
	}
	id, _, _ := st.DstID(ctx, store.EntityReservation, "30081651")
	if c, _ := st.Confirmation(ctx, store.EntityReservation, "30081651"); c != "C"+id {
		t.Errorf("confirmation %q for %s", c, id)
	}

	b, _ := os.ReadFile(files[0])
	os.WriteFile(files[0], append(b, '\n'), 0o644)
	Post(ctx, files, postOptions(t, st, cloud))
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT FileType, Operation, FileProcessingStatus, Version FROM RawFile ORDER BY CreateDateTime`)
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	for rows.Next() {
		var typ, op, status, ver string
		rows.Scan(&typ, &op, &status, &ver)
		seen = append(seen, typ+":"+op+":"+status+":"+ver)
	}
	rows.Close()
	if strings.Join(seen, ",") != "Reservation:Create:Done:reservation.fidelio.5.0,Reservation:Update:NotUpdated:reservation.fidelio.5.0" {
		t.Errorf("RawFile %v", seen)
	}
	var status, conf string
	if err := db.QueryRow(`SELECT CreateStatus, DstConfirmationId FROM Reservation WHERE SrcId = '30081651'`).Scan(&status, &conf); err != nil || status != "Success" || conf != "C"+id {
		t.Errorf("Reservation view %q %q %v", status, conf, err)
	}
}
