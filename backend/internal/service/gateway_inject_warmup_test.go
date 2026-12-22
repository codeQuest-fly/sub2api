package service

import (
	"net/http"
	"testing"
	"time"
)

func TestInjectPoolWarmingDetection(t *testing.T) {
	t.Parallel()
	for _, body := range []string{
		`{"error":{"code":"pool_warming","message":"no pool slot is ready; a worker is starting"}}`,
		`{"error":{"message":"POOL_WARMING"}}`,
	} {
		if !isInjectPoolWarmingResponse([]byte(body)) {
			t.Fatalf("expected pool warming body to match: %s", body)
		}
	}
	for _, body := range []string{
		`{"error":{"code":"pool_saturated"}}`,
		`{"error":{"message":"upstream unavailable"}}`,
	} {
		if isInjectPoolWarmingResponse([]byte(body)) {
			t.Fatalf("unexpected pool warming match: %s", body)
		}
	}
}

func TestInjectWarmupRetryDelay(t *testing.T) {
	t.Parallel()
	headers := http.Header{}
	if got := injectWarmupRetryDelay(headers); got != injectWarmupDefaultWait {
		t.Fatalf("default delay = %v", got)
	}
	headers.Set("Retry-After", "3")
	if got := injectWarmupRetryDelay(headers); got != 3*time.Second {
		t.Fatalf("retry-after delay = %v", got)
	}
	headers.Set("Retry-After", "999")
	if got := injectWarmupRetryDelay(headers); got != 10*time.Second {
		t.Fatalf("capped delay = %v", got)
	}
	headers.Set("Retry-After", "bad")
	if got := injectWarmupRetryDelay(headers); got != injectWarmupDefaultWait {
		t.Fatalf("invalid delay = %v", got)
	}
}
