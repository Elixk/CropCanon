// SPDX-License-Identifier: MIT
// Package operations provides a read-only view of one workspace's ingestion.
package operations

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/cropcanon/quarantine"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

type Summary struct {
	Total        int    `json:"total"`
	Completed    int    `json:"completed"`
	TodayAdded   int    `json:"today_added"`
	Failed       int    `json:"failed"`
	Processing   int    `json:"processing"`
	Quarantined  int    `json:"quarantined"`
	BackupStatus string `json:"backup_status"`
	BackupAt     string `json:"backup_at"`
}

type Service struct{ db *gorm.DB }

func New(db *gorm.DB) *Service { return &Service{db: db} }

// The standard tenant guards can allow a platform administrator or a
// full-access API key. This endpoint is for the current web owner only.
func Allowed(ctx context.Context, id uint64) bool {
	active, ok := types.TenantIDFromContext(ctx)
	_, key := types.TenantAPIKeyScopeFromContext(ctx)
	return ok && id != 0 && id == active && !key &&
		types.PrincipalAuthSourceFromContext(ctx) == types.AuthSourceWeb &&
		types.TenantRoleFromContext(ctx) == types.TenantRoleOwner
}

func (s *Service) Read(ctx context.Context, tenant uint64, now time.Time) (Summary, error) {
	// Keep large page-level metadata out of the PostgreSQL result. Stream
	// the projection so no document, title or filename is retained.
	metadata := "k.metadata"
	if s.db.Dialector.Name() == "postgres" {
		metadata = `json_strip_nulls(json_build_object(
			'parse_risk', k.metadata->>'parse_risk',
			'quarantine_tag_id', k.metadata->>'quarantine_tag_id',
			'risk_reasons', CASE WHEN coalesce(trim(k.metadata->>'parse_risk'), '') = '' THEN k.metadata->>'risk_reasons' END))`
	}
	rows, err := s.db.WithContext(ctx).Table("knowledges k").
		Joins("JOIN knowledge_bases b ON b.id=k.knowledge_base_id AND b.tenant_id=k.tenant_id AND b.deleted_at IS NULL").
		Where("k.tenant_id = ? AND k.deleted_at IS NULL", tenant).
		Select(`k.parse_status,k.created_at,` + metadata + `, EXISTS (
			SELECT 1 FROM knowledge_tag_relations tr JOIN knowledge_tags t ON t.id=tr.tag_id
			WHERE tr.knowledge_id=k.id AND t.tenant_id=k.tenant_id AND t.knowledge_base_id=k.knowledge_base_id
			AND (t.id='parse_risk' OR lower(t.name) IN ('parse_risk','隔离复核')))`).Rows()
	if err != nil {
		return Summary{}, err
	}
	defer rows.Close()
	local := now.In(time.FixedZone("UTC+8", 8*3600))
	start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, local.Location())
	end := start.Add(24 * time.Hour)
	var result Summary
	for rows.Next() {
		var k types.Knowledge
		var created sql.NullTime
		var tagged bool
		if err := rows.Scan(&k.ParseStatus, &created, &k.Metadata, &tagged); err != nil {
			return Summary{}, err
		}
		result.Total++
		if created.Valid && !created.Time.Before(start) && created.Time.Before(end) {
			result.TodayAdded++
		}
		switch k.ParseStatus {
		case types.ParseStatusCompleted:
			result.Completed++
		case types.ParseStatusFailed:
			result.Failed++
		case types.ParseStatusPending, types.ParseStatusProcessing, types.ParseStatusFinalizing:
			result.Processing++
		}
		meta := k.GetMetadata()
		if tagged || strings.EqualFold(strings.TrimSpace(meta[quarantine.MetadataKeyQuarantineTagID]), quarantine.ParseRiskTagID) || quarantine.EvaluateFromReadMetadata(meta).ParseRisk {
			result.Quarantined++
		}
	}
	if err := rows.Err(); err != nil {
		return Summary{}, err
	}
	result.BackupStatus, result.BackupAt = backup(now)
	return result, nil
}

// Only the status projection is mounted. The API must not return raw backup
// metadata, file names, paths or database counts from another workspace.
func backup(now time.Time) (string, string) {
	path := os.Getenv("CROPCANON_BACKUP_STATUS_FILE")
	if !filepath.IsAbs(path) || filepath.Base(path) != "daily-status.json" {
		return "unknown", ""
	}
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > 16384 {
		return "unknown", ""
	}
	b, err := os.ReadFile(path)
	var job struct {
		UTC    string `json:"utc"`
		Status string `json:"status"`
	}
	if err != nil || json.Unmarshal(b, &job) != nil {
		return "unknown", ""
	}
	at, err := time.Parse("20060102T150405Z", job.UTC)
	if err != nil || at.After(now) {
		return "unknown", ""
	}
	stamp := at.Format(time.RFC3339)
	switch job.Status {
	case "FAILED":
		return "failed", stamp
	case "OK":
		if now.Sub(at) > 36*time.Hour {
			return "stale", stamp
		}
		return "ok", stamp
	default:
		return "unknown", ""
	}
}
