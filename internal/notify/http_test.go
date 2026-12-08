package notify

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestApplyRetryConfig_normalizes(t *testing.T) {
	t.Cleanup(func() { ApplyRetryConfig(DefaultRetryConfig) })

	ApplyRetryConfig(RetryConfig{MaxAttempts: 0, InitialBackoff: 0, MaxBackoff: 0})
	if notifyRetry.MaxAttempts != 1 {
		t.Fatalf("MaxAttempts=%d", notifyRetry.MaxAttempts)
	}
	if notifyRetry.InitialBackoff != time.Second {
		t.Fatalf("InitialBackoff=%v", notifyRetry.InitialBackoff)
	}
	if notifyRetry.MaxBackoff != 10*time.Second {
		t.Fatalf("MaxBackoff=%v", notifyRetry.MaxBackoff)
	}
}

func TestPostJSONWithRetry_retries5xx(t *testing.T) {
	t.Cleanup(func() { ApplyRetryConfig(DefaultRetryConfig) })
	ApplyRetryConfig(RetryConfig{MaxAttempts: 3, InitialBackoff: time.Millisecond, MaxBackoff: 5 * time.Millisecond})

	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if hits < 3 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	if err := postJSONWithRetry(context.Background(), srv.URL, []byte(`{}`), nil); err != nil {
		t.Fatal(err)
	}
	if hits != 3 {
		t.Fatalf("hits=%d want 3", hits)
	}
}

func TestPostJSONWithRetry_noRetry4xx(t *testing.T) {
	t.Cleanup(func() { ApplyRetryConfig(DefaultRetryConfig) })
	ApplyRetryConfig(RetryConfig{MaxAttempts: 3, InitialBackoff: time.Millisecond, MaxBackoff: 5 * time.Millisecond})

	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(srv.Close)

	if err := postJSONWithRetry(context.Background(), srv.URL, []byte(`{}`), nil); err == nil {
		t.Fatal("expected error")
	}
	if hits != 1 {
		t.Fatalf("hits=%d want 1", hits)
	}
}

func TestPostJSONWithRetry_setHeaders(t *testing.T) {
	t.Cleanup(func() { ApplyRetryConfig(DefaultRetryConfig) })

	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	err := postJSONWithRetry(context.Background(), srv.URL, []byte(`{}`), func(req *http.Request) {
		req.Header.Set("Authorization", "Bearer token")
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer token" {
		t.Fatalf("Authorization=%q", gotAuth)
	}
}

func TestPostJSONWithRetry_contextCancelDuringBackoff(t *testing.T) {
	t.Cleanup(func() { ApplyRetryConfig(DefaultRetryConfig) })
	ApplyRetryConfig(RetryConfig{MaxAttempts: 3, InitialBackoff: 500 * time.Millisecond, MaxBackoff: time.Second})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()

	err := postJSONWithRetry(ctx, srv.URL, []byte(`{}`), nil)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "500") {
		t.Fatalf("err=%v", err)
	}
}

func TestPostJSONWithRetryClient_redactsURLOnDialError(t *testing.T) {
	t.Cleanup(func() { ApplyRetryConfig(DefaultRetryConfig) })
	ApplyRetryConfig(RetryConfig{MaxAttempts: 1, InitialBackoff: time.Millisecond, MaxBackoff: time.Millisecond})

	cli := &http.Client{Timeout: 200 * time.Millisecond}
	secretURL := "http://127.0.0.1:1/services/T00/B00/super-secret"
	err := postJSONWithRetryClient(context.Background(), cli, secretURL, []byte(`{}`), nil)
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	if strings.Contains(msg, "super-secret") || strings.Contains(msg, "/services/") {
		t.Fatalf("leaked webhook path in error: %q", msg)
	}
}

func TestPostJSONWithRetry_redactsCreateRequestParseError(t *testing.T) {
	t.Cleanup(func() { ApplyRetryConfig(DefaultRetryConfig) })
	ApplyRetryConfig(RetryConfig{MaxAttempts: 1, InitialBackoff: time.Millisecond, MaxBackoff: time.Millisecond})

	// Control characters make url.Parse fail; path must not appear in the wrapped error (#79).
	bad := "http://hooks.example.com/services/T00/B00/canary-token\x00"
	err := postJSONWithRetry(context.Background(), bad, []byte(`{}`), nil)
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	if strings.Contains(msg, "canary-token") || strings.Contains(msg, "/services/") {
		t.Fatalf("leaked webhook path in create-request error: %q", msg)
	}
}

func TestPostJSONWithRetry_deniesRedirectsAndDoesNotReplayAuth(t *testing.T) {
	t.Cleanup(func() { ApplyRetryConfig(DefaultRetryConfig) })
	ApplyRetryConfig(RetryConfig{MaxAttempts: 1, InitialBackoff: time.Millisecond, MaxBackoff: time.Millisecond})

	var secondHits int
	var secondAuth string
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secondHits++
		secondAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(second.Close)

	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, second.URL+"/sink", http.StatusFound)
	}))
	t.Cleanup(first.Close)

	err := postJSONWithRetry(context.Background(), first.URL, []byte(`{}`), func(req *http.Request) {
		req.Header.Set("Authorization", "Bearer canary-hmac-or-token")
	})
	if err == nil {
		t.Fatal("expected redirect error")
	}
	if secondHits != 0 {
		t.Fatalf("redirect target was hit %d times (auth replay risk)", secondHits)
	}
	if secondAuth != "" {
		t.Fatalf("redirect target saw Authorization=%q", secondAuth)
	}
	if !strings.Contains(err.Error(), "redirect") && !errors.Is(err, errNotifierRedirect) {
		// Redacted wrap should still mention redirect policy via errors.Is chain or message.
		msg := err.Error()
		if !strings.Contains(msg, "redirect") {
			t.Fatalf("err=%v", err)
		}
	}
}

func TestPostJSONWithRetry_retries429ThenOK(t *testing.T) {
	t.Cleanup(func() { ApplyRetryConfig(DefaultRetryConfig) })
	ApplyRetryConfig(RetryConfig{MaxAttempts: 3, InitialBackoff: time.Millisecond, MaxBackoff: 5 * time.Millisecond})

	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if hits == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	if err := postJSONWithRetry(context.Background(), srv.URL, []byte(`{}`), nil); err != nil {
		t.Fatal(err)
	}
	if hits != 2 {
		t.Fatalf("hits=%d want 2", hits)
	}
}

func TestDrainNotifyResponse_capsRead(t *testing.T) {
	huge := strings.NewReader(strings.Repeat("x", maxResponseDrainBytes+4096))
	counting := &countReader{r: huge}
	drainNotifyResponse(counting)
	if counting.n > maxResponseDrainBytes {
		t.Fatalf("drained %d bytes, cap %d", counting.n, maxResponseDrainBytes)
	}
}

type countReader struct {
	r io.Reader
	n int64
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}
