// Package run implements the per-check orchestration: event collection, hysteresis,
// notification delivery, and resolution alerts. Extracted from cmd/pgwd for test coverage.
package run

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strings"
	"time"

	"github.com/hrodrig/pgwd/internal/checker"
	"github.com/hrodrig/pgwd/internal/config"
	"github.com/hrodrig/pgwd/internal/notify"
	"github.com/hrodrig/pgwd/internal/postgres"
	"github.com/hrodrig/pgwd/internal/store"
	"github.com/jackc/pgx/v5/pgconn"
)

// RunContextStrings derives alert and metrics-store identity fields for one check run.
func RunContextStrings(ctx context.Context, cfg *config.Config, dbURL string) (cluster, client, namespace, database string) {
	if cfg.KubePostgres != "" {
		cluster = kubeClusterName(ctx, cfg.KubeContext)
	}
	client = cfg.Client
	if cfg.KubePostgres != "" {
		if ns, _, err := parseKubePostgres(cfg.KubePostgres); err == nil {
			namespace = ns
		}
	}
	if u, err := url.Parse(dbURL); err == nil && u.Path != "" {
		database = strings.TrimPrefix(strings.TrimSpace(u.Path), "/")
	}
	return cluster, client, namespace, database
}

// kubeClusterName and parseKubePostgres are thin wrappers so run tests avoid importing kube
// with client-go side effects in table tests (ClusterName still used from kube in production).
var (
	kubeClusterName   = func(ctx context.Context, kubeContext string) string { return "" }
	parseKubePostgres = func(input string) (namespace, resource string, err error) { return "", "", nil }
)

// SetKubeHelpers wires Kubernetes helpers from internal/kube (call from cmd/pgwd init).
func SetKubeHelpers(clusterName func(context.Context, string) string, parsePostgres func(string) (string, string, error)) {
	if clusterName != nil {
		kubeClusterName = clusterName
	}
	if parsePostgres != nil {
		parseKubePostgres = parsePostgres
	}
}

// BuildSenders constructs notification backends configured in cfg.
func BuildSenders(cfg *config.Config) []notify.Sender {
	notify.ApplyRetryConfig(NotifyRetryFromConfig(cfg))
	var senders []notify.Sender
	if cfg.SlackWebhook != "" {
		senders = append(senders, &notify.Slack{WebhookURL: cfg.SlackWebhook})
	}
	if cfg.LokiURL != "" {
		senders = append(senders, &notify.Loki{
			URL:         cfg.LokiURL,
			Labels:      notify.ParseLokiLabels(cfg.LokiLabels),
			OrgID:       cfg.LokiOrgID,
			BearerToken: cfg.LokiBearerToken,
		})
	}
	if cfg.PagerDutyActive() {
		senders = append(senders, &notify.PagerDuty{
			RoutingKey: cfg.PagerDutyRoutingKey,
			Severity:   cfg.PagerDutySeverity,
			Source:     cfg.PagerDutySource,
		})
	}
	if cfg.TeamsActive() {
		senders = append(senders, &notify.Teams{WebhookURL: cfg.TeamsWebhook})
	}
	if cfg.GenericActive() {
		senders = append(senders, &notify.GenericWebhook{
			WebhookURL:   cfg.GenericWebhookURL,
			JSONKey:      cfg.GenericJSONKey,
			Headers:      cfg.GenericHeaders,
			ExtraFields:  cfg.GenericExtraFields,
			BodyTemplate: cfg.GenericBodyTemplate,
			HMACSecret:   cfg.GenericHMACSecret,
			HMACHeader:   cfg.GenericHMACHeader,
		})
	}
	return senders
}

// NotifyRetryFromConfig maps cfg retry fields to notify.RetryConfig with defaults.
func NotifyRetryFromConfig(cfg *config.Config) notify.RetryConfig {
	rc := notify.RetryConfig{
		MaxAttempts:    cfg.RetryMaxAttempts,
		InitialBackoff: cfg.RetryInitialBackoff,
		MaxBackoff:     cfg.RetryMaxBackoff,
	}
	if rc.MaxAttempts <= 0 {
		rc.MaxAttempts = notify.DefaultRetryConfig.MaxAttempts
	}
	if rc.InitialBackoff <= 0 {
		rc.InitialBackoff = notify.DefaultRetryConfig.InitialBackoff
	}
	if rc.MaxBackoff <= 0 {
		rc.MaxBackoff = notify.DefaultRetryConfig.MaxBackoff
	}
	return rc
}

// IsTooManyClientsError reports whether err is Postgres SQLSTATE 53300.
func IsTooManyClientsError(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "53300"
}

// NotifyConnectFailure sends an infrastructure alert when Postgres cannot be reached.
// Returns true when senders were configured but every delivery failed (for -strict).
func NotifyConnectFailure(ctx context.Context, senders []notify.Sender, cfg *config.Config, cluster, client, ns, db string, connectErr error) bool {
	if len(senders) == 0 || cfg.DryRun {
		return false
	}
	log.Printf("Sending notification…")
	tooManyClients := IsTooManyClientsError(connectErr)
	ev := notify.Event{
		Stats:          postgres.ConnectionStats{},
		Threshold:      "connect_failure",
		ThresholdValue: 0,
		Message:        "pgwd could not connect to Postgres. Check database URL, connectivity, credentials, or infrastructure.",
		Cluster:        cluster,
		Client:         client,
		Namespace:      ns,
		Database:       db,
	}
	if tooManyClients {
		ev.Threshold = "too_many_clients"
		ev.Message = "Postgres rejected connection: too many clients already (max_connections exceeded). Database is saturated — urgent."
	}
	sent := 0
	for _, s := range senders {
		if sendErr := s.Send(ctx, ev); sendErr != nil {
			log.Printf("notify (connect failure): %v", sendErr)
		} else {
			sent++
		}
	}
	if sent > 0 {
		log.Printf("Notification sent")
	}
	return sent == 0
}

// ApplyThresholdDefaults reads max_connections and validates threshold configuration.
func ApplyThresholdDefaults(ctx context.Context, pool postgres.Querier, cfg *config.Config) error {
	maxConn, maxConnErr := postgres.MaxConnections(ctx, pool)
	if cfg.TestMaxConnections > 0 {
		maxConn = cfg.TestMaxConnections
	}
	return checker.ValidateThresholdConfig(cfg, maxConn, maxConnErr)
}

// RunCheckResult is returned by DoRunCheck for store integration.
type RunCheckResult struct {
	Stats              postgres.ConnectionStats
	MaxConn            int
	Events             []notify.Event
	StaleCount         int
	StaleCountForStore int
}

// DoRunCheck reads connection stats from Postgres and collects threshold events.
func DoRunCheck(ctx context.Context, pool postgres.Querier, cfg *config.Config, cluster, client, ns, db string) (RunCheckResult, error) {
	var res RunCheckResult
	stats, err := postgres.Stats(ctx, pool)
	if err != nil {
		return res, err
	}
	res.Stats = stats
	res.MaxConn, _ = postgres.MaxConnections(ctx, pool)
	if cfg.TestMaxConnections > 0 {
		res.MaxConn = cfg.TestMaxConnections
	}
	if cfg.StaleAge > 0 {
		res.StaleCount, _ = postgres.StaleCount(ctx, pool, cfg.StaleAge)
	}
	staleAgeForStore := cfg.SqliteStaleAge
	if staleAgeForStore <= 0 {
		staleAgeForStore = cfg.StaleAge
	}
	if staleAgeForStore > 0 {
		res.StaleCountForStore, _ = postgres.StaleCount(ctx, pool, staleAgeForStore)
	} else {
		res.StaleCountForStore = res.StaleCount
	}
	res.Events = collectEvents(ctx, pool, cfg, stats, res.MaxConn, cluster, client, ns, db)
	return res, nil
}

func collectEvents(ctx context.Context, pool postgres.Querier, cfg *config.Config, stats postgres.ConnectionStats, maxConn int, cluster, client, ns, db string) []notify.Event {
	var events []notify.Event
	ev := checker.BaseEvent(stats, maxConn, cfg.TestMaxConnections > 0, cluster, client, ns, db)

	if cfg.ThresholdStale > 0 && cfg.StaleAge > 0 {
		if e := collectStaleEvent(ctx, pool, cfg, ev); e != nil {
			events = append(events, *e)
		}
	}
	if cfg.LongQueryMinSeconds > 0 {
		if e := collectLongQueryEvent(ctx, pool, cfg, ev); e != nil {
			events = append(events, *e)
		}
	}
	if cfg.UsesLevelMode() && maxConn > 0 {
		if e := checker.CollectLevelModeEvent(ev, cfg, stats, maxConn); e != nil {
			events = append(events, *e)
		}
	}
	if cfg.ThresholdIdle > 0 && stats.Idle >= cfg.ThresholdIdle {
		e := ev
		e.Threshold = "idle"
		e.ThresholdValue = cfg.ThresholdIdle
		e.Message = fmt.Sprintf("Idle connections %d >= %d", stats.Idle, cfg.ThresholdIdle)
		events = append(events, e)
	}
	if cfg.ForceNotification {
		e := ev
		e.Threshold = "test"
		e.ThresholdValue = 0
		e.Message = "Test notification — delivery check (force-notification)."
		events = append(events, e)
	}
	return events
}

func collectStaleEvent(ctx context.Context, pool postgres.Querier, cfg *config.Config, ev notify.Event) *notify.Event {
	staleCount, err := postgres.StaleCount(ctx, pool, cfg.StaleAge)
	if err != nil {
		log.Printf("stale count: %v", err)
		return nil
	}
	if staleCount < cfg.ThresholdStale {
		return nil
	}
	e := ev
	e.Threshold = "stale"
	e.ThresholdValue = cfg.ThresholdStale
	e.Message = fmt.Sprintf("Stale connections (open > %ds): %d >= %d", cfg.StaleAge, staleCount, cfg.ThresholdStale)
	return &e
}

func collectLongQueryEvent(ctx context.Context, pool postgres.Querier, cfg *config.Config, ev notify.Event) *notify.Event {
	n, err := postgres.LongQueryCount(ctx, pool, cfg.LongQueryMinSeconds)
	if err != nil {
		log.Printf("long query count: %v", err)
		return nil
	}
	if n < cfg.LongQueryMinCount {
		return nil
	}
	e := ev
	e.Threshold = "long_query"
	e.ThresholdValue = cfg.LongQueryMinCount
	e.Level = "attention"
	e.Message = fmt.Sprintf("Long-running queries (active, runtime > %ds): %d >= %d", cfg.LongQueryMinSeconds, n, cfg.LongQueryMinCount)
	return &e
}

// SendEvents delivers each event to all senders. Returns thresholds for which at least one send succeeded,
// and whether any non-dry-run event had senders configured but zero successful deliveries.
func SendEvents(ctx context.Context, senders []notify.Sender, cfg *config.Config, events []notify.Event) (map[string]bool, bool) {
	sent := make(map[string]bool)
	deliveryFailed := false
	for _, ev := range events {
		if cfg.DryRun {
			log.Printf("[dry-run] would send: %s", ev.Message)
			continue
		}
		if len(senders) == 0 {
			continue
		}
		n := 0
		for _, s := range senders {
			if err := s.Send(ctx, ev); err != nil {
				log.Printf("notify: %v", err)
			} else {
				n++
			}
		}
		if n == 0 {
			deliveryFailed = true
		}
		if n > 0 {
			sent[ev.Threshold] = true
			log.Printf("Notification sent: %s", notificationSentLine(ev))
		}
	}
	return sent, deliveryFailed
}

func notificationSentLine(ev notify.Event) string {
	line := fmt.Sprintf("%s %s | total=%d active=%d idle=%d",
		notificationSentPrefix(ev), notificationSentMessage(ev),
		ev.Stats.Total, ev.Stats.Active, ev.Stats.Idle)
	line += notificationSentMaxConnSuffix(ev)
	line += notificationSentThresholdSuffix(ev)
	return line
}

func notificationSentPrefix(ev notify.Event) string {
	if ev.Cluster == "" && ev.Database == "" && ev.Client == "" {
		return "pgwd:"
	}
	parts := make([]string, 0, 3)
	if ev.Cluster != "" {
		parts = append(parts, fmt.Sprintf("cluster=%s", ev.Cluster))
	}
	if ev.Database != "" {
		parts = append(parts, fmt.Sprintf("database=%s", ev.Database))
	}
	if ev.Client != "" {
		parts = append(parts, fmt.Sprintf("client=%s", ev.Client))
	}
	return fmt.Sprintf("pgwd [%s]:", strings.Join(parts, " "))
}

func notificationSentMessage(ev notify.Event) string {
	switch ev.Threshold {
	case "total":
		return fmt.Sprintf("Total connections %d >= %d", ev.Stats.Total, ev.ThresholdValue)
	case "active":
		return fmt.Sprintf("Active connections %d >= %d", ev.Stats.Active, ev.ThresholdValue)
	default:
		return ev.Message
	}
}

func notificationSentMaxConnSuffix(ev notify.Event) string {
	if ev.MaxConnections <= 0 {
		return ""
	}
	s := fmt.Sprintf(" max_connections=%d", ev.MaxConnections)
	if ev.MaxConnectionsIsOverride {
		s += " (test override)"
	}
	return s
}

func notificationSentThresholdSuffix(ev notify.Event) string {
	switch ev.Threshold {
	case "test":
		return " (delivery check)"
	case "connect_failure":
		return " (connection failed)"
	case "too_many_clients":
		return " (too many clients — DB saturated)"
	case "resolution":
		return " (returned to normal)"
	default:
		extra := ""
		if ev.Level != "" && ev.MaxConnections > 0 && ev.ThresholdValue > 0 &&
			(ev.Threshold == "total" || ev.Threshold == "active") {
			pct := ev.ThresholdValue * 100 / ev.MaxConnections
			extra = fmt.Sprintf(", %d%%, %s", pct, ev.Level)
		}
		return fmt.Sprintf(" (limit %s=%d%s)", ev.Threshold, ev.ThresholdValue, extra)
	}
}

// ApplyHysteresisFilter suppresses threshold alerts until the same state has been seen consecutively.
func ApplyHysteresisFilter(ctx context.Context, st store.MetricsStorer, cfg *config.Config, client, cluster, db, state string, events []notify.Event) []notify.Event {
	if st == nil || cfg.ConfirmAlert <= 1 || state == "ok" {
		return events
	}
	last, err := st.LastStates(ctx, client, cluster, db, cfg.ConfirmAlert-1)
	if err != nil {
		log.Printf("hysteresis LastStates: %v", err)
		return events
	}
	if len(last) >= cfg.ConfirmAlert-1 && checker.AllStringsEqual(last, state) {
		return events
	}
	var filtered []notify.Event
	for _, e := range events {
		if e.Threshold == "connect_failure" || e.Threshold == "too_many_clients" || e.Threshold == "long_query" {
			filtered = append(filtered, e)
		}
	}
	return filtered
}

func severityRank(state string) int {
	switch state {
	case "attention":
		return 1
	case "alert":
		return 2
	case "danger":
		return 3
	case "connect_failure":
		return 4
	default:
		return 0 // ok / empty
	}
}

func isConnectionThresholdEvent(threshold string) bool {
	switch threshold {
	case "total", "active", "idle", "stale":
		return true
	default:
		return false
	}
}

// ApplyFiringRepeatFilter suppresses connection-threshold alerts while the same
// severity persists. Escalation and de-escalation notify; repeat_while_firing restores v1.0 spam.
// Severity is derived from connection-threshold events only so long_query/connect_failure do not skew the latch.
func ApplyFiringRepeatFilter(cfg *config.Config, prevState string, events []notify.Event) []notify.Event {
	if cfg == nil || cfg.RepeatWhileFiring || len(events) == 0 {
		return events
	}
	if prevState == "" || prevState == "ok" {
		return events
	}
	var thrEv []notify.Event
	for _, e := range events {
		if isConnectionThresholdEvent(e.Threshold) {
			thrEv = append(thrEv, e)
		}
	}
	if len(thrEv) == 0 {
		return events
	}
	cur, _ := checker.StateAndThresholdFromEvents(thrEv)
	if severityRank(cur) != severityRank(prevState) {
		return events
	}
	var out []notify.Event
	for _, e := range events {
		if isConnectionThresholdEvent(e.Threshold) {
			continue
		}
		out = append(out, e)
	}
	return out
}

// ApplyLongQueryCooldownFilter drops long_query events within the cooldown window.
func ApplyLongQueryCooldownFilter(ctx context.Context, st store.MetricsStorer, cfg *config.Config, client, cluster, db string, events []notify.Event) []notify.Event {
	if cfg.LongQueryMinSeconds <= 0 || st == nil {
		return events
	}
	cd, ok := st.(store.AlertCooldownRecorder)
	if !ok {
		return events
	}
	var out []notify.Event
	for _, e := range events {
		if e.Threshold != "long_query" {
			out = append(out, e)
			continue
		}
		last, has, err := cd.LastLongQueryAlert(ctx, client, cluster, db)
		if err != nil {
			log.Printf("long_query cooldown read: %v", err)
			out = append(out, e)
			continue
		}
		if has && time.Since(last) < time.Duration(cfg.LongQueryCooldownSeconds)*time.Second {
			continue
		}
		out = append(out, e)
	}
	return out
}

// TrySendResolutionNotification sends a resolution event when state returns to ok.
// Returns true when delivery was attempted but all senders failed (-strict).
func TrySendResolutionNotification(ctx context.Context, st store.MetricsStorer, cfg *config.Config, senders []notify.Sender, res RunCheckResult, cluster, client, ns, db string) bool {
	if st == nil || cfg.ConfirmOk < 1 {
		return false
	}
	last, err := st.LastStates(ctx, client, cluster, db, cfg.ConfirmOk+1)
	if err != nil {
		log.Printf("resolution LastStates: %v", err)
		return false
	}
	if len(last) < cfg.ConfirmOk+1 {
		return false
	}
	for i := 0; i < cfg.ConfirmOk && i < len(last); i++ {
		if last[i] != "ok" {
			return false
		}
	}
	if last[cfg.ConfirmOk] == "ok" || last[cfg.ConfirmOk] == "" {
		return false
	}
	ev := notify.Event{
		Stats:          res.Stats,
		Threshold:      "resolution",
		ThresholdValue: 0,
		Message:        fmt.Sprintf("PostgreSQL connections returned to normal. total=%d active=%d idle=%d", res.Stats.Total, res.Stats.Active, res.Stats.Idle),
		Level:          "ok",
		MaxConnections: res.MaxConn,
		Cluster:        cluster,
		Client:         client,
		Namespace:      ns,
		Database:       db,
		DedupClass:     pagerDutyResolveClass(last[cfg.ConfirmOk]),
	}
	_, failed := SendEvents(ctx, senders, cfg, []notify.Event{ev})
	return failed
}

// CheckOutcome is returned by MakeRunFunc for -strict and process exit codes.
type CheckOutcome struct {
	DeliveryFailed bool
	QueryFailed    bool
}

func previousFiringState(ctx context.Context, st store.MetricsStorer, client, cluster, db, memPrev string) string {
	if st == nil {
		return memPrev
	}
	last, err := st.LastStates(ctx, client, cluster, db, 1)
	if err != nil || len(last) == 0 {
		return memPrev
	}
	return last[0]
}

// firstConfirmedTick is true on the first tick where confirm_alert is satisfied.
// Observed state is persisted every tick, so the firing latch must not treat
// unsent hysteresis ticks as an already-notified incident.
func firstConfirmedTick(ctx context.Context, st store.MetricsStorer, cfg *config.Config, client, cluster, db, state string) bool {
	if st == nil || cfg == nil || cfg.ConfirmAlert <= 1 || state == "" || state == "ok" {
		return false
	}
	hist, err := st.LastStates(ctx, client, cluster, db, cfg.ConfirmAlert)
	if err != nil {
		return false
	}
	if len(hist) < cfg.ConfirmAlert {
		return true
	}
	return hist[cfg.ConfirmAlert-1] != state
}

func pagerDutyResolveClass(prevState string) string {
	if prevState == "connect_failure" {
		return "connect"
	}
	return "connections"
}

func filterCheckEvents(ctx context.Context, st store.MetricsStorer, cfg *config.Config, client, cluster, db, memPrev string, events []notify.Event) (filtered []notify.Event, state, thr, nextMemPrev string) {
	// Persist observed severity, not the post-hysteresis send list. Otherwise
	// confirm_alert > 1 stores "ok" while the database is still unhealthy.
	state, thr = checker.StateAndThresholdFromEvents(events)
	events = ApplyHysteresisFilter(ctx, st, cfg, client, cluster, db, state, events)
	events = ApplyLongQueryCooldownFilter(ctx, st, cfg, client, cluster, db, events)
	prev := previousFiringState(ctx, st, client, cluster, db, memPrev)
	if firstConfirmedTick(ctx, st, cfg, client, cluster, db, state) {
		prev = ""
	}
	filtered = ApplyFiringRepeatFilter(cfg, prev, events)
	return filtered, state, thr, state
}

func persistCheckAndMaybeResolve(ctx context.Context, st store.MetricsStorer, cfg *config.Config, senders []notify.Sender, res RunCheckResult, cluster, client, ns, db, state, thr string, deliveryFailed bool) bool {
	if st == nil {
		return deliveryFailed
	}
	rec := store.Record{
		Client: client, Cluster: cluster, Namespace: ns, Database: db,
		Total: res.Stats.Total, Active: res.Stats.Active, Idle: res.Stats.Idle, Stale: res.StaleCountForStore,
		MaxConnections: res.MaxConn, State: state, Threshold: thr,
	}
	if err := st.Insert(ctx, rec); err != nil {
		log.Printf("store insert: %v", err)
		return deliveryFailed
	}
	if state == "ok" {
		if TrySendResolutionNotification(ctx, st, cfg, senders, res, cluster, client, ns, db) {
			return true
		}
	}
	return deliveryFailed
}

// MakeRunFunc returns the per-interval check closure for one target.
// memPrev holds the last firing state across ticks when no metrics store is configured;
// pass a stable pointer from the daemon loop (nil uses process-local storage for this closure only).
func MakeRunFunc(ctx context.Context, pool postgres.Querier, cfg *config.Config, senders []notify.Sender, st store.MetricsStorer, cluster, client, ns, db string, memPrev *string) func() CheckOutcome {
	var localPrev string
	if memPrev == nil {
		memPrev = &localPrev
	}
	return func() CheckOutcome {
		res, err := DoRunCheck(ctx, pool, cfg, cluster, client, ns, db)
		if err != nil {
			log.Printf("stats: %v", err)
			return CheckOutcome{QueryFailed: true}
		}
		if cfg.DryRun && cfg.LogLevel == "debug" {
			LogDryRunStats(cluster, client, db, res)
		}
		var state, thr string
		res.Events, state, thr, *memPrev = filterCheckEvents(ctx, st, cfg, client, cluster, db, *memPrev, res.Events)
		sent, deliveryFailed := SendEvents(ctx, senders, cfg, res.Events)
		if sent["long_query"] && st != nil {
			if cd, ok := st.(store.AlertCooldownRecorder); ok {
				if err := cd.SetLongQueryAlert(ctx, client, cluster, db, time.Now()); err != nil {
					log.Printf("long_query cooldown write: %v", err)
				}
			}
		}
		deliveryFailed = persistCheckAndMaybeResolve(ctx, st, cfg, senders, res, cluster, client, ns, db, state, thr, deliveryFailed)
		return CheckOutcome{DeliveryFailed: deliveryFailed}
	}
}

// LogDryRunStats logs connection counts when -dry-run and log-level=debug.
func LogDryRunStats(cluster, client, database string, res RunCheckResult) {
	parts := []string{client}
	if database != "" {
		parts = append(parts, database)
	}
	target := strings.Join(parts, "/")
	if cluster != "" {
		target = cluster + "/" + target
	}
	if res.MaxConn > 0 {
		log.Printf("[%s] total=%d active=%d idle=%d max_connections=%d", target, res.Stats.Total, res.Stats.Active, res.Stats.Idle, res.MaxConn)
	} else {
		log.Printf("[%s] total=%d active=%d idle=%d", target, res.Stats.Total, res.Stats.Active, res.Stats.Idle)
	}
}

// NotificationSentLine exposes the log line formatter for tests.
func NotificationSentLine(ev notify.Event) string {
	return notificationSentLine(ev)
}
