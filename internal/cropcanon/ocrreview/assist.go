// SPDX-License-Identifier: MIT
package ocrreview

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var (
	ErrAssistDenied = errors.New("page not approved for HY4")
	ErrAssistLimit  = errors.New("daily HY4 review limit reached")
	ErrAssistFailed = errors.New("HY4 comparison unavailable")
)

// An operator pins each approved page to its pending revision (keyFor).
// Never accept the model, allowlist or budget from request metadata.
func assistPolicy(src Source, result Page) (string, int) {
	if src.Assist == nil || src.Size <= 0 || src.Size > 32<<20 || result.Comparison != "" ||
		(result.Status != "ready" && result.Status != "failed") {
		return "", 0
	}
	id := strings.TrimSpace(os.Getenv("CROPCANON_HY4_MODEL_ID"))
	limit, err := strconv.Atoi(os.Getenv("CROPCANON_HY4_DAILY_LIMIT"))
	if id == "" || err != nil || limit < 1 || limit > 1000 {
		return "", 0
	}
	key := keyFor(src, result.Page)
	for _, allowed := range strings.Split(os.Getenv("CROPCANON_HY4_PAGE_KEYS"), ",") {
		if strings.TrimSpace(allowed) == key {
			return id, limit
		}
	}
	return "", 0
}

// One immutable slot per attempted comparison across processes sharing the
// review volume. A timeout can still be billable, so slots are not refunded.
func (s *store) reserveAssist(limit int, now time.Time) error {
	day := now.In(time.FixedZone("CST", 8*3600)).Format("20060102")
	for i := 0; i < limit; i++ {
		path := filepath.Join(s.dir, fmt.Sprintf("hy4-%s-%d.slot", day, i))
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		return f.Close()
	}
	return ErrAssistLimit
}
