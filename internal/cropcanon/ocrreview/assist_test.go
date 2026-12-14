// SPDX-License-Identifier: MIT
package ocrreview

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestHY4ManualReview(t *testing.T) {
	s := fixtureStore(t)
	const pdf = "%PDF-1.7 page"
	content := pdf
	src := Source{Tenant: 11, KB: "kb", Document: "paper", Size: int64(len(pdf)), Hash: fmt.Sprintf("%x", sha256.Sum256([]byte(pdf))), Path: "resource://paper",
		Open: func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(content)), nil }}
	key := keyFor(src, 2)
	original := Page{Page: 2, Status: "ready", Text: "本地 OCR", Revision: "first"}
	require.NoError(t, s.save(key, original))
	calls := 0
	src.Assist = func(_ context.Context, id string, data []byte, page int) (string, error) {
		calls++
		require.Equal(t, "registered", id)
		require.Equal(t, pdf, string(data))
		require.Equal(t, 2, page)
		if calls == 1 {
			return "", errors.New("provider error")
		}
		return "视觉文字", nil
	}
	t.Setenv("CROPCANON_HY4_MODEL_ID", "registered")
	t.Setenv("CROPCANON_HY4_DAILY_LIMIT", "2")
	t.Setenv("CROPCANON_HY4_PAGE_KEYS", "")
	req := Request{2, "assist", "first"}
	_, err := Review(t.Context(), src, req)
	require.ErrorIs(t, err, ErrAssistDenied)
	t.Setenv("CROPCANON_HY4_PAGE_KEYS", key)
	other := src
	other.Tenant++
	_, limit := assistPolicy(other, original)
	require.Zero(t, limit)
	other = src
	other.Hash = "changed"
	_, limit = assistPolicy(other, original)
	require.Zero(t, limit)
	ready, err := Review(t.Context(), src, Request{Page: 2})
	require.NoError(t, err)
	require.True(t, ready.CanAssist)
	content = "%PDF-1.7 edit"
	_, err = Review(t.Context(), src, req)
	require.ErrorIs(t, err, ErrAssistFailed)
	content = pdf
	require.Zero(t, calls)
	_, err = Review(t.Context(), src, req)
	require.ErrorIs(t, err, ErrAssistFailed)
	stored, err := s.read(key, 2)
	require.NoError(t, err)
	require.Equal(t, original, stored)
	got, err := Review(t.Context(), src, req)
	require.NoError(t, err)
	require.Equal(t, "视觉文字", got.Comparison)
	require.Equal(t, original.Text, got.Text)
	require.False(t, got.CanAssist)
	_, err = Review(t.Context(), src, req)
	require.ErrorIs(t, err, ErrStale)
	again, err := Review(t.Context(), src, Request{Page: 2})
	require.NoError(t, err)
	require.Equal(t, got, again)
	_, err = Review(t.Context(), src, Request{2, "assist", got.Revision})
	require.ErrorIs(t, err, ErrAssistDenied)
	require.Equal(t, 2, calls)
	require.ErrorIs(t, s.reserveAssist(2, time.Now()), ErrAssistLimit)
}

func TestHY4ConcurrentBudgetAndMidnight(t *testing.T) {
	s := fixtureStore(t)
	now := time.Date(2026, 12, 12, 15, 59, 59, 0, time.UTC)
	var count atomic.Int32
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			err := s.reserveAssist(3, now)
			if err == nil {
				count.Add(1)
			} else if !errors.Is(err, ErrAssistLimit) {
				t.Errorf("reservation: %v", err)
			}
		})
	}
	wg.Wait()
	require.EqualValues(t, 3, count.Load())
	require.ErrorIs(t, (&store{dir: s.dir}).reserveAssist(3, now), ErrAssistLimit)
	require.NoError(t, s.reserveAssist(3, now.Add(time.Second)))
}
