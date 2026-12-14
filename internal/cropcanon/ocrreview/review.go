// SPDX-License-Identifier: MIT
// Package ocrreview stores per-page review decisions outside the knowledge index.
// A confirmed page is a human-reviewed candidate, not permission to re-index.
package ocrreview

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

var (
	ErrStale = errors.New("stale OCR review")
	ErrBusy  = errors.New("OCR worker busy")
	// Bound CPU and memory for concurrent requests in a single app instance.
	workers = make(chan struct{}, 2)
	running sync.Map
)

type Source struct {
	Tenant                   uint64
	KB, Document, Path, Hash string
	Size                     int64
	Open                     func(context.Context) (io.ReadCloser, error)
	Assist                   func(ctx context.Context, modelID string, pdf []byte, page int) (string, error)
}

type Page struct {
	Page       int    `json:"page"`
	Status     string `json:"status"`
	Text       string `json:"text"`
	Revision   string `json:"revision"`
	Message    string `json:"message"`
	Comparison string `json:"hy4_text,omitempty"`
	CanAssist  bool   `json:"can_assist,omitempty"`
}

type Request struct {
	Page     int    `json:"page"`
	Action   string `json:"action"`
	Revision string `json:"revision"`
}

func (r Request) Valid() bool {
	return r.Page >= 1 && r.Page <= 10000
}

type store struct {
	dir       string
	cipher    cipher.AEAD
	recognize func(context.Context, Source, int) (string, error)
}

func configured() *store {
	dir, exe := os.Getenv("CROPCANON_OCR_REVIEW_DIR"), os.Getenv("CROPCANON_OCR_COMMAND")
	key := []byte(os.Getenv("SYSTEM_AES_KEY"))
	if len(key) != 32 || !filepath.IsAbs(dir) || !filepath.IsAbs(exe) {
		return nil
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return nil
	}
	worker, err := os.Stat(exe)
	if err != nil || !worker.Mode().IsRegular() || (runtime.GOOS != "windows" && worker.Mode().Perm()&0111 == 0) {
		return nil
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil
	}
	return &store{dir: dir, cipher: aead, recognize: engine(exe)}
}

func Review(ctx context.Context, source Source, req Request) (Page, error) {
	s := configured()
	if s == nil {
		return Page{Page: req.Page, Status: "unavailable", Message: "未配置 OCR 引擎或受保护的复核目录。"}, nil
	}
	result, err := s.review(ctx, source, req)
	// Compute permission on each response; never persist it with the page.
	_, limit := assistPolicy(source, result)
	result.CanAssist = limit > 0
	return result, err
}

// The document identity includes both resource handle and checksum so a
// replacement cannot inherit a prior confirmation or stale client action.
func keyFor(source Source, page int) string {
	key := fmt.Sprintf("ocr-review:v1:%d:%q:%q:%q:%q:%d:%d", source.Tenant, source.KB, source.Document, source.Path, source.Hash, source.Size, page)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(key)))
}

func (s *store) read(key string, page int) (Page, error) {
	raw, err := os.ReadFile(filepath.Join(s.dir, key+".enc"))
	if errors.Is(err, os.ErrNotExist) {
		return Page{Page: page, Status: "pending", Revision: key}, nil
	}
	if err != nil {
		return Page{}, err
	}
	b, err := s.cipher.Open(nil, nil, raw, []byte(key))
	if err != nil {
		return Page{}, err
	}
	var result Page
	err = json.Unmarshal(b, &result)
	return result, err
}

func (s *store) save(key string, result Page) error {
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(s.dir, ".page-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(s.cipher.Seal(nil, nil, data, []byte(key)))
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(s.dir, key+".enc"))
}

func (s *store) review(ctx context.Context, source Source, req Request) (Page, error) {
	key := keyFor(source, req.Page)
	if req.Action == "" {
		if _, busy := running.Load(key); busy {
			return Page{Page: req.Page, Status: "processing"}, nil
		}
		return s.read(key, req.Page)
	}
	if _, busy := running.LoadOrStore(key, true); busy {
		return Page{}, ErrBusy
	}
	defer running.Delete(key)
	unlock, err := lockPage(filepath.Join(s.dir, key+".lock"))
	if err != nil {
		return Page{}, err
	}
	defer unlock()
	result, err := s.read(key, req.Page)
	if err != nil {
		return Page{}, err
	}
	if req.Revision != result.Revision {
		return Page{}, ErrStale
	}
	switch {
	case req.Action == "assist":
		modelID, limit := assistPolicy(source, result)
		if limit == 0 {
			return Page{}, ErrAssistDenied
		}
		select {
		case workers <- struct{}{}:
			defer func() { <-workers }()
		default:
			return Page{}, ErrBusy
		}
		work, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		// Check the actual object against the approved revision before rendering.
		pdf, err := original(work, source)
		if err != nil {
			return Page{}, ErrAssistFailed
		}
		if err := s.reserveAssist(limit, time.Now()); err != nil {
			return Page{}, err
		}
		text, err := source.Assist(work, modelID, pdf, req.Page)
		if err != nil || strings.TrimSpace(text) == "" || len(text) > 64<<10 {
			return Page{}, ErrAssistFailed
		}
		result.Comparison = strings.TrimSpace(text)
	case req.Action == "confirm" && result.Status == "ready":
		result.Status = "confirmed"
	case req.Action == "recognize" && result.Status == "pending", req.Action == "retry" && result.Status == "failed":
		select {
		case workers <- struct{}{}:
			defer func() { <-workers }()
		default:
			return Page{}, ErrBusy
		}
		work, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		text, err := s.recognize(work, source, req.Page)
		if err != nil || strings.TrimSpace(text) == "" {
			result.Status = "failed"
			result.Message = "未取得有效文字，请核对页码、原件和引擎状态后重试。"
		} else {
			result.Status = "ready"
			result.Text = text
			result.Message = ""
		}
	default:
		return Page{}, ErrStale
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	result.Revision = hex.EncodeToString(nonce[:])
	return result, s.save(key, result)
}
