package cli

import (
	"testing"
	"time"

	"github.com/AxeForging/loadout/internal/source"
)

func TestNewsLine(t *testing.T) {
	now := time.Now()
	for want, n := range map[string]source.News{
		"": {Updates: 3}, // never checked
		"2 updates from your sources (checked 3 h ago): loadout update":                {Updates: 2, CheckedAt: now.Add(-3 * time.Hour)},
		"1 update and 1 new item from your sources (checked just now): loadout update": {Updates: 1, New: 1, CheckedAt: now},
		"2 new items from your sources (checked 5 min ago): loadout check":             {New: 2, CheckedAt: now.Add(-5 * time.Minute)},
		"1 update from your sources (checked 6 days ago): loadout update":              {Updates: 1, CheckedAt: now.Add(-newsAge + time.Hour)},
		"Your sources were last checked 9 days ago: loadout check":                     {Updates: 4, CheckedAt: now.Add(-9*24*time.Hour - time.Hour)},
	} {
		if got := newsLine(n, now); got != want {
			t.Errorf("got  %q\nwant %q", got, want)
		}
	}
	if got := newsLine(source.News{CheckedAt: now}, now); got != "" {
		t.Errorf("nothing new, but %q", got)
	}
}
