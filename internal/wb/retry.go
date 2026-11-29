package wb

import (
	"context"
	"errors"
	"io"
	"net"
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

// ParseRetryAfterDuration parses a Retry-After HTTP header value in seconds, capped at 10s.
func ParseRetryAfterDuration(raw string) time.Duration {
	if raw == "" {
		return 0
	}
	if sec, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && sec > 0 {
		if sec > 10 {
			sec = 10
		}
		return time.Duration(sec) * time.Second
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
