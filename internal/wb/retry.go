package wb

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultMaxRetries     = 3
	DefaultInitialBackoff = 400 * time.Millisecond
	DefaultMaxBackoff     = 2500 * time.Millisecond
)

// IsRetryableHTTPStatus returns true for temporary server errors and rate limits.
func IsRetryableHTTPStatus(status int) bool {
	return status == 429 || status == 500 || status == 502 || status == 503 || status == 504
}

// IsRetryableNetworkError returns true for transient connection drops, EOF, and timeouts.
func IsRetryableNetworkError(ctx context.Context, err error) bool {
	if err == nil || (ctx != nil && ctx.Err() != nil) {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	// A fired deadline means this attempt already used its whole budget.
	// Retrying turns a single 180s timeout into ~9 minutes of dead air, which
	// is worse than surfacing the timeout to the caller.
	if errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	errStr := strings.ToLower(err.Error())
	return strings.Contains(errStr, "connection reset") ||
		strings.Contains(errStr, "connection refused") ||
		strings.Contains(errStr, "broken pipe") ||
		strings.Contains(errStr, "tls handshake timeout") ||
		strings.Contains(errStr, "temporary failure") ||
		strings.Contains(errStr, "timeout")
}

// ParseRetryAfterDuration parses a Retry-After HTTP header value. Both RFC 7231
// forms are accepted (delta-seconds and HTTP-date) so a date-form header no longer
// silently degrades to the fixed backoff. The result stays capped at 10s: the cap
// is a deliberate UI-responsiveness choice, not a protocol limit.
func ParseRetryAfterDuration(raw string) time.Duration {
	if raw == "" {
		return 0
	}
	const capDelay = 10 * time.Second
	if sec, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && sec > 0 {
		d := time.Duration(sec) * time.Second
		if d > capDelay {
			d = capDelay
		}
		return d
	}
	// RFC 7231 also allows an HTTP-date form; ignoring it silently downgraded
	// 429 responses to the fixed backoff schedule.
	if ts, err := http.ParseTime(strings.TrimSpace(raw)); err == nil {
		if d := time.Until(ts); d > 0 {
			if d > capDelay {
				return capDelay
			}
			return d
		}
	}
	return 0
}

// RetryBackoff returns exponential backoff delay based on attempt index.
func RetryBackoff(attempt int) time.Duration {
	switch attempt {
	case 0:
		return DefaultInitialBackoff
	case 1:
		return 1200 * time.Millisecond
	default:
		return DefaultMaxBackoff
	}
}

// formatTimeout renders a request budget for humans ("180s", "800ms", "2m30s").
func formatTimeout(d time.Duration) string {
	switch {
	case d <= 0:
		return "0s"
	case d < time.Second:
		return fmt.Sprintf("%dms", d.Milliseconds())
	case d < time.Minute:
		return fmt.Sprintf("%.1fs", d.Seconds())
	default:
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
}

// timeoutError reports which phase ran out of budget, instead of leaking
// "context deadline exceeded" to the UI.
func timeoutError(budget time.Duration, phase string) error {
	return fmt.Errorf("请求超时 (%s)：%s未完成", formatTimeout(budget), phase)
}
