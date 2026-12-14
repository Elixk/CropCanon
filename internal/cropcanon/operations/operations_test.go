// SPDX-License-Identifier: MIT
package operations

import (
	"context"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOwnerScope(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	ctx = context.WithValue(ctx, types.TenantRoleContextKey, types.TenantRoleOwner)
	require.False(t, Allowed(ctx, 7))
	web := types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)
	require.True(t, Allowed(web, 7))
	require.False(t, Allowed(web, 8))
	require.False(t, Allowed(context.WithValue(web, types.TenantRoleContextKey, types.TenantRoleAdmin), 7))
	require.False(t, Allowed(types.WithPrincipalAuthSource(ctx, types.AuthSourceAPITenantKey), 7))
	require.False(t, Allowed(types.WithTenantAPIKeyScope(web, types.TenantAPIKeyScope{FullAccess: true}), 7))
}

func TestBackupContract(t *testing.T) {
	path := filepath.Join(t.TempDir(), "daily-status.json")
	t.Setenv("CROPCANON_BACKUP_STATUS_FILE", path)
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct{ raw, status, stamp string }{
		{"", "unknown", ""},
		{`{"utc":"20261212T111729Z","status":"OK","snapshot":"ignored"}`, "ok", "2026-12-12T11:17:29Z"},
		{`{"utc":"20261210T010000Z","status":"OK"}`, "stale", "2026-12-10T01:00:00Z"},
		{`{"utc":"20261210T010000Z","status":"FAILED"}`, "failed", "2026-12-10T01:00:00Z"},
		{`{"utc":"20261213T010000Z","status":"OK"}`, "unknown", ""},
		{`{"status":"OK"}`, "unknown", ""},
	} {
		if c.raw != "" {
			require.NoError(t, os.WriteFile(path, []byte(c.raw), 0600))
		}
		status, stamp := backup(now)
		require.Equal(t, c.status, status)
		require.Equal(t, c.stamp, stamp)
	}
}

func TestReadSummary(t *testing.T) {
	t.Setenv("CROPCANON_BACKUP_STATUS_FILE", "")
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	raw, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { raw.Close() })
	for _, stmt := range []string{
		"create table knowledge_bases(id text, tenant_id integer, deleted_at datetime)",
		"create table knowledges(id text, tenant_id integer, knowledge_base_id text, parse_status text, created_at datetime, metadata text, deleted_at datetime)",
		"create table knowledge_tag_relations(knowledge_id text, tag_id text)",
		"create table knowledge_tags(id text,tenant_id integer,knowledge_base_id text,name text)",
		"insert into knowledge_bases values ('a',7,null),('b',7,null),('c',8,null),('gone',7,current_timestamp)",
		"insert into knowledge_tags values ('t',7,'b','隔离复核')",
		"insert into knowledge_tag_relations values ('2','t')",
		`insert into knowledges values
    ('1',7,'a','completed','2026-12-11 15:59:59','{"parse_risk":"yes"}',null),
    ('2',7,'b','failed','2026-12-11 16:00:00',null,null),
    ('3',7,'a','pending','2026-12-12 15:59:59','{"parse_risk":false,"risk_reasons":["skip"]}',null),
    ('4',7,'a','processing','2026-12-12 16:00:00','{"quarantine_tag_id":"parse_risk"}',null),
    ('5',7,'a','finalizing','2026-12-11 15:59:00','{"risk_reasons":["legacy"]}',null),
    ('6',8,'c','failed',current_timestamp,null,null),
    ('7',7,'a','failed',current_timestamp,null,current_timestamp),
    ('8',7,'gone','failed',current_timestamp,null,null)`,
	} {
		require.NoError(t, db.Exec(stmt).Error)
	}
	got, err := New(db).Read(context.Background(), 7, time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.Equal(t, Summary{Total: 5, Completed: 1, TodayAdded: 2, Failed: 1, Processing: 3, Quarantined: 4, BackupStatus: "unknown"}, got)
}
