package wb

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestRetryHelpers(t *testing.T) {
	for _, st := range []int{429, 500, 502, 503, 504} {
		if !IsRetryableHTTPStatus(st) {
			t.Errorf("expected status %d to be retryable", st)
		}
	}
	for _, st := range []int{200, 201, 400, 401, 403, 404} {
		if IsRetryableHTTPStatus(st) {
			t.Errorf("expected status %d to NOT be retryable", st)
		}
	}

	ctx := context.Background()
	if !IsRetryableNetworkError(ctx, io.EOF) {
		t.Error("expected EOF to be retryable")
	}
	if !IsRetryableNetworkError(ctx, errors.New("read: connection reset by peer")) {
		t.Error("expected connection reset to be retryable")
	}
	if IsRetryableNetworkError(ctx, nil) {
		t.Error("expected nil error to NOT be retryable")
	}

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if IsRetryableNetworkError(canceledCtx, io.EOF) {
		t.Error("expected canceled context to NOT be retryable")
	}

	if d := ParseRetryAfterDuration("5"); d != 5*time.Second {
		t.Errorf("unexpected retry after: %v", d)
	}
	if d := ParseRetryAfterDuration("100"); d != 10*time.Second {
		t.Errorf("expected capped retry after: %v", d)
	}
	if d := ParseRetryAfterDuration(""); d != 0 {
		t.Errorf("expected 0 for empty header: %v", d)
	}
}

func TestDoFetchJSONRetry(t *testing.T) {
	var attempts int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&attempts, 1)
		if n < 3 {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":"bad gateway"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	res, err := doFetchJSON(ctx, http.MethodGet, server.URL, nil, nil, 2*time.Second)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Status != http.StatusOK {
		t.Fatalf("expected status 200, got %d", res.Status)
	}
	if atomic.LoadInt32(&attempts) != 3 {
		t.Fatalf("expected 3 attempts, got %d", atomic.LoadInt32(&attempts))
	}
}
