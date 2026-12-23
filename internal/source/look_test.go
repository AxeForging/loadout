package source

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/AxeForging/loadout/internal/domain"
)

// A server that takes the connection and never answers must not hold check up.
func TestCheckItems_SilentServerEndsAfterTheTimeLimit(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	old := checkTimeout
	checkTimeout = 300 * time.Millisecond
	t.Cleanup(func() { checkTimeout = old })

	m := newManager(t)
	ref := domain.SourceRef{Name: "slow", URL: "http://" + l.Addr().String() + "/x.git", Commit: strings.Repeat("a", 40)}
	if err := m.saveLock([]domain.SourceRef{ref}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	results, err := m.CheckItems(context.Background())
	if err != nil || len(results) != 1 {
		t.Fatalf("results = %v, %v", results, err)
	}
	if results[0].Err == nil || !strings.Contains(results[0].Err.Error(), "took too long to answer") {
		t.Errorf("error = %v", results[0].Err)
	}
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("it took %s", took)
	}
}
