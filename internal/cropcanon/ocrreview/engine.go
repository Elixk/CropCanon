// SPDX-License-Identifier: MIT
package ocrreview

import (
	"bytes"
	"context"
	"crypto/md5" // Existing knowledge.file_hash uses MD5 for file identity.
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const MaxPDFBytes = 100 << 20
const maxOutput = 1 << 20

type limitedOutput struct{ data bytes.Buffer }

func (buf *limitedOutput) Write(b []byte) (int, error) {
	if buf.data.Len()+len(b) > maxOutput {
		return 0, errors.New("OCR output too large")
	}
	return buf.data.Write(b)
}

func original(ctx context.Context, source Source) ([]byte, error) {
	invalid := errors.New("invalid OCR source")
	if source.Size <= 0 || source.Size > MaxPDFBytes || source.Open == nil {
		return nil, invalid
	}
	f, err := source.Open(ctx)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, source.Size+1))
	if err != nil || int64(len(data)) != source.Size || !bytes.HasPrefix(data, []byte("%PDF-")) {
		return nil, invalid
	}
	var digest string
	switch len(source.Hash) {
	case 32:
		sum := md5.Sum(data)
		digest = hex.EncodeToString(sum[:])
	case 64:
		sum := sha256.Sum256(data)
		digest = hex.EncodeToString(sum[:])
	default:
		return nil, invalid
	}
	if !strings.EqualFold(source.Hash, digest) {
		return nil, invalid
	}
	return data, nil
}

func engine(exe string) func(context.Context, Source, int) (string, error) {
	return func(ctx context.Context, source Source, page int) (string, error) {
		pdf, err := original(ctx, source)
		if err != nil {
			return "", err
		}
		cmd := exec.CommandContext(ctx, exe, strconv.Itoa(page))
		// Do not pass server credentials, network proxies or document attributes.
		cmd.Env = []string{"PATH=" + filepath.Dir(exe) + ":/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8", "OMP_THREAD_LIMIT=2", "OMP_NUM_THREADS=2", "OPENBLAS_NUM_THREADS=1", "CUDA_VISIBLE_DEVICES="}
		cmd.WaitDelay = time.Second
		var out limitedOutput
		cmd.Stdout = &out
		cmd.Stdin = bytes.NewReader(pdf)
		if err := cmd.Run(); err != nil {
			return "", err
		}
		var payload struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal(out.data.Bytes(), &payload); err != nil {
			return "", err
		}
		return strings.TrimSpace(payload.Text), nil
	}
}
