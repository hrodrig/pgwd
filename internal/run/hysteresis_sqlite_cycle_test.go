package run

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/hrodrig/pgwd/internal/config"
	"github.com/hrodrig/pgwd/internal/notify"
	"github.com/hrodrig/pgwd/internal/store"
)

func TestMakeRunFunc_confirmAlertSqliteCycle(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "pgwd.db")
	st, err := store.Open(path, 100)
	if err != nil {
		t.Fatalf("Open sqlite: %v", err)
	}
	defer st.Close()

	q := statsQuerierMock(100, 80, 10, 90, 0, 0)
	cfg := &config.Config{ThresholdLevels: "75,85,95", ConfirmAlert: 2}
	s := &fakeSender{}
	fn := MakeRunFunc(ctx, q, cfg, []notify.Sender{s}, st, "cl", "c", "ns", "db", nil)

	if out := fn(); out.QueryFailed {
		t.Fatalf("tick1: %+v", out)
	}
	if s.n != 0 {
		t.Fatalf("tick1 should suppress until confirmed, Send n=%d", s.n)
	}
	states, err := st.LastStates(ctx, "c", "cl", "db", 1)
	if err != nil {
		t.Fatalf("LastStates after tick1: %v", err)
	}
	if len(states) != 1 || states[0] == "ok" || states[0] == "" {
		t.Fatalf("tick1 sqlite row must keep the observed severity, got %v", states)
	}

	time.Sleep(2 * time.Millisecond)

	if out := fn(); out.QueryFailed {
		t.Fatalf("tick2: %+v", out)
	}
	if s.n != 1 {
		t.Fatalf("tick2 after confirm: Send n=%d, want 1", s.n)
	}
	states, err = st.LastStates(ctx, "c", "cl", "db", 2)
	if err != nil {
		t.Fatalf("LastStates after tick2: %v", err)
	}
	if len(states) != 2 || states[0] == "ok" || states[1] == "ok" {
		t.Fatalf("sqlite history must keep observed severity on both ticks, got %v", states)
	}
}
