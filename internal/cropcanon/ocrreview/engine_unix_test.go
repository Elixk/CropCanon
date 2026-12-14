//go:build unix

// SPDX-License-Identifier: MIT
package ocrreview

import (
	"context"
	"crypto/md5"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOCRWorkerWire(t *testing.T) {
	const sample = "%PDF-1.7 fixture"
	script := filepath.Join(t.TempDir(), "ocr")
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("x", 32))
	require.NoError(t, os.WriteFile(script, []byte(`#!/bin/sh
set -eu
test "$#" -eq 1
test "$1" = 7
test "$(cat)" = '%PDF-1.7 fixture'
test -z "${SYSTEM_AES_KEY:-}"
test -z "${CUDA_VISIBLE_DEVICES:-}"
printf '%s' '{"text":"识别结果"}'
`), 0700))
	src := Source{Size: int64(len(sample)), Hash: fmt.Sprintf("%x", md5.Sum([]byte(sample))), Open: func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(sample)), nil }}
	value, err := engine(script)(context.Background(), src, 7)
	require.NoError(t, err)
	require.Equal(t, "识别结果", value)
}
