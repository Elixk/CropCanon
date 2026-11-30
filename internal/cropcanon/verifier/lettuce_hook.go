// SPDX-License-Identifier: MIT
package verifier

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	DefaultLettuceTimeout   = 2 * time.Second
	DefaultLettuceThreshold = 0.75
)

// LettuceDetectConfig configures the optional external LettuceDetect HTTP hook.
// Disabled by default when Endpoint is empty.
type LettuceDetectConfig struct {
	Endpoint      string
	Timeout       time.Duration
	SpanThreshold float64
	HTTPClient    *http.Client
}

// LettuceSpan represents one span-level hallucination prediction from LettuceDetect.
type LettuceSpan struct {
	Start      int     `json:"start"`
	End        int     `json:"end"`
	Text       string  `json:"text"`
	Confidence float64 `json:"confidence"`
}

type lettuceDetectRequest struct {
	Question string   `json:"question"`
	Context  []string `json:"context"`
	Answer   string   `json:"answer"`
}

type lettuceDetectResponse struct {
	Spans []LettuceSpan `json:"spans"`
}

// LettuceDetectClient invokes an optional LettuceDetect HTTP microservice and
// fails open cleanly if the service is disabled, unreachable, or returns an error.
type LettuceDetectClient struct {
	endpoint   string
	threshold  float64
	httpClient *http.Client
}

// NewLettuceDetectClient constructs a LettuceDetectClient. When cfg.Endpoint is
// blank, Enabled() is false and Check() is a zero-cost no-op.
func NewLettuceDetectClient(cfg LettuceDetectConfig) *LettuceDetectClient {
	ep := strings.TrimSpace(cfg.Endpoint)
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultLettuceTimeout
	}
	thresh := cfg.SpanThreshold
	if thresh <= 0 {
		thresh = DefaultLettuceThreshold
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: timeout}
	}
	return &LettuceDetectClient{
		endpoint:   ep,
		threshold:  thresh,
		httpClient: hc,
	}
}

// Enabled reports whether an external LettuceDetect endpoint is configured.
func (c *LettuceDetectClient) Enabled() bool {
	return c != nil && c.endpoint != ""
}

// Threshold returns the minimum span confidence treated as a hallucination conflict.
func (c *LettuceDetectClient) Threshold() float64 {
	if c == nil || c.threshold <= 0 {
		return DefaultLettuceThreshold
	}
	return c.threshold
}

// Check queries the configured LettuceDetect HTTP endpoint and returns any
// spans whose hallucination confidence >= Threshold(). Callers treat returned
// errors as fail-open warnings rather than hard pipeline failures.
func (c *LettuceDetectClient) Check(
	ctx context.Context,
	question string,
	contexts []string,
	answer string,
) ([]LettuceSpan, error) {
	if !c.Enabled() {
		return nil, nil
	}

	payload, err := json.Marshal(lettuceDetectRequest{
		Question: question,
		Context:  contexts,
		Answer:   answer,
	})
	if err != nil {
		return nil, fmt.Errorf("marshal lettucedetect payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("create lettucedetect request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("lettucedetect request failed: %w", err)
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if readErr != nil {
		return nil, fmt.Errorf("read lettucedetect response: %w", readErr)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("lettucedetect status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed lettuceDetectResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode lettucedetect response: %w", err)
	}

	var flagged []LettuceSpan
	for _, sp := range parsed.Spans {
		if sp.Confidence >= c.Threshold() {
			flagged = append(flagged, sp)
		}
	}
	return flagged, nil
}
