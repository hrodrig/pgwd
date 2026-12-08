package httpsrv

import (
	"strings"
	"testing"

	"github.com/hrodrig/pgwd/internal/config"
)

func TestIsLoopbackListen(t *testing.T) {
	tests := []struct {
		addr string
		want bool
	}{
		{":8080", false},
		{"0.0.0.0:8080", false},
		{"127.0.0.1:8080", true},
		{"[::1]:8080", true},
		{"localhost:9090", true},
		{"localhost", true},
		{"", false},
		{"not-an-ip", false},
	}
	for _, tt := range tests {
		if got := IsLoopbackListen(tt.addr); got != tt.want {
			t.Errorf("IsLoopbackListen(%q) = %v, want %v", tt.addr, got, tt.want)
		}
	}
}

func TestInsecureAnonymousMetricsBind(t *testing.T) {
	if InsecureAnonymousMetricsBind(nil) {
		t.Fatal("nil cfg")
	}
	if InsecureAnonymousMetricsBind(&config.Config{}) {
		t.Fatal("empty listen")
	}
	if !InsecureAnonymousMetricsBind(&config.Config{HTTPListen: ":8080"}) {
		t.Fatal("want insecure for :8080 without auth")
	}
	if InsecureAnonymousMetricsBind(&config.Config{HTTPListen: "127.0.0.1:8080"}) {
		t.Fatal("loopback is secure")
	}
	if InsecureAnonymousMetricsBind(&config.Config{HTTPListen: ":8080", HTTPMetricsToken: "t"}) {
		t.Fatal("token set is secure")
	}
	if InsecureAnonymousMetricsBind(&config.Config{HTTPListen: ":8080", HTTPMetricsBasicUser: "u", HTTPMetricsBasicPassword: "p"}) {
		t.Fatal("basic auth set is secure")
	}
}

func TestValidateMetricsBind(t *testing.T) {
	if err := ValidateMetricsBind(&config.Config{HTTPListen: "127.0.0.1:8080"}); err != nil {
		t.Fatalf("loopback: %v", err)
	}
	if err := ValidateMetricsBind(&config.Config{HTTPListen: ":8080", HTTPMetricsToken: "t"}); err != nil {
		t.Fatalf("token: %v", err)
	}
	err := ValidateMetricsBind(&config.Config{HTTPListen: ":8080"})
	if err == nil {
		t.Fatal("want error for anonymous non-loopback")
	}
	if !strings.Contains(err.Error(), "anonymous /metrics") {
		t.Fatalf("got %v", err)
	}
}
