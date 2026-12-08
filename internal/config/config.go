package config

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// DefaultThresholdLevels is the default comma-separated percentages for 3-tier alerts (MySQL-style).
const DefaultThresholdLevels = "75,85,95"

// DatabaseTarget is one Postgres instance to monitor. Used when config has multiple databases.
type DatabaseTarget struct {
	URL                      string
	Client                   string // empty = derive from base client + "-" + db name from URL
	StaleAge                 int
	DefaultThresholdPercent  int
	ThresholdIdle            int
	ThresholdStale           int
	ThresholdLevels          string
	LongQueryMinSeconds      int
	LongQueryCooldownSeconds int
	LongQueryMinCount        int
}

// KubePasswordFromSecret loads the DB password or full DSN from a Kubernetes Secret (read-only API; no pods/exec).
type KubePasswordFromSecret struct {
	Namespace string
	Name      string
	Key       string // default "password"; use "url" for a full postgres:// DSN in the Secret
}

// Config holds all pgwd settings from CLI and env (PGWD_*).
type Config struct {
	// Database (single-DB mode; used when Databases is empty)
	DBURL string
	// Databases (multi-DB mode); when non-empty, DBURL is ignored. From file only.
	Databases []DatabaseTarget

	// Kubernetes: connect to Postgres via port-forward (client-go, optional)
	KubePostgres           string                 // e.g. "default/svc/postgres" or "default/pod/postgres-0"
	KubeContext            string                 // kubeconfig context to use (empty = current context)
	KubeLocalPort          int                    // local port for port-forward (default 5432)
	KubePasswordFromSecret KubePasswordFromSecret // optional: read password or full URL from Secret (no pods/exec)
	// Kubernetes: connect to Loki via port-forward when Loki is inside the cluster (optional)
	KubeLoki           string // e.g. "monitoring/svc/loki" — same format as kube-postgres
	KubeLokiLocalPort  int    // local port for Loki port-forward (default 3100)
	KubeLokiRemotePort int    // remote port on the Loki service (default 3100)

	// Optional context for notifications (Slack health-check style): client (custom name for this monitor).
	// Cluster is computed from kubeconfig when -kube-postgres is set; not configurable.
	Client string

	// Thresholds (0 = disabled)
	ThresholdIdle  int
	StaleAge       int // seconds; connections open longer than this are "stale"
	ThresholdStale int // alert when count of stale connections >= this
	// Long-running query alerts (state=active, query_start age). Requires a metrics store for cooldown timestamps.
	LongQueryMinSeconds      int // 0 = disabled; min query runtime in seconds to count as "long"
	LongQueryCooldownSeconds int // min time between long_query notifications per target (default when min set: 3600)
	LongQueryMinCount        int // alert when count of long-running queries >= this (default 1)

	// Notifications
	SlackWebhook    string
	LokiURL         string
	LokiLabels      string // comma-separated key=value
	LokiOrgID       string // X-Scope-OrgID header (Loki multi-tenancy); empty = not set
	LokiBearerToken string // Authorization: Bearer <token>; empty = not set

	PagerDutyEnabled    bool
	PagerDutyRoutingKey string
	PagerDutySeverity   string // default "warning"
	PagerDutySource     string // default "pgwd"

	TeamsEnabled bool
	TeamsWebhook string

	GenericEnabled         bool
	GenericWebhookURL      string
	GenericJSONKey         string // default "text"
	GenericHeaders         map[string]string
	GenericExtraFields     map[string]string
	GenericBodyTemplate    string
	GenericHMACSecret      string
	GenericHMACHeader      string // default "X-Pgwd-Signature"
	GenericHeadersJSON     string // CLI/env JSON; merged in FinalizeAfterFlags
	GenericExtraFieldsJSON string // CLI/env JSON; merged in FinalizeAfterFlags

	RetryMaxAttempts    int
	RetryInitialBackoff time.Duration
	RetryMaxBackoff     time.Duration

	// Behavior
	Interval                int    // seconds; 0 = run once
	LogLevel                string // "info" (default) or "debug"; debug = verbose dry-run stats
	DryRun                  bool
	Strict                  bool   // exit 4 when notifier delivery fails for a threshold event
	ForceNotification       bool   // send a test notification regardless of thresholds (to validate delivery/format)
	DefaultThresholdPercent int    // retained for config compatibility; no longer fills total/active thresholds
	ThresholdLevels         string // comma-separated percentages for 3-tier alerts, e.g. "75,85,95" (attention/alert/danger). Used when level mode is active.
	// TestMaxConnections: if > 0, use instead of server max_connections for defaults and display (for testing alerts).
	TestMaxConnections int
	// ValidateK8sAccess: if true, validate cluster connectivity and list pods, then exit. Uses KubeContext if set.
	ValidateK8sAccess bool

	// SQLite: persistent store for metrics (resolution notifications, /metrics). Optional.
	SqlitePath       string // e.g. /var/lib/pgwd/pgwd.db
	SqliteMaxMetrics int    // max rows; FIFO eviction when exceeded (default 10000)
	SqliteStaleAge   int    // seconds for stale count in store; 0 = use db.stale_age or 0 (independent of alert stale)
	// MetricsStoreDriver / MetricsStoreDSN: PostgreSQL or MySQL metrics backend (optional; see internal/store/sqlstore.go).
	// Empty driver + sqlite.path implies sqlite. FIFO cap uses sqlite.max_metrics for all backends.
	MetricsStoreDriver string
	MetricsStoreDSN    string
	// ExportMetricsFormat + ExportMetricsDestination: one-shot export via internal/metricsstore + internal/metricsexport.
	// Format "csv" writes destination as a file path.
	ExportMetricsFormat      string
	ExportMetricsDestination string

	// Hysteresis: require N consecutive checks before alert/resolution (avoids brief spikes/false recoveries).
	ConfirmAlert int // consecutive "bad" checks before sending alert (default 1)
	ConfirmOk    int // consecutive "ok" checks before resolution notification (default 1)

	// RepeatWhileFiring: when true, re-send connection-threshold alerts every interval while the bad
	// state persists (v1.0 behavior). Default false: notify on transition, escalation, and de-escalation only.
	RepeatWhileFiring bool

	LoadedFromFile           bool   // set when config was loaded from YAML file
	EnableCollector          bool   // opt-in anonymous daemon telemetry (default false)
	EnableUpdateCheck        bool   // opt-out GitHub release check (default true when unset)
	HTTPListen               string // e.g. ":8080"; empty = disabled
	HTTPBasePath             string // e.g. "/api/pgwd/v1"; paths relative to this
	HTTPHealthPath           string // e.g. "/healthz" → base_path + health_path
	HTTPMetricsPath          string // e.g. "/metrics" → base_path + metrics_path
	HTTPMetricsToken         string // optional; when set, /metrics requires Authorization Bearer token
	HTTPMetricsBasicUser     string // optional basic auth user for /metrics only
	HTTPMetricsBasicPassword string // optional basic auth password for /metrics only
}

// ConfigPath returns the config file path: -config / --config (including = form),
// then PGWD_CONFIG, then DefaultConfigPath. CLI wins over the environment.
func ConfigPath() string {
	if p, ok := cliConfigPath(os.Args); ok {
		return p
	}
	if v := os.Getenv("PGWD_CONFIG"); v != "" {
		return v
	}
	return DefaultConfigPath
}

// ConfigPathExplicit is true when the operator set -config or PGWD_CONFIG.
func ConfigPathExplicit() bool {
	if _, ok := cliConfigPath(os.Args); ok {
		return true
	}
	return os.Getenv("PGWD_CONFIG") != ""
}

func cliConfigPath(args []string) (string, bool) {
	for i := 1; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if strings.HasPrefix(a, "-config=") {
			p := strings.TrimPrefix(a, "-config=")
			if p != "" {
				return p, true
			}
		}
		if strings.HasPrefix(a, "--config=") {
			p := strings.TrimPrefix(a, "--config=")
			if p != "" {
				return p, true
			}
		}
		if (a == "-config" || a == "--config") && i+1 < len(args) && args[i+1] != "" && !strings.HasPrefix(args[i+1], "-") {
			return args[i+1], true
		}
	}
	return "", false
}

func env(key, def string) string {
	if v := os.Getenv("PGWD_" + key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	n, err := parseEnvInt(key, def)
	if err != nil {
		return def
	}
	return n
}

func parseEnvInt(key string, def int) (int, error) {
	v := os.Getenv("PGWD_" + key)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def, fmt.Errorf("PGWD_%s=%q is not a valid integer", key, v)
	}
	return n, nil
}

func envBool(key string, def bool) bool {
	b, err := parseEnvBool(key, def)
	if err != nil {
		return def
	}
	return b
}

func parseEnvBool(key string, def bool) (bool, error) {
	raw := strings.TrimSpace(os.Getenv("PGWD_" + key))
	if raw == "" {
		return def, nil
	}
	switch strings.ToLower(raw) {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	default:
		return def, fmt.Errorf("PGWD_%s=%q is not a valid boolean (use true/false/1/0/yes/no/on/off)", key, raw)
	}
}

func envDuration(key string, def time.Duration) time.Duration {
	d, err := parseEnvDuration(key, def)
	if err != nil {
		return def
	}
	return d
}

func parseEnvDuration(key string, def time.Duration) (time.Duration, error) {
	v := os.Getenv("PGWD_" + key)
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return def, fmt.Errorf("PGWD_%s=%q is not a valid duration", key, v)
	}
	return d, nil
}

func envJSONMap(key string) map[string]string {
	m, err := parseEnvJSONMap(key)
	if err != nil {
		return nil
	}
	return m
}

func parseEnvJSONMap(key string) (map[string]string, error) {
	v := os.Getenv("PGWD_" + key)
	if v == "" {
		return nil, nil
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(v), &m); err != nil {
		return nil, fmt.Errorf("PGWD_%s is not valid JSON object: %w", key, err)
	}
	return m, nil
}

// ApplyEnv overrides cfg with environment variables (PGWD_*) when set.
// Call after loading from file; CLI flags override env.
// Returns an error when a set PGWD_* int/bool/duration/JSON value cannot be parsed.
func ApplyEnv(cfg *Config) error {
	if err := applyEnvDBAndContext(cfg); err != nil {
		return err
	}
	if err := applyEnvKube(cfg); err != nil {
		return err
	}
	if err := applyEnvThresholds(cfg); err != nil {
		return err
	}
	if err := applyEnvNotifiers(cfg); err != nil {
		return err
	}
	if err := applyEnvSqliteAndHTTP(cfg); err != nil {
		return err
	}
	if err := applyEnvMetricsStoreAndExport(cfg); err != nil {
		return err
	}
	return applyEnvBehaviour(cfg)
}

func applyEnvSqliteAndHTTP(cfg *Config) error {
	if v := env("SQLITE_PATH", ""); v != "" {
		cfg.SqlitePath = v
	}
	if err := assignEnvIntIfSet(&cfg.SqliteMaxMetrics, "SQLITE_MAX_METRICS"); err != nil {
		return err
	}
	if err := assignEnvIntIfSet(&cfg.SqliteStaleAge, "SQLITE_STALE_AGE"); err != nil {
		return err
	}
	if err := assignEnvIntIfSet(&cfg.ConfirmAlert, "CONFIRM_ALERT"); err != nil {
		return err
	}
	if err := assignEnvIntIfSet(&cfg.ConfirmOk, "CONFIRM_OK"); err != nil {
		return err
	}
	applyEnvHTTP(cfg)
	return nil
}

func applyEnvHTTP(cfg *Config) {
	if v := env("HTTP_LISTEN", ""); v != "" {
		cfg.HTTPListen = v
		// Apply defaults for paths when only HTTP_LISTEN is set
		if cfg.HTTPBasePath == "" {
			cfg.HTTPBasePath = "/api/pgwd/v1"
		}
		if cfg.HTTPHealthPath == "" {
			cfg.HTTPHealthPath = "/healthz"
		}
		if cfg.HTTPMetricsPath == "" {
			cfg.HTTPMetricsPath = "/metrics"
		}
	}
	if v := env("HTTP_BASE_PATH", ""); v != "" {
		cfg.HTTPBasePath = v
	}
	if v := env("HTTP_HEALTHZ_PATH", ""); v != "" {
		cfg.HTTPHealthPath = v
	}
	if v := env("HTTP_METRICS_PATH", ""); v != "" {
		cfg.HTTPMetricsPath = v
	}
	if v := env("HTTP_METRICS_TOKEN", ""); v != "" {
		cfg.HTTPMetricsToken = v
	}
	if v := env("HTTP_METRICS_BASIC_USER", ""); v != "" {
		cfg.HTTPMetricsBasicUser = v
	}
	if v := env("HTTP_METRICS_BASIC_PASSWORD", ""); v != "" {
		cfg.HTTPMetricsBasicPassword = v
	}
}

func applyEnvMetricsStoreAndExport(cfg *Config) error {
	if v := env("METRICS_STORE_DRIVER", ""); v != "" {
		cfg.MetricsStoreDriver = v
	}
	if v := env("METRICS_STORE_DSN", ""); v != "" {
		cfg.MetricsStoreDSN = v
	}
	if v := env("EXPORT_METRICS_FORMAT", ""); v != "" {
		cfg.ExportMetricsFormat = v
	}
	if v := env("EXPORT_METRICS_DESTINATION", ""); v != "" {
		cfg.ExportMetricsDestination = v
	}
	return nil
}

func applyEnvDBAndContext(cfg *Config) error {
	if v := env("DB_URL", ""); v != "" {
		cfg.DBURL = v
	}
	if v := env("CLIENT", ""); v != "" {
		cfg.Client = v
	}
	return nil
}

func applyEnvKube(cfg *Config) error {
	if v := env("KUBE_POSTGRES", ""); v != "" {
		cfg.KubePostgres = v
	}
	if v := env("KUBE_CONTEXT", ""); v != "" {
		cfg.KubeContext = v
	}
	if err := assignEnvIntIfSet(&cfg.KubeLocalPort, "KUBE_LOCAL_PORT"); err != nil {
		return err
	}
	if v := env("KUBE_LOKI", ""); v != "" {
		cfg.KubeLoki = v
	}
	if err := assignEnvIntIfSet(&cfg.KubeLokiLocalPort, "KUBE_LOKI_LOCAL_PORT"); err != nil {
		return err
	}
	return assignEnvIntIfSet(&cfg.KubeLokiRemotePort, "KUBE_LOKI_REMOTE_PORT")
}

func applyEnvThresholds(cfg *Config) error {
	if err := assignEnvIntIfSet(&cfg.ThresholdIdle, "DB_THRESHOLD_IDLE"); err != nil {
		return err
	}
	if err := assignEnvIntIfSet(&cfg.StaleAge, "DB_STALE_AGE"); err != nil {
		return err
	}
	if err := assignEnvIntIfSet(&cfg.ThresholdStale, "DB_THRESHOLD_STALE"); err != nil {
		return err
	}
	if v := env("DB_THRESHOLD_LEVELS", ""); v != "" {
		cfg.ThresholdLevels = v
	}
	if err := assignEnvIntIfSet(&cfg.DefaultThresholdPercent, "DB_DEFAULT_THRESHOLD_PERCENT"); err != nil {
		return err
	}
	if err := assignEnvIntIfSet(&cfg.LongQueryMinSeconds, "DB_LONG_QUERY_MIN_SECONDS"); err != nil {
		return err
	}
	if err := assignEnvIntIfSet(&cfg.LongQueryCooldownSeconds, "DB_LONG_QUERY_COOLDOWN_SECONDS"); err != nil {
		return err
	}
	return assignEnvIntIfSet(&cfg.LongQueryMinCount, "DB_LONG_QUERY_MIN_COUNT")
}

// assignEnvIntIfSet updates dst when PGWD_<key> is set to a non-negative integer.
func assignEnvIntIfSet(dst *int, key string) error {
	v, err := parseEnvInt(key, -1)
	if err != nil {
		return err
	}
	if v >= 0 {
		*dst = v
	}
	return nil
}

func applyEnvNotifiers(cfg *Config) error {
	applyEnvSlackLoki(cfg)
	if err := applyEnvPagerDuty(cfg); err != nil {
		return err
	}
	if err := applyEnvTeams(cfg); err != nil {
		return err
	}
	if err := applyEnvGenericWebhook(cfg); err != nil {
		return err
	}
	if err := applyEnvNotifyRetry(cfg); err != nil {
		return err
	}
	if _, ok := os.LookupEnv("PGWD_NOTIFICATIONS_REPEAT_WHILE_FIRING"); ok {
		b, err := parseEnvBool("NOTIFICATIONS_REPEAT_WHILE_FIRING", false)
		if err != nil {
			return err
		}
		cfg.RepeatWhileFiring = b
	}
	return nil
}

func applyEnvBehaviour(cfg *Config) error {
	if err := assignEnvIntWhenPresent(&cfg.Interval, "INTERVAL", 0); err != nil {
		return err
	}
	if err := assignEnvBoolWhenPresent(&cfg.DryRun, "DRY_RUN", false); err != nil {
		return err
	}
	if err := assignEnvBoolWhenPresent(&cfg.Strict, "STRICT", false); err != nil {
		return err
	}
	if err := assignEnvBoolWhenPresent(&cfg.ForceNotification, "FORCE_NOTIFICATION", false); err != nil {
		return err
	}
	if err := assignEnvIntIfSet(&cfg.TestMaxConnections, "TEST_MAX_CONNECTIONS"); err != nil {
		return err
	}
	if err := assignEnvBoolWhenPresent(&cfg.ValidateK8sAccess, "VALIDATE_K8S_ACCESS", false); err != nil {
		return err
	}
	if err := assignEnvBoolWhenPresent(&cfg.EnableCollector, "ENABLE_COLLECTOR", false); err != nil {
		return err
	}
	if err := assignEnvBoolWhenPresent(&cfg.EnableUpdateCheck, "ENABLE_UPDATE_CHECK", true); err != nil {
		return err
	}
	if v := env("LOG_LEVEL", ""); v != "" {
		cfg.LogLevel = v
		if cfg.LogLevel != "debug" && cfg.LogLevel != "info" {
			cfg.LogLevel = "info"
		}
	}
	return nil
}

func assignEnvIntWhenPresent(dst *int, key string, def int) error {
	if _, ok := os.LookupEnv("PGWD_" + key); !ok {
		return nil
	}
	n, err := parseEnvInt(key, def)
	if err != nil {
		return err
	}
	*dst = n
	return nil
}

func assignEnvBoolWhenPresent(dst *bool, key string, def bool) error {
	if _, ok := os.LookupEnv("PGWD_" + key); !ok {
		return nil
	}
	b, err := parseEnvBool(key, def)
	if err != nil {
		return err
	}
	*dst = b
	return nil
}

// FromEnv builds config from environment variables (PGWD_*).
func FromEnv() Config {
	return Config{
		DBURL:                    env("DB_URL", ""),
		KubePostgres:             env("KUBE_POSTGRES", ""),
		KubeContext:              env("KUBE_CONTEXT", ""),
		KubeLocalPort:            envInt("KUBE_LOCAL_PORT", 5432),
		KubeLoki:                 env("KUBE_LOKI", ""),
		KubeLokiLocalPort:        envInt("KUBE_LOKI_LOCAL_PORT", 3100),
		KubeLokiRemotePort:       envInt("KUBE_LOKI_REMOTE_PORT", 3100),
		Client:                   env("CLIENT", ""),
		ThresholdIdle:            envInt("DB_THRESHOLD_IDLE", 0),
		StaleAge:                 envInt("DB_STALE_AGE", 0),
		ThresholdStale:           envInt("DB_THRESHOLD_STALE", 0),
		SlackWebhook:             env("NOTIFICATIONS_SLACK_WEBHOOK", ""),
		LokiURL:                  env("NOTIFICATIONS_LOKI_URL", ""),
		LokiLabels:               env("NOTIFICATIONS_LOKI_LABELS", ""),
		LokiOrgID:                env("NOTIFICATIONS_LOKI_ORG_ID", ""),
		LokiBearerToken:          env("NOTIFICATIONS_LOKI_BEARER_TOKEN", ""),
		Interval:                 envInt("INTERVAL", 0),
		LogLevel:                 env("LOG_LEVEL", "info"),
		DryRun:                   envBool("DRY_RUN", false),
		ForceNotification:        envBool("FORCE_NOTIFICATION", false),
		DefaultThresholdPercent:  envInt("DB_DEFAULT_THRESHOLD_PERCENT", 80),
		ThresholdLevels:          env("DB_THRESHOLD_LEVELS", DefaultThresholdLevels),
		TestMaxConnections:       envInt("TEST_MAX_CONNECTIONS", 0),
		ValidateK8sAccess:        envBool("VALIDATE_K8S_ACCESS", false),
		SqlitePath:               env("SQLITE_PATH", ""),
		SqliteMaxMetrics:         envInt("SQLITE_MAX_METRICS", 0),
		SqliteStaleAge:           envInt("SQLITE_STALE_AGE", 0),
		ConfirmAlert:             envInt("CONFIRM_ALERT", 1),
		ConfirmOk:                envInt("CONFIRM_OK", 1),
		RepeatWhileFiring:        envBool("NOTIFICATIONS_REPEAT_WHILE_FIRING", false),
		HTTPListen:               env("HTTP_LISTEN", ""),
		HTTPBasePath:             env("HTTP_BASE_PATH", ""),
		HTTPHealthPath:           env("HTTP_HEALTHZ_PATH", ""),
		HTTPMetricsPath:          env("HTTP_METRICS_PATH", ""),
		MetricsStoreDriver:       env("METRICS_STORE_DRIVER", ""),
		MetricsStoreDSN:          env("METRICS_STORE_DSN", ""),
		ExportMetricsFormat:      env("EXPORT_METRICS_FORMAT", ""),
		ExportMetricsDestination: env("EXPORT_METRICS_DESTINATION", ""),
	}
}

// OverrideWith sets fields from a set of optional CLI overrides (pointers).
// Non-nil values override the config.
func (c *Config) OverrideWith(overrides struct {
	DBURL                   *string
	ThresholdIdle           *int
	StaleAge                *int
	ThresholdStale          *int
	SlackWebhook            *string
	LokiURL                 *string
	LokiLabels              *string
	Interval                *int
	DryRun                  *bool
	ForceNotification       *bool
	DefaultThresholdPercent *int
	ThresholdLevels         *string
}) {
	c.applyOverridesThresholds(overrides.DBURL, overrides.ThresholdIdle, overrides.StaleAge, overrides.ThresholdStale)
	c.applyOverridesNotifiers(overrides.SlackWebhook, overrides.LokiURL, overrides.LokiLabels)
	c.applyOverridesBehaviour(overrides.Interval, overrides.DryRun, overrides.ForceNotification, overrides.DefaultThresholdPercent, overrides.ThresholdLevels)
}

func (c *Config) applyOverridesThresholds(dbURL *string, idle, staleAge, stale *int) {
	if dbURL != nil {
		c.DBURL = *dbURL
	}
	if idle != nil {
		c.ThresholdIdle = *idle
	}
	if staleAge != nil {
		c.StaleAge = *staleAge
	}
	if stale != nil {
		c.ThresholdStale = *stale
	}
}

func (c *Config) applyOverridesNotifiers(slack, lokiURL, lokiLabels *string) {
	if slack != nil {
		c.SlackWebhook = *slack
	}
	if lokiURL != nil {
		c.LokiURL = *lokiURL
	}
	if lokiLabels != nil {
		c.LokiLabels = *lokiLabels
	}
}

func (c *Config) applyOverridesBehaviour(interval *int, dryRun, force *bool, percent *int, levels *string) {
	if interval != nil {
		c.Interval = *interval
	}
	if dryRun != nil {
		c.DryRun = *dryRun
	}
	if force != nil {
		c.ForceNotification = *force
	}
	if percent != nil {
		c.DefaultThresholdPercent = *percent
	}
	if levels != nil {
		c.ThresholdLevels = *levels
	}
}

// ParseThresholdLevels parses "75,85,95" into [75, 85, 95]. Returns nil if empty or invalid.
// Each value must be 1-100 and in ascending order.
func ParseThresholdLevels(s string) []int {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	var out []int
	for _, part := range strings.Split(s, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || n < 1 || n > 100 {
			return nil
		}
		if len(out) > 0 && n <= out[len(out)-1] {
			return nil
		}
		out = append(out, n)
	}
	if len(out) < 3 {
		return nil
	}
	return out
}

// ThresholdLevelsSetButInvalid reports whether s is non-empty but not a valid levels list.
func ThresholdLevelsSetButInvalid(s string) bool {
	s = strings.TrimSpace(s)
	return s != "" && ParseThresholdLevels(s) == nil
}

// UsesLevelMode returns true when ThresholdLevels is valid (3+ percentages).
func (c *Config) UsesLevelMode() bool {
	return len(ParseThresholdLevels(c.ThresholdLevels)) >= 3
}

// HasAnyThreshold returns true if at least one threshold is set or level mode is active.
func (c *Config) HasAnyThreshold() bool {
	return c.ThresholdIdle > 0 || c.ThresholdStale > 0 || c.UsesLevelMode() || c.LongQueryMinSeconds > 0
}

// HasAnyNotifier returns true if at least one notification channel is configured.
func (c *Config) HasAnyNotifier() bool {
	return c.SlackWebhook != "" || c.LokiURL != "" || c.KubeLoki != "" ||
		c.PagerDutyActive() || c.TeamsActive() || c.GenericActive()
}

// PagerDutyActive reports whether PagerDuty notifications are enabled.
func (c *Config) PagerDutyActive() bool {
	return c.PagerDutyEnabled || c.PagerDutyRoutingKey != ""
}

// TeamsActive reports whether Microsoft Teams notifications are enabled.
func (c *Config) TeamsActive() bool {
	return c.TeamsEnabled || c.TeamsWebhook != ""
}

// GenericActive reports whether generic webhook notifications are enabled.
func (c *Config) GenericActive() bool {
	return c.GenericEnabled || c.GenericWebhookURL != ""
}

// Targets returns the database targets to monitor. When Databases is non-empty, returns those.
// Otherwise returns a single target built from DBURL and base config (single-DB mode).
func (c *Config) Targets() []DatabaseTarget {
	if len(c.Databases) > 0 {
		return c.Databases
	}
	return []DatabaseTarget{{
		URL:                      c.DBURL,
		Client:                   c.Client,
		StaleAge:                 c.StaleAge,
		DefaultThresholdPercent:  c.DefaultThresholdPercent,
		ThresholdIdle:            c.ThresholdIdle,
		ThresholdStale:           c.ThresholdStale,
		ThresholdLevels:          c.ThresholdLevels,
		LongQueryMinSeconds:      c.LongQueryMinSeconds,
		LongQueryCooldownSeconds: c.LongQueryCooldownSeconds,
		LongQueryMinCount:        c.LongQueryMinCount,
	}}
}

// UsesDatabases returns true when config has database targets from databases: in YAML.
func (c *Config) UsesDatabases() bool {
	return len(c.Databases) > 0
}

// PromoteSingleDatabaseForKube flattens a one-entry databases: list into single-DB
// fields so kube.postgres / password_from_secret can rewrite DBURL and port-forward.
// No-op when kube is unset or databases: has zero or multiple entries.
func (c *Config) PromoteSingleDatabaseForKube() {
	if c.KubePostgres == "" || len(c.Databases) != 1 {
		return
	}
	t := c.Databases[0]
	c.DBURL = t.URL
	if t.Client != "" {
		c.Client = t.Client
	}
	c.StaleAge = t.StaleAge
	c.DefaultThresholdPercent = t.DefaultThresholdPercent
	c.ThresholdIdle = t.ThresholdIdle
	c.ThresholdStale = t.ThresholdStale
	c.ThresholdLevels = t.ThresholdLevels
	c.LongQueryMinSeconds = t.LongQueryMinSeconds
	c.LongQueryCooldownSeconds = t.LongQueryCooldownSeconds
	c.LongQueryMinCount = t.LongQueryMinCount
	c.Databases = nil
}

// ConfigForTarget returns a Config with base values and target-specific overrides for one check.
// Callers must not modify the returned config's non-target fields (notifications, etc.).
func (c *Config) ConfigForTarget(t DatabaseTarget) *Config {
	out := *c
	out.DBURL = t.URL
	out.Client = t.Client
	out.StaleAge = t.StaleAge
	out.DefaultThresholdPercent = t.DefaultThresholdPercent
	out.ThresholdIdle = t.ThresholdIdle
	out.ThresholdStale = t.ThresholdStale
	out.ThresholdLevels = t.ThresholdLevels
	out.LongQueryMinSeconds = t.LongQueryMinSeconds
	out.LongQueryCooldownSeconds = t.LongQueryCooldownSeconds
	out.LongQueryMinCount = t.LongQueryMinCount
	return &out
}

// thresholdFlagVisits records which threshold-related CLI flags were visited.
type thresholdFlagVisits struct {
	idle, staleAge, stale, levels, percent bool
}

func parseThresholdFlagVisits(visited map[string]struct{}) thresholdFlagVisits {
	_, idle := visited["db-threshold-idle"]
	_, staleAge := visited["db-stale-age"]
	_, stale := visited["db-threshold-stale"]
	_, levels := visited["db-threshold-levels"]
	_, percent := visited["db-default-threshold-percent"]
	return thresholdFlagVisits{idle, staleAge, stale, levels, percent}
}

func (v thresholdFlagVisits) any() bool {
	return v.idle || v.staleAge || v.stale || v.levels || v.percent
}

func (c *Config) applyThresholdVisitsToTarget(t *DatabaseTarget, v thresholdFlagVisits) {
	if v.idle {
		t.ThresholdIdle = c.ThresholdIdle
	}
	if v.staleAge {
		t.StaleAge = c.StaleAge
	}
	if v.stale {
		t.ThresholdStale = c.ThresholdStale
	}
	if v.levels {
		t.ThresholdLevels = c.ThresholdLevels
	}
	if v.percent {
		t.DefaultThresholdPercent = c.DefaultThresholdPercent
	}
}

// ApplyVisitedThresholdFlags copies top-level threshold fields that were set on the
// CLI into every databases: entry so ConfigForTarget and PromoteSingleDatabaseForKube
// honor the flag over per-database YAML (#87). No-op when Databases is empty.
// visited keys are flag.Flag.Name values (e.g. "db-threshold-levels").
func (c *Config) ApplyVisitedThresholdFlags(visited map[string]struct{}) {
	if c == nil || len(c.Databases) == 0 || len(visited) == 0 {
		return
	}
	v := parseThresholdFlagVisits(visited)
	if !v.any() {
		return
	}
	for i := range c.Databases {
		c.applyThresholdVisitsToTarget(&c.Databases[i], v)
	}
}
