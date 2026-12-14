// SPDX-License-Identifier: MIT
package ocrreview

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

const RelayID = "cropcanon-mac2-hy4"

// The app sees only a local socket and a relay token. The provider key
// and SSH identity are never made available to the app.
func RelayPage(ctx context.Context, image []byte) (string, error) {
	token, err := os.ReadFile("/run/cropcanon-hy4/token")
	if err != nil || len(token) != 64 {
		return "", ErrAssistFailed
	}
	client := &http.Client{
		Timeout:       55 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", "/run/cropcanon-hy4/relay.sock")
		}},
	}
	return postPage(ctx, client, string(token), image)
}

func postPage(ctx context.Context, client *http.Client, token string, image []byte) (string, error) {
	if len(image) > 4<<20 || !bytes.HasPrefix(image, []byte{0xff, 0xd8}) {
		return "", ErrAssistFailed
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://relay/ocr", bytes.NewReader(image))
	if err != nil {
		return "", ErrAssistFailed
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "image/jpeg")
	resp, err := client.Do(req)
	if err != nil {
		return "", ErrAssistFailed
	}
	defer resp.Body.Close()
	var result struct{ Text string }
	body, err := io.ReadAll(io.LimitReader(resp.Body, 128<<10))
	if err != nil || resp.StatusCode != http.StatusOK || json.Unmarshal(body, &result) != nil || strings.TrimSpace(result.Text) == "" {
		return "", ErrAssistFailed
	}
	return result.Text, nil
}
