package utils

import (
	"net/http"
	"testing"
)

func TestApplyCustomHeaders_SkipReserved(t *testing.T) {
	req, _ := http.NewRequest("GET", "https://example.com", nil)
	req.Header.Set("Authorization", "Bearer original")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", "google-original")
	req.Header.Set("X-OpenCode-Token", "opencode-original")
	req.Header.Set("x-opencode-session", "sess-original")

	ApplyCustomHeaders(req, map[string]string{
		"Authorization":      "Bearer injected",
		"Content-Type":       "text/plain",
		"x-goog-api-key":     "google-injected",
		"X-OpenCode-Token":   "opencode-injected",
		"X-OpenCode-Session": "sess-injected",
		"X-Trace-Id":         "trace-123",
		"X-Route":            "edge",
		"":                   "empty-key-should-be-skipped",
	})

	if got := req.Header.Get("Authorization"); got != "Bearer original" {
		t.Fatalf("authorization overwritten: %q", got)
	}
	if got := req.Header.Get("Content-Type"); got != "application/json" {
		t.Fatalf("content-type overwritten: %q", got)
	}
	if got := req.Header.Get("x-goog-api-key"); got != "google-original" {
		t.Fatalf("x-goog-api-key overwritten: %q", got)
	}
	if got := req.Header.Get("X-OpenCode-Token"); got != "opencode-original" {
		t.Fatalf("X-OpenCode-Token overwritten: %q", got)
	}
	if got := req.Header.Get("x-opencode-session"); got != "sess-original" {
		t.Fatalf("x-opencode-session overwritten: %q", got)
	}
	if got := req.Header.Get("X-Trace-Id"); got != "trace-123" {
		t.Fatalf("X-Trace-Id not injected: %q", got)
	}
	if got := req.Header.Get("X-Route"); got != "edge" {
		t.Fatalf("X-Route not injected: %q", got)
	}
}

func TestApplyCustomHeaders_NilSafe(t *testing.T) {
	ApplyCustomHeaders(nil, map[string]string{"x": "y"})
	req, _ := http.NewRequest("GET", "https://example.com", nil)
	ApplyCustomHeaders(req, nil)
	if len(req.Header) != 0 {
		t.Fatalf("unexpected headers added: %+v", req.Header)
	}
}
