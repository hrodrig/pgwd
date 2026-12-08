package notify

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// RetryConfig controls transient HTTP notify retries (5xx, 429, and network errors).
type RetryConfig struct {
	MaxAttempts    int
	InitialBackoff time.Duration
	MaxBackoff     time.Duration
}

// DefaultRetryConfig matches plan-0.7.x defaults.
var DefaultRetryConfig = RetryConfig{
	MaxAttempts:    3,
	InitialBackoff: time.Second,
	MaxBackoff:     10 * time.Second,
}

// maxResponseDrainBytes caps how much of an error/success body we discard (#90).
const maxResponseDrainBytes = 64 << 10

// errNotifierRedirect is returned when a notifier HTTP client would follow a redirect (#79).
var errNotifierRedirect = errors.New("notifier HTTP redirects are disabled")

var (
	notifyRetry   = DefaultRetryConfig
	notifyHTTPCli = newNotifierHTTPClient(30 * time.Second)
)

func newNotifierHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:       timeout,
		CheckRedirect: denyNotifierRedirect,
	}
}

func denyNotifierRedirect(_ *http.Request, _ []*http.Request) error {
	return errNotifierRedirect
}

// withNotifierRedirectPolicy returns client with redirects denied when CheckRedirect is unset (#79).
func withNotifierRedirectPolicy(client *http.Client) *http.Client {
	if client == nil {
		return notifyHTTPCli
	}
	if client.CheckRedirect != nil {
		return client
	}
	c := *client
	c.CheckRedirect = denyNotifierRedirect
	return &c
}

// ApplyRetryConfig sets package-level retry behavior for outbound notifier HTTP.
func ApplyRetryConfig(cfg RetryConfig) {
	if cfg.MaxAttempts < 1 {
		cfg.MaxAttempts = 1
	}
	if cfg.InitialBackoff <= 0 {
		cfg.InitialBackoff = time.Second
	}
	if cfg.MaxBackoff <= 0 {
		cfg.MaxBackoff = 10 * time.Second
	}
	notifyRetry = cfg
}

func postJSONWithRetry(ctx context.Context, url string, body []byte, setHeaders func(*http.Request)) error {
	return postJSONWithRetryClient(ctx, notifyHTTPCli, url, body, setHeaders)
}

func postJSONWithRetryClient(ctx context.Context, client *http.Client, url string, body []byte, setHeaders func(*http.Request)) error {
	client = withNotifierRedirectPolicy(client)
	var lastErr error
	backoff := notifyRetry.InitialBackoff

	for attempt := 1; attempt <= notifyRetry.MaxAttempts; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
		if err != nil {
			return fmt.Errorf("create request: %w", RedactNetError(err))
		}
		req.Header.Set("Content-Type", "application/json")
		if setHeaders != nil {
			setHeaders(req)
		}

		resp, err := client.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("send request: %w", RedactNetError(err))
		} else {
			drainNotifyResponse(resp.Body)
			resp.Body.Close()
			if resp.StatusCode < 300 {
				return nil
			}
			if !retryableNotifyStatus(resp.StatusCode) {
				return fmt.Errorf("HTTP status %d", resp.StatusCode)
			}
			lastErr = fmt.Errorf("HTTP status %d", resp.StatusCode)
		}

		if attempt == notifyRetry.MaxAttempts {
			break
		}
		if !sleepCtx(ctx, backoff) {
			return lastErr
		}
		if backoff < notifyRetry.MaxBackoff {
			backoff *= 2
			if backoff > notifyRetry.MaxBackoff {
				backoff = notifyRetry.MaxBackoff
			}
		}
	}
	return lastErr
}

func retryableNotifyStatus(code int) bool {
	return code >= 500 || code == http.StatusTooManyRequests
}

func drainNotifyResponse(body io.Reader) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, maxResponseDrainBytes))
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return true
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
