package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/orchestrator"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/transform"
)

// withCardNumbers reads the export's full card numbers when the setting postCardNumbers is
// on (decisions.md 2026-10-31) and lets the transformer send a card without a token as the
// {{card:...}} placeholder. The vault stays in memory; nil when the setting is off.
// A file whose numbers cannot be read does not stop the run: the full parse reports it as a
// file error, so it goes to Failed with nothing posted, and the other files go on. A file held
// by another program is different, as it may open later without its card: locked names those, and a
// live post stops on them. A cancelled ctx is an error. cache (phase 56b) is only for the
// app's Check (validate): every other caller passes nil and reads every file.
func withCardNumbers(ctx context.Context, opt *transform.ReservationOptions, files []string, s config.Settings, cache *oxi.CardCache, stderr io.Writer) (*oxi.CardVault, []string, error) {
	if !s.PostCardNumbers {
		return nil, nil, nil
	}
	v, skipped, locked, err := oxi.ReadCardNumbersCached(ctx, files, cache)
	if err != nil {
		return nil, nil, fmt.Errorf("reading the card numbers: %w", err)
	}
	for _, f := range locked {
		fmt.Fprintf(stderr, "warning: card numbers of %s not read: the file is open in another program; a post stops on it\n", f)
	}
	for _, f := range skipped {
		fmt.Fprintf(stderr, "warning: card numbers of %s not read: the file cannot be read as XML (reported with the file's other problems)\n", f)
	}
	opt.HasCardNumber = v.Has
	opt.CardAsIs = v.AsIs
	opt.CardBrand = v.Brand
	if opt.HasToken == nil {
		// No token file: the card number comes next in the order, not the token placeholder.
		opt.HasToken = func(string, string) bool { return false }
	}
	return v, locked, nil
}

// postCardNumbers is withCardNumbers for a live post. Stop ends it here, before anything is sent,
// and a file held by another program stops the post: its booking could go without its card.
func postCardNumbers(ctx context.Context, opt *transform.ReservationOptions, files []string, s config.Settings, stderr io.Writer) (*oxi.CardVault, error) {
	ctrl := orchestrator.ControlFrom(ctx)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		t := time.NewTicker(200 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if ctrl.Stopped() {
					cancel()
					return
				}
			}
		}
	}()
	v, locked, err := withCardNumbers(ctx, opt, files, s, nil, stderr)
	switch {
	case errors.Is(err, context.Canceled):
		return nil, errors.New("stopped while the card numbers were read; nothing was sent")
	case err != nil:
		return nil, err
	case len(locked) > 0:
		return nil, fmt.Errorf("nothing was sent: %d of the files cannot be opened, so their cards would be missing (close the program that has them open, then post again), first: %s", len(locked), locked[0])
	}
	return v, nil
}

// liveCardNumbers fills the {{card:...}} placeholders of a live post: on a production host the
// export's number, on UAT always the industry test number of the card type, so no real guest
// card reaches a test system. A masked or partial value is no guest card: it goes as is on
// every host (decisions.md 2026-11-21). brands is the setting cardBrands (phase 39a): the
// brand of a hotel's own V5 type, used on UAT when the number has no known brand.
func liveCardNumbers(v *oxi.CardVault, uat bool, brands map[string]string) orchestrator.TokenFunc {
	if v == nil {
		return nil
	}
	return func(rid, last4 string) (string, bool) {
		number, cardType, asIs, ok := v.Number(rid, last4)
		if !ok {
			return "", false
		}
		if uat && !asIs {
			// The brand of the number first, as cardType (decisions.md 2026-11-25): a hotel's
			// own V5 type (VAW, MCW) has a test number too.
			brand := oxi.CardBrand(number)
			if brand == "" {
				brand = oxi.BrandOf(cardType, brands)
			}
			return testCardNumber(brand)
		}
		return number, true
	}
}

// testCardNumber is the industry test number of a card brand or V5 card type (Visa,
// Mastercard and Eurocard, Amex, JCB, UnionPay, Diners, Discover); false for any other type.
func testCardNumber(v5Type string) (string, bool) {
	n, ok := map[string]string{
		"VA": "4111111111111111",
		"MC": "5555555555554444",
		"EC": "5555555555554444",
		"AX": "378282246310005",
		"JC": "3530111333300000",
		"UP": "6200000000000005",
		"CU": "6200000000000005",
		"DC": "30569309025904",
		"DS": "6011111111111117",
	}[strings.ToUpper(strings.TrimSpace(v5Type))]
	return n, ok
}
