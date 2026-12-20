package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hrodrig/pgwd/internal/config"
)

func TestLoadAndParseConfig_invalidEnvFatals(t *testing.T) {
	if _, err := os.Stat(config.DefaultConfigPath); err == nil {
		t.Skipf("default config %s exists; ApplyEnv path is skipped when a file loads", config.DefaultConfigPath)
	}

	oldFatal := fatalf
	defer func() { fatalf = oldFatal }()

	var got string
	fatalf = func(format string, v ...any) {
		got = fmt.Sprintf(format, v...)
		panic("fatalf")
	}

	oldArgs := os.Args
	os.Args = []string{"pgwd"}
	defer func() { os.Args = oldArgs }()
	t.Setenv("PGWD_CONFIG", "")
	_ = os.Unsetenv("PGWD_CONFIG")
	t.Setenv("PGWD_INTERVAL", "abc")

	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("expected fatalf panic")
		}
		if got == "" || !strings.Contains(got, "PGWD_INTERVAL") {
			t.Fatalf("fatal message = %q, want PGWD_INTERVAL", got)
		}
	}()
	loadAndParseConfig()
}

func TestApplyEnvFailureFatals(t *testing.T) {
	// Covers the fatalf path used when ApplyEnv fails during load (independent of config file).
	oldFatal := fatalf
	defer func() { fatalf = oldFatal }()

	var got string
	fatalf = func(format string, v ...any) {
		got = fmt.Sprintf(format, v...)
		panic("fatalf")
	}

	t.Setenv("PGWD_INTERVAL", "abc")
	var cfg config.Config
	config.ApplyDefaults(&cfg)
	err := config.ApplyEnv(&cfg)
	if err == nil {
		t.Fatal("ApplyEnv: want error")
	}
	defer func() {
		if recover() == nil {
			t.Fatal("expected fatalf panic")
		}
		if !strings.Contains(got, "PGWD_INTERVAL") {
			t.Fatalf("fatal message = %q", got)
		}
	}()
	fatalf("pgwd: %v", err)
}

func TestLoadAndParseConfig_missingExplicitConfigFatals(t *testing.T) {
	// Covers: fatalf("pgwd: config file %s: not found", path) when PGWD_CONFIG is set
	// but the file does not exist (Codecov patch gap from #104).
	oldFatal := fatalf
	defer func() { fatalf = oldFatal }()

	missing := filepath.Join(t.TempDir(), "does-not-exist.conf")
	var got string
	fatalf = func(format string, v ...any) {
		got = fmt.Sprintf(format, v...)
		panic("fatalf")
	}

	oldArgs := os.Args
	os.Args = []string{"pgwd"}
	defer func() { os.Args = oldArgs }()
	t.Setenv("PGWD_CONFIG", missing)

	defer func() {
		if recover() == nil {
			t.Fatal("expected fatalf panic")
		}
		if !strings.Contains(got, "not found") || !strings.Contains(got, missing) {
			t.Fatalf("fatal message = %q, want not found + %q", got, missing)
		}
	}()
	loadAndParseConfig()
}

func TestNotifyPersistContext_ignoresCanceledParentDeadline(t *testing.T) {
	parent, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	time.Sleep(2 * time.Millisecond)
	if parent.Err() == nil {
		t.Fatal("parent should be expired")
	}
	ctx, stop := notifyPersistContext(parent)
	defer stop()
	if ctx.Err() != nil {
		t.Fatalf("notify ctx should still be usable, got %v", ctx.Err())
	}
}

func TestCheckTimeout(t *testing.T) {
	tests := []struct {
		name string
		cfg  *config.Config
		want time.Duration
	}{
		{"nil", nil, MaxCheckTimeout},
		{"one-shot", &config.Config{Interval: 0}, MaxCheckTimeout},
		{"short interval", &config.Config{Interval: 10}, 10 * time.Second},
		{"one second", &config.Config{Interval: 1}, time.Second},
		{"caps at max", &config.Config{Interval: 120}, MaxCheckTimeout},
		{"negative interval like one-shot", &config.Config{Interval: -5}, MaxCheckTimeout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := CheckTimeout(tt.cfg)
			if got != tt.want {
				t.Fatalf("CheckTimeout() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestApplyDBURLOverride_clearsDatabases(t *testing.T) {
	cfg := &config.Config{
		DBURL:    "postgres://localhost/db",
		Interval: 0,
		Databases: []config.DatabaseTarget{
			{Client: "a", URL: "postgres://localhost/a"},
		},
	}
	ApplyDBURLOverride(cfg)
	if cfg.UsesDatabases() {
		t.Fatal("expected databases cleared")
	}
}

func TestApplyDBURLOverride_keepsDatabasesWhenInterval(t *testing.T) {
	cfg := &config.Config{
		DBURL:    "postgres://localhost/db",
		Interval: 60,
		Databases: []config.DatabaseTarget{
			{Client: "a", URL: "postgres://localhost/a"},
		},
	}
	ApplyDBURLOverride(cfg)
	if !cfg.UsesDatabases() {
		t.Fatal("expected databases kept")
	}
}

func TestLogConfigTrace_unit(t *testing.T) {
	LogConfigTrace("/etc/pgwd/pgwd.conf", true, true)
	LogConfigTrace("", false, false)
}

func TestMaybeLogConfigTrace_debug(t *testing.T) {
	MaybeLogConfigTrace(&config.Config{LogLevel: "debug"}, "/tmp/x.conf", false, true)
}

func TestLogStartupBanner_unit(t *testing.T) {
	SetBuildInfo("0.7.0", "abc", "2026-07-03", "develop")
	LogStartupBanner(&config.Config{LogLevel: "info"})
}

func TestOpenStoreIfConfigured_sqlite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.db")
	cfg := &config.Config{SqlitePath: path, SqliteMaxMetrics: 10}
	st := openStoreIfConfigured(cfg)
	if st == nil {
		t.Fatal("want store")
	}
	st.Close()
}

func TestSetupHTTPIfConfigured_disabled(t *testing.T) {
	cleanup := setupHTTPIfConfigured(&config.Config{}, nil)
	cleanup()
}

func TestMaybeApplyPledge(t *testing.T) {
	maybeApplyPledge(nil)
	maybeApplyPledge(&config.Config{})
	maybeApplyPledge(&config.Config{KubePostgres: "default/svc/postgres"})
	maybeApplyPledge(&config.Config{KubeLoki: "observability/svc/loki"})
	maybeApplyPledge(&config.Config{
		KubePostgres: "default/svc/postgres",
		KubeLoki:     "observability/svc/loki",
	})
}

func TestVisitedFlags(t *testing.T) {
	got := visitedFlags()
	if got == nil {
		t.Fatal("want non-nil map")
	}
}

func TestPrintVersion_smoke(t *testing.T) {
	SetBuildInfo("0.7.0-test", "abc", "2026-07-03", "develop")
	printVersion()
}
