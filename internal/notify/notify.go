package notify

import (
	"context"

	"github.com/hrodrig/pgwd/internal/postgres"
)

// Event is sent to Slack and/or Loki when a threshold is exceeded.
type Event struct {
	Stats          postgres.ConnectionStats
	Threshold      string // e.g. "total", "active", "idle"
	ThresholdValue int
	Message        string
	// Level is the severity for 3-tier alerts: "attention", "alert", "danger". When set, Loki and Slack use it. When empty, derived from threshold.
	Level string
	// MaxConnections is the server max_connections (0 = unknown, e.g. connect_failure).
	MaxConnections int
	// MaxConnectionsIsOverride is true when MaxConnections came from -test-max-connections (test override), so total can exceed it.
	MaxConnectionsIsOverride bool
	// Optional context for Slack (health-check style): cluster, client (host/service/pod), namespace, database.
	Cluster   string
	Client    string
	Namespace string
	Database  string // database name from connection URL (e.g. for non-Kube runs)
	// DedupClass is the PagerDuty problem class to resolve ("connect" or "connections").
	// Empty means connections. Set on resolution so connect_failure incidents close.
	DedupClass string
}

// Sender can send an event to a destination (Slack, Loki).
type Sender interface {
	Send(ctx context.Context, ev Event) error
}
