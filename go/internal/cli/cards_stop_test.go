package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/transform"
)

// TestPostCardNumbersStops: a live post stops on a file that is there but cannot be read, and
// on a cancel; a file that is only bad XML does not stop it.
func TestPostCardNumbersStops(t *testing.T) {
	dir := t.TempDir()
	held := filepath.Join(dir, "held.xml") // a folder: it is there, and reading it is refused
	os.Mkdir(held, 0o755)
	bad := filepath.Join(dir, "bad.xml")
	os.WriteFile(bad, []byte("<Reservation>"), 0o644)
	on := config.Settings{PostCardNumbers: true}
	var opt transform.ReservationOptions
	var stderr bytes.Buffer
	if _, err := postCardNumbers(context.Background(), &opt, []string{bad, held}, on, &stderr); err == nil || !strings.Contains(err.Error(), held) {
		t.Errorf("held file: %v", err)
	}
	if v, err := postCardNumbers(context.Background(), &opt, []string{bad}, on, &stderr); err != nil || v == nil {
		t.Errorf("bad XML: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if v, err := postCardNumbers(ctx, &opt, []string{bad}, on, &stderr); err == nil || v != nil || !strings.Contains(err.Error(), "nothing was sent") {
		t.Errorf("stopped: %v", err)
	}
}

// TestNoTokenFile: one message without a token file, none with postCardNumbers on.
func TestNoTokenFile(t *testing.T) {
	for body, want := range map[string]bool{`{}`: true, `{"postCardNumbers": true}`: false} {
		p := filepath.Join(t.TempDir(), "settings.json")
		os.WriteFile(p, []byte(body), 0o644)
		var stderr bytes.Buffer
		noTokenFile(&globals{settings: p, tokens: defaultTokens}, &stderr)
		if strings.Contains(stderr.String(), "no token file") != want {
			t.Errorf("%s: %q", body, stderr.String())
		}
	}
}
