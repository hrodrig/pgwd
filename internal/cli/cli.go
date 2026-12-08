// Package cli implements the pgwd command-line entry flow (config, kube, monitor loop).
package cli

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/hrodrig/pgwd/contrib"
	"github.com/hrodrig/pgwd/internal/config"
	"github.com/hrodrig/pgwd/internal/httpsrv"
	"github.com/hrodrig/pgwd/internal/kube"
	"github.com/hrodrig/pgwd/internal/metricsexport"
	"github.com/hrodrig/pgwd/internal/metricsstore"
	"github.com/hrodrig/pgwd/internal/notify"
	"github.com/hrodrig/pgwd/internal/openbsd"
	"github.com/hrodrig/pgwd/internal/postgres"
	"github.com/hrodrig/pgwd/internal/run"
	"github.com/hrodrig/pgwd/internal/store"
	"github.com/hrodrig/pgwd/internal/validator"
)

// Process exit codes (see SPECIFICATIONS.md § Exit codes).
const (
	ExitConnectFailure = 2 // Postgres connection failure (or too many clients)
	ExitQueryError     = 3 // Postgres query error during stats collection
	ExitStrictNotify   = 4 // -strict and notifier delivery failed
)

// fatalf is log.Fatalf; tests may override it to avoid exiting the process.
var fatalf = log.Fatalf

// MaxCheckTimeout caps each target check (connect + queries) so a hung peer cannot stall the daemon.
const MaxCheckTimeout = 30 * time.Second

// CheckTimeout returns the per-check context deadline: min(interval, MaxCheckTimeout).
// One-shot (interval ≤ 0) uses MaxCheckTimeout.
func CheckTimeout(cfg *config.Config) time.Duration {
	if cfg == nil || cfg.Interval <= 0 {
		return MaxCheckTimeout
	}
	d := time.Duration(cfg.Interval) * time.Second
	if d > MaxCheckTimeout {
		return MaxCheckTimeout
	}
	if d < time.Second {
		return time.Second
	}
	return d
}

// exitFunc is os.Exit; tests may replace it to avoid killing the test process.
var exitFunc = os.Exit

func init() {
	run.SetKubeHelpers(kube.ClusterName, kube.ParseKubePostgres)
}

// Build metadata injected at link time from cmd/pgwd via SetBuildInfo.
var (
	version   = "dev"
	commit    = ""
	buildDate = ""
	branch    = ""
)

// SetBuildInfo sets release identity strings (called from cmd/pgwd before Run).
func SetBuildInfo(v, c, built, b string) {
	version, commit, buildDate, branch = v, c, built, b
}

// printVersion writes the release identity line to stdout.
func printVersion() {
	c := commit
	if c == "" {
		c = "unknown"
	}
	built := buildDate
	if built == "" {
		built = "unknown"
	}
	br := branch
	if br == "" {
		br = "unknown"
	}
	fmt.Printf("pgwd %s (branch %s, commit %s, built %s)\n", version, br, c, built)
}

// handleVersion checks os.Args for "version"/"-version"/"--version"; prints version and exits if matched.
func handleVersion() {
	if len(os.Args) >= 2 && (os.Args[1] == "version" || os.Args[1] == "-version" || os.Args[1] == "--version") {
		printVersion()
		os.Exit(0)
	}
}

// handlePrintSampleConfig writes the annotated example config to stdout and exits when requested.
func handlePrintSampleConfig() {
	for _, arg := range os.Args[1:] {
		if arg == "--print-sample-config" || arg == "-print-sample-config" {
			fmt.Print(contrib.SampleConf())
			os.Exit(0)
		}
	}
}

// parseFlags registers pgwd CLI flags on cfg, parses os.Args, and returns whether
// -version was set. Call after loading config from file/env so flag values override
// those sources (see config.FinalizeAfterFlags). When true, the caller should
// printVersion and exit without starting the monitor.
func parseFlags(cfg *config.Config) (showVersion bool) {
	rejectRemovedThresholdFlags()
	snap := *cfg
	showVersionFlag := flag.Bool("version", false, "print version and exit")
	configPath := config.ConfigPath()
	flag.StringVar(&configPath, "config", configPath, "Config file path (PGWD_CONFIG); default /etc/pgwd/pgwd.conf")
	// Secret-bearing flags use empty defaults so -h / invalid flags cannot dump config secrets.
	flag.StringVar(&cfg.DBURL, "db-url", "", "PostgreSQL connection URL (PGWD_DB_URL); prefer env or password_from_secret — the flag value is visible in ps")
	flag.IntVar(&cfg.ThresholdIdle, "db-threshold-idle", cfg.ThresholdIdle, "Alert when idle connections >= N (PGWD_DB_THRESHOLD_IDLE)")
	flag.IntVar(&cfg.StaleAge, "db-stale-age", cfg.StaleAge, "Consider connection stale if open longer than N seconds (PGWD_DB_STALE_AGE)")
	flag.IntVar(&cfg.ThresholdStale, "db-threshold-stale", cfg.ThresholdStale, "Alert when stale connections (open > stale-age) >= N (PGWD_DB_THRESHOLD_STALE)")
	flag.IntVar(&cfg.LongQueryMinSeconds, "db-long-query-min-seconds", cfg.LongQueryMinSeconds, "Alert on active queries running longer than N seconds; 0=off. Requires metrics store; uses cooldown (PGWD_DB_LONG_QUERY_MIN_SECONDS)")
	flag.IntVar(&cfg.LongQueryCooldownSeconds, "db-long-query-cooldown-seconds", cfg.LongQueryCooldownSeconds, "Min seconds between long_query notifications per target; default 3600 when min-seconds set (PGWD_DB_LONG_QUERY_COOLDOWN_SECONDS)")
	flag.IntVar(&cfg.LongQueryMinCount, "db-long-query-min-count", cfg.LongQueryMinCount, "Alert when count of long-running queries >= N; default 1 (PGWD_DB_LONG_QUERY_MIN_COUNT)")
	flag.StringVar(&cfg.SlackWebhook, "notifications-slack-webhook", "", "Slack Incoming Webhook URL (PGWD_NOTIFICATIONS_SLACK_WEBHOOK)")
	flag.StringVar(&cfg.LokiURL, "notifications-loki-url", "", "Loki push API URL, e.g. http://localhost:3100/loki/api/v1/push (PGWD_NOTIFICATIONS_LOKI_URL)")
	flag.StringVar(&cfg.LokiLabels, "notifications-loki-labels", cfg.LokiLabels, "Loki labels, e.g. app=pgwd,env=prod (PGWD_NOTIFICATIONS_LOKI_LABELS)")
	flag.StringVar(&cfg.LokiOrgID, "notifications-loki-org-id", cfg.LokiOrgID, "Loki X-Scope-OrgID header (multi-tenancy); for 401 Unauthorized (PGWD_NOTIFICATIONS_LOKI_ORG_ID)")
	flag.StringVar(&cfg.LokiBearerToken, "notifications-loki-bearer-token", "", "Loki Authorization: Bearer token (PGWD_NOTIFICATIONS_LOKI_BEARER_TOKEN)")
	flag.BoolVar(&cfg.PagerDutyEnabled, "notifications-pagerduty-enabled", cfg.PagerDutyEnabled, "Enable PagerDuty Events v2 notifications (PGWD_NOTIFICATIONS_PAGERDUTY_ENABLED)")
	flag.StringVar(&cfg.PagerDutyRoutingKey, "notifications-pagerduty-routing-key", "", "PagerDuty Events v2 routing key (PGWD_NOTIFICATIONS_PAGERDUTY_ROUTING_KEY)")
	flag.StringVar(&cfg.PagerDutySeverity, "notifications-pagerduty-severity", cfg.PagerDutySeverity, "PagerDuty default severity (PGWD_NOTIFICATIONS_PAGERDUTY_SEVERITY; default warning)")
	flag.StringVar(&cfg.PagerDutySource, "notifications-pagerduty-source", cfg.PagerDutySource, "PagerDuty event source (PGWD_NOTIFICATIONS_PAGERDUTY_SOURCE; default pgwd)")
	flag.BoolVar(&cfg.TeamsEnabled, "notifications-teams-enabled", cfg.TeamsEnabled, "Enable Microsoft Teams notifications (PGWD_NOTIFICATIONS_TEAMS_ENABLED)")
	flag.StringVar(&cfg.TeamsWebhook, "notifications-teams-webhook", "", "Microsoft Teams incoming webhook URL (PGWD_NOTIFICATIONS_TEAMS_WEBHOOK)")
	flag.BoolVar(&cfg.GenericEnabled, "notifications-generic-enabled", cfg.GenericEnabled, "Enable generic webhook notifications (PGWD_NOTIFICATIONS_GENERIC_ENABLED)")
	flag.StringVar(&cfg.GenericWebhookURL, "notifications-generic-webhook-url", "", "Generic webhook target URL (PGWD_NOTIFICATIONS_GENERIC_WEBHOOK_URL)")
	flag.StringVar(&cfg.GenericJSONKey, "notifications-generic-json-key", cfg.GenericJSONKey, "Generic webhook JSON field for message text (PGWD_NOTIFICATIONS_GENERIC_JSON_KEY; default text)")
	flag.StringVar(&cfg.GenericHeadersJSON, "notifications-generic-headers", "", "Generic webhook HTTP headers as JSON object (PGWD_NOTIFICATIONS_GENERIC_HEADERS)")
	flag.StringVar(&cfg.GenericExtraFieldsJSON, "notifications-generic-extra-fields", "", "Generic webhook extra JSON fields as JSON object (PGWD_NOTIFICATIONS_GENERIC_EXTRA_FIELDS)")
	flag.StringVar(&cfg.GenericBodyTemplate, "notifications-generic-body-template", "", "Generic webhook Go template for custom JSON body (PGWD_NOTIFICATIONS_GENERIC_BODY_TEMPLATE)")
	flag.StringVar(&cfg.GenericHMACSecret, "notifications-generic-hmac-secret", "", "Generic webhook HMAC-SHA256 signing secret (PGWD_NOTIFICATIONS_GENERIC_HMAC_SECRET)")
	flag.StringVar(&cfg.GenericHMACHeader, "notifications-generic-hmac-header", cfg.GenericHMACHeader, "Generic webhook HMAC signature header (PGWD_NOTIFICATIONS_GENERIC_HMAC_HEADER; default X-Pgwd-Signature)")
	flag.IntVar(&cfg.RetryMaxAttempts, "notifications-retry-max-attempts", cfg.RetryMaxAttempts, "Notifier HTTP retry max attempts (PGWD_NOTIFICATIONS_RETRY_MAX_ATTEMPTS; default 3)")
	retryInitialBackoff := flag.String("notifications-retry-initial-backoff", "", "Notifier HTTP retry initial backoff, e.g. 1s (PGWD_NOTIFICATIONS_RETRY_INITIAL_BACKOFF; default 1s)")
	retryMaxBackoff := flag.String("notifications-retry-max-backoff", "", "Notifier HTTP retry max backoff, e.g. 10s (PGWD_NOTIFICATIONS_RETRY_MAX_BACKOFF; default 10s)")
	flag.BoolVar(&cfg.RepeatWhileFiring, "notifications-repeat-while-firing", cfg.RepeatWhileFiring, "Re-send threshold alerts every interval while bad state persists; default off = transition/escalation only (PGWD_NOTIFICATIONS_REPEAT_WHILE_FIRING)")
	flag.IntVar(&cfg.Interval, "interval", cfg.Interval, "Run every N seconds; 0 = run once (PGWD_INTERVAL)")
	flag.BoolVar(&cfg.DryRun, "dry-run", cfg.DryRun, "Only print, do not send notifications (PGWD_DRY_RUN)")
	flag.BoolVar(&cfg.Strict, "strict", cfg.Strict, "One-shot: exit 4 when notifier delivery fails; daemon logs and continues (PGWD_STRICT)")
	flag.BoolVar(&cfg.EnableCollector, "enable-collector", cfg.EnableCollector, "Send anonymous usage telemetry on daemon startup (PGWD_ENABLE_COLLECTOR; default false)")
	flag.BoolVar(&cfg.EnableUpdateCheck, "enable-update-check", cfg.EnableUpdateCheck, "Check GitHub for newer pgwd releases on daemon startup (PGWD_ENABLE_UPDATE_CHECK; default true)")
	flag.BoolVar(&cfg.ForceNotification, "force-notification", cfg.ForceNotification, "Always send a test notification to validate delivery/format (PGWD_FORCE_NOTIFICATION)")
	flag.IntVar(&cfg.DefaultThresholdPercent, "db-default-threshold-percent", cfg.DefaultThresholdPercent, "Retained for config compatibility; not used for alerting when -db-threshold-levels is active (PGWD_DB_DEFAULT_THRESHOLD_PERCENT)")
	flag.StringVar(&cfg.ThresholdLevels, "db-threshold-levels", cfg.ThresholdLevels, "Comma-separated percentages for 3-tier alerts, e.g. 75,85,95 (attention/alert/danger). Only the highest breached level fires. (PGWD_DB_THRESHOLD_LEVELS)")
	flag.StringVar(&cfg.KubePostgres, "kube-postgres", cfg.KubePostgres, "Connect via port-forward (client-go): namespace/type/name (e.g. default/svc/postgres) (PGWD_KUBE_POSTGRES)")
	flag.StringVar(&cfg.KubeLoki, "kube-loki", cfg.KubeLoki, "Connect to Loki via port-forward when Loki is inside the cluster: namespace/type/name (e.g. monitoring/svc/loki) (PGWD_KUBE_LOKI)")
	flag.StringVar(&cfg.KubeContext, "kube-context", cfg.KubeContext, "Kubectl context to use (empty = current context) (PGWD_KUBE_CONTEXT)")
	flag.IntVar(&cfg.KubeLocalPort, "kube-local-port", cfg.KubeLocalPort, "Local port for kube port-forward (default 5432) (PGWD_KUBE_LOCAL_PORT)")
	flag.IntVar(&cfg.KubeLokiLocalPort, "kube-loki-local-port", cfg.KubeLokiLocalPort, "Local port for Loki port-forward (default 3100) (PGWD_KUBE_LOKI_LOCAL_PORT)")
	flag.IntVar(&cfg.KubeLokiRemotePort, "kube-loki-remote-port", cfg.KubeLokiRemotePort, "Remote port on the Loki service (default 3100) (PGWD_KUBE_LOKI_REMOTE_PORT)")
	flag.StringVar(&cfg.Client, "client", cfg.Client, "Client name for this monitor instance — REQUIRED (PGWD_CLIENT); identifies which monitor sent the alert")
	flag.IntVar(&cfg.TestMaxConnections, "test-max-connections", cfg.TestMaxConnections, "Override server max_connections for defaults and display (for testing alerts; 0 = use server) (PGWD_TEST_MAX_CONNECTIONS)")
	flag.BoolVar(&cfg.ValidateK8sAccess, "validate-k8s-access", cfg.ValidateK8sAccess, "Validate cluster connectivity and list pods, then exit. Use -kube-context to select context. (PGWD_VALIDATE_K8S_ACCESS)")
	flag.StringVar(&cfg.LogLevel, "log-level", cfg.LogLevel, "Log level: info (default) or debug. Debug = verbose dry-run stats every interval (PGWD_LOG_LEVEL)")
	flag.StringVar(&cfg.ExportMetricsFormat, "export-metrics-format", cfg.ExportMetricsFormat, "Export persisted metrics from the configured metrics store; format: csv (file). Then exit (PGWD_EXPORT_METRICS_FORMAT)")
	flag.StringVar(&cfg.ExportMetricsDestination, "export-metrics-destination", cfg.ExportMetricsDestination, "Output path for -export-metrics-format csv (PGWD_EXPORT_METRICS_DESTINATION)")
	flag.Parse()
	restoreUnvisitedSecrets(cfg, snap)
	if *retryInitialBackoff != "" {
		if d, err := time.ParseDuration(*retryInitialBackoff); err == nil {
			cfg.RetryInitialBackoff = d
		}
	}
	if *retryMaxBackoff != "" {
		if d, err := time.ParseDuration(*retryMaxBackoff); err == nil {
			cfg.RetryMaxBackoff = d
		}
	}
	return *showVersionFlag
}

func restoreUnvisitedSecrets(cfg *config.Config, snap config.Config) {
	visited := make(map[string]struct{})
	flag.Visit(func(f *flag.Flag) { visited[f.Name] = struct{}{} })
	restore := func(name string, dst *string, src string) {
		if _, ok := visited[name]; !ok {
			*dst = src
		}
	}
	restore("db-url", &cfg.DBURL, snap.DBURL)
	restore("notifications-slack-webhook", &cfg.SlackWebhook, snap.SlackWebhook)
	restore("notifications-loki-url", &cfg.LokiURL, snap.LokiURL)
	restore("notifications-loki-bearer-token", &cfg.LokiBearerToken, snap.LokiBearerToken)
	restore("notifications-pagerduty-routing-key", &cfg.PagerDutyRoutingKey, snap.PagerDutyRoutingKey)
	restore("notifications-teams-webhook", &cfg.TeamsWebhook, snap.TeamsWebhook)
	restore("notifications-generic-webhook-url", &cfg.GenericWebhookURL, snap.GenericWebhookURL)
	restore("notifications-generic-headers", &cfg.GenericHeadersJSON, snap.GenericHeadersJSON)
	restore("notifications-generic-extra-fields", &cfg.GenericExtraFieldsJSON, snap.GenericExtraFieldsJSON)
	restore("notifications-generic-body-template", &cfg.GenericBodyTemplate, snap.GenericBodyTemplate)
	restore("notifications-generic-hmac-secret", &cfg.GenericHMACSecret, snap.GenericHMACSecret)
}

func rejectRemovedThresholdFlags() {
	for _, arg := range os.Args[1:] {
		switch {
		case strings.HasPrefix(arg, "-db-threshold-total"):
			log.Fatalf("pgwd: -db-threshold-total was removed in v1.0; use -db-threshold-levels (e.g. -db-threshold-levels 75,85,95)")
		case strings.HasPrefix(arg, "-db-threshold-active"):
			log.Fatalf("pgwd: -db-threshold-active was removed in v1.0; use -db-threshold-levels (e.g. -db-threshold-levels 75,85,95)")
		case strings.HasPrefix(arg, "-notify-on-connect-failure"):
			log.Fatalf("pgwd: -notify-on-connect-failure was removed in v1.0; connect failure notifications are always sent when notifiers are configured")
		}
	}
}

// validateConfig runs validator.Validate on the merged config (file, env, flags).
// On failure it logs the error and exits; on success it returns so main can start
// kube port-forwards and the monitor loop.
func validateConfig(cfg *config.Config) {
	if err := validator.Validate(cfg); err != nil {
		log.Fatal(err)
	}
}

// exportMetricsAndExit runs a one-shot export of persisted check history from the
// configured metrics store (sqlite.path or metrics_store) to dest using format
// (e.g. csv). Requires both -export-metrics-format and -export-metrics-destination;
// logs the row count and exits 0 on success, or log.Fatal on error.
func exportMetricsAndExit(cfg *config.Config) {
	format := strings.TrimSpace(cfg.ExportMetricsFormat)
	dest := strings.TrimSpace(cfg.ExportMetricsDestination)
	if format == "" || dest == "" {
		log.Fatal("pgwd: -export-metrics-format and -export-metrics-destination must both be set (e.g. -export-metrics-format csv -export-metrics-destination /path/out.csv)")
	}
	ctx := context.Background()
	n, err := metricsexport.Export(ctx, format, dest, cfg)
	if err != nil {
		log.Fatalf("pgwd: metrics export: %v", err)
	}
	log.Printf("pgwd: exported %d metrics row(s) via format=%q to %s", n, format, dest)
	os.Exit(0)
}

// setupKube configures Kubernetes access when -kube-postgres is set. If KubePostgres
// is empty, it returns a no-op cleanup and leaves cfg unchanged. Otherwise it
// optionally loads the DB password from a Secret (kube.password_from_secret),
// rejects the removed DISCOVER_MY_PASSWORD placeholder, rewrites cfg.DBURL to
// localhost, and starts client-go port-forward. Returns a cleanup that stops the
// forward; defer it from main.
func setupKube(ctx context.Context, cfg *config.Config) (cleanup func()) {
	if cfg.KubePostgres == "" {
		return func() {}
	}
	if err := kube.RequireKubectl(); err != nil {
		log.Fatalf("kube-postgres: %v", err)
	}
	namespace, resource, err := kube.ParseKubePostgres(cfg.KubePostgres)
	if err != nil {
		log.Fatalf("kube-postgres: %v", err)
	}
	if cfg.KubeLocalPort < 1 || cfg.KubeLocalPort > 65535 {
		log.Fatal("kube-local-port must be between 1 and 65535")
	}
	secret := kube.PasswordFromSecret{
		Namespace: cfg.KubePasswordFromSecret.Namespace,
		Name:      cfg.KubePasswordFromSecret.Name,
		Key:       cfg.KubePasswordFromSecret.Key,
	}
	if secret.Namespace == "" && secret.Name != "" {
		secret.Namespace = namespace
	}
	finalURL, err := kube.ResolveKubeDBURL(ctx, cfg.KubeContext, cfg.DBURL, secret, cfg.KubeLocalPort)
	if err != nil {
		log.Fatalf("kube-postgres: %v", err)
	}
	cfg.DBURL = finalURL
	cleanup, err = kube.StartPortForward(ctx, cfg.KubeContext, namespace, resource, cfg.KubeLocalPort)
	if err != nil {
		log.Fatalf("kube port-forward: %v", err)
	}
	return cleanup
}

// setupKubeLoki starts port-forward to Loki when -kube-loki is set and LokiURL is empty.
// Sets cfg.LokiURL to localhost:port. Returns a cleanup function. Call it on exit.
func setupKubeLoki(ctx context.Context, cfg *config.Config) (cleanup func()) {
	if cfg.KubeLoki == "" || cfg.LokiURL != "" {
		return func() {}
	}
	if err := kube.RequireKubectl(); err != nil {
		log.Fatalf("kube-loki: %v", err)
	}
	namespace, resource, err := kube.ParseKubePostgres(cfg.KubeLoki)
	if err != nil {
		log.Fatalf("kube-loki: %v", err)
	}
	cfg.LokiURL = fmt.Sprintf("http://127.0.0.1:%d/loki/api/v1/push", cfg.KubeLokiLocalPort)
	cleanup, err = kube.StartPortForwardTo(ctx, cfg.KubeContext, namespace, resource, cfg.KubeLokiLocalPort, cfg.KubeLokiRemotePort)
	if err != nil {
		log.Fatalf("kube-loki port-forward: %v", err)
	}
	return cleanup
}

// LogStartupBanner logs version, build metadata, platform, and log level at daemon start.
func LogStartupBanner(cfg *config.Config) {
	logStartupBanner(cfg)
}

func logStartupBanner(cfg *config.Config) {
	c := commit
	if c == "" {
		c = "unknown"
	}
	built := buildDate
	if built == "" {
		built = "unknown"
	}
	br := branch
	if br == "" {
		br = "unknown"
	}
	log.Printf("pgwd: starting %s (branch %s, commit %s, built %s) %s/%s log_level=%s",
		version, br, c, built, runtime.GOOS, runtime.GOARCH, cfg.LogLevel)
}

// LogConfigTrace logs config file load status and env/CLI usage (debug).
func LogConfigTrace(path string, configLoaded bool, hasCLIArgs bool) {
	logConfigTrace(path, configLoaded, hasCLIArgs)
}

func logConfigTrace(path string, configLoaded bool, hasCLIArgs bool) {
	if path != "" {
		if configLoaded {
			log.Printf("pgwd: config file %s: loaded", path)
		} else {
			log.Printf("pgwd: config file %s: not found", path)
		}
	}
	envCount := 0
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "PGWD_") {
			envCount++
		}
	}
	if configLoaded {
		if envCount > 0 {
			log.Printf("pgwd: PGWD_* env: %d var(s) set, ignored (config file is source)", envCount)
		} else {
			log.Printf("pgwd: PGWD_* env: not set")
		}
	} else {
		if envCount == 0 {
			log.Printf("pgwd: PGWD_* env: not set")
		} else {
			log.Printf("pgwd: PGWD_* env: %d var(s) set", envCount)
		}
	}
	if !hasCLIArgs {
		log.Printf("pgwd: CLI params: not used")
	} else {
		log.Printf("pgwd: CLI params: used")
	}
}

// Run is the pgwd entry point: load config, optional kube port-forwards, run checks.
func Run() {
	handleVersion()
	handlePrintSampleConfig()

	cfg, loaded, configPath := loadAndParseConfig()
	applyDBURLOverride(&cfg)
	if strings.TrimSpace(cfg.ExportMetricsFormat) != "" {
		exportMetricsAndExit(&cfg)
	}
	if cfg.ValidateK8sAccess {
		if err := kube.ValidateKubernetesAccess(context.Background(), cfg.KubeContext); err != nil {
			log.Fatalf("validate-k8s-access: %v", err)
		}
		os.Exit(0)
	}
	validateConfig(&cfg)

	if cfg.Interval > 0 {
		startCollector(&cfg)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg.PromoteSingleDatabaseForKube()
	if cfg.KubePostgres != "" {
		defer setupKube(ctx, &cfg)()
	}
	defer setupKubeLoki(ctx, &cfg)()

	senders := run.BuildSenders(&cfg)
	targets := cfg.Targets()
	st := openStoreIfConfigured(&cfg)
	if st != nil {
		defer st.Close()
	}
	httpCleanup := setupHTTPIfConfigured(&cfg, st)
	defer httpCleanup()
	maybeApplyPledge(&cfg)
	maybeLogConfigTrace(&cfg, configPath, loaded, len(os.Args) > 1)

	prevStates := make([]string, len(targets))
	connectFails := runAllTargetsOnce(ctx, &cfg, senders, st, targets, prevStates)
	if cfg.Interval <= 0 {
		exitIfOneShotAllConnectFailed(&cfg, targets, connectFails)
		return
	}
	runTickerLoop(ctx, &cfg, senders, st, targets, prevStates)
}

// runAllTargetsOnce runs one check per target and returns how many failed to connect.
func runAllTargetsOnce(ctx context.Context, cfg *config.Config, senders []notify.Sender, st store.MetricsStorer, targets []config.DatabaseTarget, prevStates []string) int {
	connectFails := 0
	for i, t := range targets {
		var memPrev *string
		if i < len(prevStates) {
			memPrev = &prevStates[i]
		}
		if runOneTarget(ctx, t, cfg, senders, st, targets, memPrev) {
			connectFails++
		}
	}
	return connectFails
}

// loadAndParseConfig reads YAML (if present), applies defaults and env, parses CLI
// flags, and handles -version early exit. Returns cfg, whether the file loaded,
// and the config path used.
func loadAndParseConfig() (config.Config, bool, string) {
	path := config.ConfigPath()
	cfg, loaded, err := config.FromFile(path)
	if err != nil {
		log.Fatalf("pgwd: config file %s: %v", path, err)
	}
	if !loaded {
		if config.ConfigPathExplicit() {
			fatalf("pgwd: config file %s: not found", path)
		}
		config.ApplyDefaults(&cfg)
		if err := config.ApplyEnv(&cfg); err != nil {
			fatalf("pgwd: %v", err)
		}
	} else {
		config.ApplyDefaults(&cfg)
	}
	if parseFlags(&cfg) {
		printVersion()
		os.Exit(0)
	}
	cfg.ApplyVisitedThresholdFlags(visitedFlags())
	config.FinalizeAfterFlags(&cfg)
	logStartupBanner(&cfg)
	return cfg, loaded, path
}

// visitedFlags returns the set of flag names passed on the command line.
func visitedFlags() map[string]struct{} {
	visited := make(map[string]struct{})
	flag.Visit(func(f *flag.Flag) { visited[f.Name] = struct{}{} })
	return visited
}

// maybeApplyPledge calls OpenBSD pledge after store/HTTP setup (#80).
// Skipped when kube port-forward is enabled (needs broader capabilities).
func maybeApplyPledge(cfg *config.Config) {
	if cfg == nil {
		return
	}
	if cfg.KubePostgres != "" {
		return
	}
	if cfg.KubeLoki != "" {
		return
	}
	openbsd.ApplyPledge()
}

// MaybeLogConfigTrace emits LogConfigTrace when log-level is debug.
func MaybeLogConfigTrace(cfg *config.Config, path string, loaded bool, hasCLIArgs bool) {
	maybeLogConfigTrace(cfg, path, loaded, hasCLIArgs)
}

func maybeLogConfigTrace(cfg *config.Config, path string, loaded bool, hasCLIArgs bool) {
	if cfg.LogLevel == "debug" {
		logConfigTrace(path, loaded, hasCLIArgs)
	}
}

// ApplyDBURLOverride clears databases when -db-url is set for a one-shot run.
func ApplyDBURLOverride(cfg *config.Config) {
	applyDBURLOverride(cfg)
}

func applyDBURLOverride(cfg *config.Config) {
	if cfg.DBURL != "" && cfg.Interval <= 0 && cfg.UsesDatabases() {
		cfg.Databases = nil
	}
}

// openStoreIfConfigured opens the metrics store (SQLite, PostgreSQL, or MySQL) when
// configured in cfg. Returns nil when no store driver/path/dsn is set; log.Fatal on
// open errors.
func openStoreIfConfigured(cfg *config.Config) store.MetricsStorer {
	switch metricsstore.Driver(cfg) {
	case metricsstore.DriverSQLite:
		if cfg.SqlitePath == "" {
			return nil
		}
		st, err := store.Open(cfg.SqlitePath, cfg.SqliteMaxMetrics)
		if err != nil {
			log.Fatalf("sqlite metrics store: %v", err)
		}
		return st
	case metricsstore.DriverPostgres, metricsstore.DriverMySQL:
		st, err := store.OpenSQLMetrics(metricsstore.Driver(cfg), cfg.MetricsStoreDSN, cfg.SqliteMaxMetrics)
		if err != nil {
			log.Fatalf("metrics SQL store: %v", err)
		}
		return st
	default:
		return nil
	}
}

// setupHTTPIfConfigured starts the HTTP server (health + /metrics) when http.listen
// is set. Returns a no-op cleanup when disabled, or a shutdown function to defer.
func setupHTTPIfConfigured(cfg *config.Config, st store.MetricsStorer) func() {
	if cfg.HTTPListen == "" {
		return func() {}
	}
	if httpsrv.WarnInsecureMetricsBind(cfg) {
		log.Printf("pgwd: warning: http.listen %q exposes anonymous /metrics on a non-loopback address; set http.metrics_token or bind 127.0.0.1", cfg.HTTPListen)
	}
	httpSrv := httpsrv.New(cfg, st)
	if err := httpSrv.Start(); err != nil {
		log.Fatalf("http: %v", err)
	}
	log.Printf("pgwd: HTTP listening on %s (%s%s)", cfg.HTTPListen, cfg.HTTPBasePath, cfg.HTTPHealthPath)
	return func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := httpSrv.Stop(shutdownCtx); err != nil {
			log.Printf("http shutdown: %v", err)
		}
	}
}

// exitStrictIf exits with ExitStrictNotify when -strict is set and delivery failed.
// Daemon mode (interval > 0) logs and continues so a transient notifier outage does not kill the process (#85).
func exitStrictIf(cfg *config.Config, deliveryFailed bool) {
	if cfg == nil || !cfg.Strict || !deliveryFailed {
		return
	}
	if cfg.Interval > 0 {
		log.Printf("pgwd: strict mode: notifier delivery failed (daemon continues)")
		return
	}
	log.Printf("pgwd: strict mode: notifier delivery failed")
	exitFunc(ExitStrictNotify)
}

// exitConnectFailureIf exits with ExitConnectFailure for single-target connect failure.
// Daemon mode (interval > 0) logs and returns so a transient outage does not kill the process.
func exitConnectFailureIf(cfg *config.Config, targets []config.DatabaseTarget) {
	if len(targets) != 1 {
		return
	}
	log.Printf("postgres connect failed (check database URL, connectivity, and credentials)")
	if cfg != nil && cfg.Interval > 0 {
		return
	}
	exitFunc(ExitConnectFailure)
}

// exitIfOneShotAllConnectFailed exits 2 when every target failed to connect in one-shot mode (#86).
func exitIfOneShotAllConnectFailed(cfg *config.Config, targets []config.DatabaseTarget, connectFails int) {
	if cfg == nil || cfg.Interval > 0 || len(targets) == 0 || connectFails < len(targets) {
		return
	}
	if len(targets) == 1 {
		// Single-target already exits inside handleConnectFailure / exitConnectFailureIf.
		return
	}
	log.Printf("postgres connect failed for all %d databases (check URLs, connectivity, and credentials)", len(targets))
	exitFunc(ExitConnectFailure)
}

// exitQueryErrorIf exits with ExitQueryError on one-shot single-target stats query failure.
// Daemon mode (interval > 0) logs and continues so a transient query error does not kill the process.
func exitQueryErrorIf(cfg *config.Config, targets []config.DatabaseTarget, queryFailed bool) {
	if !queryFailed || cfg.Interval > 0 || len(targets) != 1 {
		return
	}
	log.Printf("postgres stats query failed")
	exitFunc(ExitQueryError)
}

func notifyPersistContext(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(parent), 15*time.Second)
}

// handleConnectFailure notifies (if configured), persists connect_failure when a store is set,
// then exits 2 for one-shot single-target (daemon continues), or logs for multi-DB.

func handleConnectFailure(ctx context.Context, senders []notify.Sender, targetCfg *config.Config, cluster, client, ns, db string, connectErr error, targets []config.DatabaseTarget, st store.MetricsStorer) {
	nctx, cancel := notifyPersistContext(ctx)
	defer cancel()
	exitStrictIf(targetCfg, run.NotifyConnectFailure(nctx, senders, targetCfg, cluster, client, ns, db, connectErr))
	run.PersistConnectFailure(nctx, st, cluster, client, ns, db, connectErr)
	if len(targets) == 1 {
		exitConnectFailureIf(targetCfg, targets)
		return
	}
	log.Printf("postgres connect failed [%s]: %v", client, connectErr)
}

// runOneTarget connects to one database target, applies threshold defaults, and
// runs the first check. On connect or threshold errors it notifies (if configured)
// and returns; one-shot single-target exits the process on connect failure (daemon continues).
// memPrev is the per-target firing latch used when no metrics store is configured (#32).
// The returned bool is true when the target failed to connect (Pool/Ping).
func runOneTarget(ctx context.Context, t config.DatabaseTarget, cfg *config.Config, senders []notify.Sender, st store.MetricsStorer, targets []config.DatabaseTarget, memPrev *string) (connectFailed bool) {
	checkCtx, cancel := context.WithTimeout(ctx, CheckTimeout(cfg))
	defer cancel()

	targetCfg := cfg.ConfigForTarget(t)
	runCluster, runClient, runNamespace, runDatabase := run.RunContextStrings(checkCtx, targetCfg, t.URL)

	pool, err := postgres.Pool(checkCtx, t.URL)
	if err != nil {
		handleConnectFailure(ctx, senders, targetCfg, runCluster, runClient, runNamespace, runDatabase, err, targets, st)
		return true
	}
	defer pool.Close()

	// pgxpool is lazy; Ping forces a real connection so connect failures map to exit 2 (one-shot).
	if err := pool.Ping(checkCtx); err != nil {
		handleConnectFailure(ctx, senders, targetCfg, runCluster, runClient, runNamespace, runDatabase, err, targets, st)
		return true
	}

	if err := run.ApplyThresholdDefaults(checkCtx, pool, targetCfg); err != nil {
		nctx, cancel := notifyPersistContext(ctx)
		defer cancel()
		exitStrictIf(targetCfg, run.NotifyConnectFailure(nctx, senders, targetCfg, runCluster, runClient, runNamespace, runDatabase, err))
		log.Printf("threshold config error [%s]: %v", t.Client, err)
		exitQueryErrorIf(targetCfg, targets, true)
		return false
	}
	outcome := run.MakeRunFunc(checkCtx, pool, targetCfg, senders, st, runCluster, runClient, runNamespace, runDatabase, memPrev)()
	exitStrictIf(targetCfg, outcome.DeliveryFailed)
	exitQueryErrorIf(targetCfg, targets, outcome.QueryFailed)
	return false
}

// runTickerLoop repeats runOneTarget for every target every cfg.Interval seconds
// until ctx is cancelled (SIGINT/SIGTERM).
func runTickerLoop(ctx context.Context, cfg *config.Config, senders []notify.Sender, st store.MetricsStorer, targets []config.DatabaseTarget, prevStates []string) {
	ticker := time.NewTicker(time.Duration(cfg.Interval) * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_ = runAllTargetsOnce(ctx, cfg, senders, st, targets, prevStates)
		}
	}
}
