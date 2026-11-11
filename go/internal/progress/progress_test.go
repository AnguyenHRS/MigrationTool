package progress

import (
	"context"
	"testing"
)

func TestReport(t *testing.T) {
	Report(context.Background(), Files, 1, 2) // no hook: nothing happens
	var got []int
	ctx := With(context.Background(), func(part string, done, total int) {
		if part != Files || total != 2 {
			t.Errorf("part %s, total %d", part, total)
		}
		got = append(got, done)
	})
	Report(ctx, Files, 1, 2)
	Report(ctx, Files, 2, 2)
	if len(got) != 2 || got[1] != 2 {
		t.Errorf("got %v", got)
	}
}
