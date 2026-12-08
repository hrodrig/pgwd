package httpsrv

import (
	"fmt"
	"net"
	"strings"

	"github.com/hrodrig/pgwd/internal/config"
)

// IsLoopbackListen reports whether addr binds only to loopback (127.0.0.1, ::1, localhost).
// Empty host (":8080") means all interfaces and returns false.
func IsLoopbackListen(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		// Allow host-only or bare port forms used in tests.
		if strings.HasPrefix(addr, ":") {
			return false
		}
		host = addr
	}
	host = strings.Trim(host, "[]")
	if host == "" {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// InsecureAnonymousMetricsBind is true when /metrics would be anonymous on a non-loopback listen address.
func InsecureAnonymousMetricsBind(cfg *config.Config) bool {
	if cfg == nil || cfg.HTTPListen == "" {
		return false
	}
	if metricsAuthConfigured(cfg) {
		return false
	}
	return !IsLoopbackListen(cfg.HTTPListen)
}

// WarnInsecureMetricsBind is an alias kept for older call sites/tests; prefer InsecureAnonymousMetricsBind.
func WarnInsecureMetricsBind(cfg *config.Config) bool {
	return InsecureAnonymousMetricsBind(cfg)
}

// ValidateMetricsBind refuses anonymous /metrics on non-loopback binds (#89).
func ValidateMetricsBind(cfg *config.Config) error {
	if !InsecureAnonymousMetricsBind(cfg) {
		return nil
	}
	return fmt.Errorf("http.listen %q exposes anonymous /metrics on a non-loopback address; set http.metrics_token or http.metrics_basic_* or bind 127.0.0.1", cfg.HTTPListen)
}
