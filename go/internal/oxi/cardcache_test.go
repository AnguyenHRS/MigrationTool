package oxi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// cacheFile is one reservation with one card (industry test numbers only).
func cacheFile(rid, cardType, number string) string {
	return `<?xml version="1.0"?>
<Reservation xmlns="reservation.fidelio.5.0">
  <reservationID>` + rid + `</reservationID>
  <ResCreditCards><ResCreditCard><CreditCard><creditCardCode>` + cardType + `</creditCardCode><creditCardNumber>` + number + `</creditCardNumber></CreditCard></ResCreditCard></ResCreditCards>
</Reservation>`
}

// writeIn writes body to dir/name with a set time, so a change is always seen.
func writeIn(t *testing.T, dir, name, body string, at time.Time) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, at, at); err != nil {
		t.Fatal(err)
	}
	return p
}

// countOpens counts the files opened for their cards until the test ends.
func countOpens(t *testing.T) *int {
	t.Helper()
	open := openCardFile
	t.Cleanup(func() { openCardFile = open })
	n := 0
	openCardFile = func(path string) (io.ReadCloser, error) {
		n++
		return open(path)
	}
	return &n
}

func readFresh(t *testing.T, paths []string) *CardVault {
	t.Helper()
	v, _, _, err := ReadCardNumbers(context.Background(), paths)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func readCached(t *testing.T, paths []string, c *CardCache) *CardVault {
	t.Helper()
	v, _, _, err := ReadCardNumbersCached(context.Background(), paths, c)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// TestCardCacheSecondReadOpensNothing: unchanged files are not opened again, and the cards are
// the same as a fresh reading.
func TestCardCacheSecondReadOpensNothing(t *testing.T) {
	dir, at := t.TempDir(), time.Now().Add(-time.Hour)
	paths := []string{
		writeIn(t, dir, "a.xml", cacheFile("1", "VA", "4111111111111111"), at),
		writeIn(t, dir, "b.xml", cacheFile("2", "MC", "5555555555554444"), at),
		writeIn(t, dir, "c.xml", cacheFile("3", "AX", "378282246310005"), at),
	}
	opens := countOpens(t)
	c := NewCardCache()
	first := readCached(t, paths, c)
	if *opens != 3 || c.Len() != 3 {
		t.Fatalf("first read: %d opens, %d cached", *opens, c.Len())
	}
	*opens = 0
	second := readCached(t, paths, c)
	if *opens != 0 {
		t.Errorf("second read opened %d files", *opens)
	}
	if !reflect.DeepEqual(first.cards, second.cards) || !reflect.DeepEqual(second.cards, readFresh(t, paths).cards) {
		t.Error("cached cards differ from a fresh reading")
	}
}

// TestCardCacheChangedAddedRemoved: a file changed, added or removed between the two parts gives
// the same cards as a fresh reading, and only the changed and added files are opened.
func TestCardCacheChangedAddedRemoved(t *testing.T) {
	dir, at := t.TempDir(), time.Now().Add(-time.Hour)
	a := writeIn(t, dir, "a.xml", cacheFile("1", "VA", "4111111111111111"), at)
	b := writeIn(t, dir, "b.xml", cacheFile("2", "MC", "5555555555554444"), at)
	gone := writeIn(t, dir, "c.xml", cacheFile("3", "AX", "378282246310005"), at)
	c := NewCardCache()
	readCached(t, []string{a, b, gone}, c)

	// b changes (another card, same size is not needed: the time moves), c leaves, d comes.
	writeIn(t, dir, "b.xml", cacheFile("2", "DS", "6011111111111117"), at.Add(time.Minute))
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	d := writeIn(t, dir, "d.xml", cacheFile("4", "JC", "3530111333300000"), at)
	paths := []string{a, b, d}

	opens := countOpens(t)
	got := readCached(t, paths, c)
	if *opens != 2 {
		t.Errorf("opened %d files, want 2 (the changed and the added one)", *opens)
	}
	if want := readFresh(t, paths); !reflect.DeepEqual(got.cards, want.cards) {
		t.Errorf("cards differ from a fresh reading:\n got %v\nwant %v", keys(got), keys(want))
	}
	if got.Has("3", "0005") || got.Has("2", "4444") || !got.Has("2", "1117") || !got.Has("4", "0000") {
		t.Errorf("cards %v", keys(got))
	}

	// Same size, only the time changed: read again.
	writeIn(t, dir, "a.xml", cacheFile("1", "VA", "4111111111111111"), at.Add(2*time.Minute))
	*opens = 0
	readCached(t, paths, c)
	if *opens != 1 {
		t.Errorf("a touched file: %d opens, want 1", *opens)
	}
}

// TestCardCacheSameWinner: two files with the same reservation and last 4 digits give the same
// winner with and without the cache, in both orders.
func TestCardCacheSameWinner(t *testing.T) {
	dir, at := t.TempDir(), time.Now().Add(-time.Hour)
	full := writeIn(t, dir, "full.xml", cacheFile("7", "VA", "4111111111111111"), at)
	other := writeIn(t, dir, "other.xml", cacheFile("7", "VAW", "4111111111111111"), at)
	masked := writeIn(t, dir, "masked.xml", cacheFile("7", "VA", "XXXXXXXXXXXX1111"), at)
	for _, paths := range [][]string{{full, other}, {other, full}, {full, masked}, {masked, full}} {
		c := NewCardCache()
		readCached(t, paths, c) // fills the cache
		got, want := readCached(t, paths, c), readFresh(t, paths)
		if !reflect.DeepEqual(got.cards, want.cards) {
			t.Errorf("%v: cached %v, fresh %v", names(paths), got.cards[cardKey{"7", "1111"}].cardType, want.cards[cardKey{"7", "1111"}].cardType)
		}
	}
	// The rules themselves: a later full number wins; a masked value never replaces a full one.
	if _, typ, _, _ := readFresh(t, []string{full, other}).Number("7", "1111"); typ != "VAW" {
		t.Errorf("later full number: type %s", typ)
	}
	if _, _, asIs, _ := readFresh(t, []string{full, masked}).Number("7", "1111"); asIs {
		t.Error("a masked value replaced the full number")
	}
}

// TestCardCacheNotKept: held and unreadable files are not cached (read again next time); a stop
// gives no vault.
func TestCardCacheNotKept(t *testing.T) {
	dir, at := t.TempDir(), time.Now().Add(-time.Hour)
	good := writeIn(t, dir, "good.xml", cacheFile("1", "VA", "4111111111111111"), at)
	bad := writeIn(t, dir, "bad.xml", "<Reservation><reservationID>2</reserv", at)
	held := writeIn(t, dir, "held.xml", cacheFile("3", "MC", "5555555555554444"), at)
	open, waits := openCardFile, cardRetries
	t.Cleanup(func() { openCardFile, cardRetries = open, waits })
	cardRetries = nil
	openCardFile = func(path string) (io.ReadCloser, error) {
		if path == held {
			return nil, &os.PathError{Op: "open", Path: path, Err: errors.New("used by another process")}
		}
		return open(path)
	}
	c := NewCardCache()
	_, skipped, locked, err := ReadCardNumbersCached(context.Background(), []string{good, bad, held}, c)
	if err != nil || len(skipped) != 1 || len(locked) != 1 || c.Len() != 1 {
		t.Fatalf("skipped %v locked %v err %v cached %d", skipped, locked, err, c.Len())
	}
	// The second part reports them again.
	_, skipped, locked, _ = ReadCardNumbersCached(context.Background(), []string{good, bad, held}, c)
	if len(skipped) != 1 || len(locked) != 1 {
		t.Errorf("second part: skipped %v locked %v", skipped, locked)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if v, _, _, err := ReadCardNumbersCached(ctx, []string{good}, c); v != nil || !errors.Is(err, context.Canceled) {
		t.Errorf("stopped: vault %v err %v", v != nil, err)
	}
}

// TestCardCacheRedacted: the cache never shows a number when printed or marshalled.
func TestCardCacheRedacted(t *testing.T) {
	dir := t.TempDir()
	p := writeIn(t, dir, "a.xml", cacheFile("1", "VA", "4111111111111111"), time.Now())
	c := NewCardCache()
	readCached(t, []string{p}, c)
	j, _ := json.Marshal(struct{ C *CardCache }{c})
	for _, s := range []string{fmt.Sprint(c), fmt.Sprintf("%v %+v %#v %s", c, c, c, c), string(j)} {
		if strings.Contains(s, "4111") || !strings.Contains(s, "[redacted]") {
			t.Errorf("printed %q", s)
		}
	}
}

// TestCardCacheContext: the cache travels in the context; none = nil.
func TestCardCacheContext(t *testing.T) {
	c := NewCardCache()
	if CardCacheFrom(WithCardCache(context.Background(), c)) != c || CardCacheFrom(context.Background()) != nil {
		t.Error("cache not carried")
	}
}

func keys(v *CardVault) []cardKey {
	var out []cardKey
	for k := range v.cards {
		out = append(out, k)
	}
	return out
}

func names(paths []string) []string {
	var out []string
	for _, p := range paths {
		out = append(out, filepath.Base(p))
	}
	return out
}
