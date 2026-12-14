// SPDX-License-Identifier: MIT
package ocrreview

import (
	"bytes"
	"context"
	"crypto/md5"
	"errors"
	"fmt"
	"github.com/stretchr/testify/require"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixtureStore(t *testing.T) *store {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.Chmod(dir, 0700))
	exe, err := os.Executable()
	require.NoError(t, err)
	t.Setenv("CROPCANON_OCR_REVIEW_DIR", dir)
	t.Setenv("CROPCANON_OCR_COMMAND", exe)
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("x", 32))
	s := configured()
	require.NotNil(t, s)
	return s
}

func TestOCRReviewLifecycle(t *testing.T) {
	s := fixtureStore(t)
	ctx := context.Background()
	src := Source{Tenant: 11, KB: "kb", Document: "doc", Path: "resource://sample", Hash: "one"}
	pending, err := s.review(ctx, src, Request{Page: 1})
	require.NoError(t, err)
	require.Equal(t, "pending", pending.Status)
	s.recognize = func(context.Context, Source, int) (string, error) { return "", errors.New("private stderr") }
	failed, err := s.review(ctx, src, Request{1, "recognize", pending.Revision})
	require.NoError(t, err)
	require.Equal(t, "failed", failed.Status)
	require.NotContains(t, failed.Message, "private")
	_, err = s.review(ctx, src, Request{1, "retry", pending.Revision})
	require.ErrorIs(t, err, ErrStale)
	s.recognize = func(context.Context, Source, int) (string, error) { return "甘蔗检测记录", nil }
	ready, err := s.review(ctx, src, Request{1, "retry", failed.Revision})
	require.NoError(t, err)
	require.Equal(t, "ready", ready.Status)
	require.Empty(t, ready.Message)
	confirmed, err := Review(ctx, src, Request{1, "confirm", ready.Revision})
	require.NoError(t, err)
	require.Equal(t, "confirmed", confirmed.Status)
	require.Equal(t, "甘蔗检测记录", confirmed.Text)
	_, err = Review(ctx, src, Request{1, "confirm", ready.Revision})
	require.ErrorIs(t, err, ErrStale)
	raw, err := os.ReadFile(filepath.Join(s.dir, keyFor(src, 1)+".enc"))
	require.NoError(t, err)
	require.False(t, bytes.Contains(raw, []byte(confirmed.Text)))
	other := src
	other.Tenant++
	_, err = Review(ctx, other, Request{1, "confirm", ready.Revision})
	require.ErrorIs(t, err, ErrStale)
	src.Hash = "two"
	_, err = Review(ctx, src, Request{1, "recognize", pending.Revision})
	require.ErrorIs(t, err, ErrStale)
	t.Setenv("SYSTEM_AES_KEY", "")
	page, err := Review(ctx, src, Request{Page: 1})
	require.NoError(t, err)
	require.Equal(t, "unavailable", page.Status)
}

func TestOCRReviewConcurrent(t *testing.T) {
	s := fixtureStore(t)
	ctx := context.Background()
	src := Source{Document: "parallel"}
	entered, resume := make(chan struct{}), make(chan struct{})
	s.recognize = func(context.Context, Source, int) (string, error) { close(entered); <-resume; return "sample", nil }
	req := Request{1, "recognize", keyFor(src, 1)}
	done := make(chan error, 1)
	go func() { _, err := s.review(ctx, src, req); done <- err }()
	<-entered
	_, err := s.review(ctx, src, req)
	require.ErrorIs(t, err, ErrBusy)
	page, err := s.review(ctx, src, Request{Page: 1})
	require.NoError(t, err)
	require.Equal(t, "processing", page.Status)
	close(resume)
	require.NoError(t, <-done)
}

func TestOCRInputLimits(t *testing.T) {
	const sample = "%PDF-1.6 test fixture"
	src := Source{Size: int64(len(sample)), Hash: fmt.Sprintf("%x", md5.Sum([]byte(sample))), Open: func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(sample)), nil }}
	data, err := original(context.Background(), src)
	require.NoError(t, err)
	require.Equal(t, sample, string(data))
	src.Size--
	_, err = original(context.Background(), src)
	require.Error(t, err)
	src.Size++
	src.Hash = strings.Repeat("0", 32)
	_, err = original(context.Background(), src)
	require.Error(t, err)
	var b limitedOutput
	_, err = b.Write(make([]byte, maxOutput+1))
	require.Error(t, err)
	require.False(t, Request{Page: 10001}.Valid())
	require.False(t, Request{Page: 0}.Valid())
}
