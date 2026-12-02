package repository

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestGraphSearchLiveEvidenceSQL(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}, &types.Chunk{}))
	for _, name := range []string{
		"live", "chunk-deleted", "doc-deleted", "chunk-disabled", "doc-disabled",
		"deleting", "wrong-tenant", "wrong-kb", "wrong-parent", "indexing", "long", "risk-chunk", "risk-document", "risk-legacy", "risk-reasons",
	} {
		doc := &types.Knowledge{
			ID: name, TenantID: 7, KnowledgeBaseID: "kb",
			EnableStatus: "enabled", ParseStatus: types.ParseStatusCompleted, Title: "标题",
		}
		chunk := &types.Chunk{
			ID: name, TenantID: 7, KnowledgeBaseID: "kb", KnowledgeID: name,
			Content: "内容", IsEnabled: true, IndexStatus: "ready",
		}
		switch name {
		case "risk-chunk":
			chunk.TagID = types.DefaultParseRiskTagID
		case "risk-document":
			doc.Metadata = types.JSON(`{"parse_risk":true}`)
		case "risk-legacy":
			doc.Metadata = types.JSON(`{"parse_risk":" \tYES "}`)
		case "risk-reasons":
			doc.Metadata = types.JSON(`{"risk_reasons":["legacy unreadable page"]}`)
		case "live":
			doc.Metadata = types.JSON(`{"parse_risk":false,"risk_reasons":["repair succeeded"]}`)
		case "chunk-deleted":
			chunk.DeletedAt = gorm.DeletedAt{Time: time.Now(), Valid: true}
		case "doc-deleted":
			doc.DeletedAt = gorm.DeletedAt{Time: time.Now(), Valid: true}
		case "chunk-disabled":
			// GORM's default:true would rewrite false at insert; disable below.
		case "doc-disabled":
			doc.EnableStatus = "disabled"
		case "deleting":
			doc.ParseStatus = types.ParseStatusDeleting
		case "wrong-tenant":
			chunk.TenantID, doc.TenantID = 8, 8
		case "wrong-kb":
			chunk.KnowledgeBaseID, doc.KnowledgeBaseID = "other", "other"
		case "wrong-parent":
			doc.KnowledgeBaseID = "other"
		case "indexing":
			chunk.IndexStatus = "processing"
		case "long":
			chunk.Content = strings.Repeat("中", 2100)
			doc.Title = strings.Repeat("题", 600)
		}
		require.NoError(t, db.Create(doc).Error)
		require.NoError(t, db.Create(chunk).Error)
	}
	require.NoError(t, db.Model(&types.Chunk{}).Where("id = ?", "chunk-disabled").
		UpdateColumn("is_enabled", false).Error)
	repo := NewGraphSearchEvidenceRepository(db)
	ids := []string{
		"live", "chunk-deleted", "doc-deleted", "chunk-disabled", "doc-disabled",
		"deleting", "wrong-tenant", "wrong-kb", "wrong-parent", "indexing", "missing", "long", "risk-chunk", "risk-document", "risk-legacy", "risk-reasons",
	}
	rows, err := repo.GetGraphSourceChunks(context.Background(), 7, "kb", ids)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.Equal(t, "live", rows[0].ID)
	require.Equal(t, "内容", rows[0].Content)
	require.False(t, rows[0].ContentTruncated)
	require.Equal(t, "long", rows[1].ID)
	require.Equal(t, 2000, utf8.RuneCountInString(rows[1].Content))
	require.True(t, utf8.ValidString(rows[1].Content))
	require.True(t, rows[1].ContentTruncated)
	require.Equal(t, 512, utf8.RuneCountInString(rows[1].Title))
	require.True(t, rows[1].TitleTruncated)
	_, err = repo.GetGraphSourceChunks(context.Background(), 7, "kb", make([]string, 513))
	require.Error(t, err)
	_, err = repo.GetGraphSourceChunks(context.Background(), 0, "kb", []string{"live"})
	require.Error(t, err)
	require.NoError(t, db.Migrator().DropTable(&types.Chunk{}))
	rows, err = repo.GetGraphSourceChunks(context.Background(), 7, "kb", []string{"live"})
	require.Error(t, err)
	require.Nil(t, rows, "database failure is not an empty successful search")
}

func TestGraphSearchTwoHopCandidateEvidenceExcludesParseRisk(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}, &types.Chunk{}))

	type seedDoc struct {
		id       string
		chunkID  string
		tagID    string
		metadata string
		content  string
	}
	docs := []seedDoc{
		{id: "doc-seed", chunkID: "chk-seed", content: "ROC22 seed chunk"},
		{id: "doc-hop1", chunkID: "chk-hop1", content: "ScSPS1 bridge chunk"},
		{id: "doc-hop2-clean", chunkID: "chk-hop2-clean", metadata: `{"parse_risk":false}`, content: "2-hop clean drip fertigation passage"},
		{id: "doc-hop2-risk-tag", chunkID: "chk-hop2-risk-tag", tagID: types.DefaultParseRiskTagID, content: "quarantined by tag"},
		{id: "doc-hop2-risk-meta", chunkID: "chk-hop2-risk-meta", metadata: `{"parse_risk":true,"risk_reasons":["garbled"]}`, content: "quarantined by metadata"},
	}
	for _, d := range docs {
		require.NoError(t, db.Create(&types.Knowledge{
			ID: d.id, TenantID: 9, KnowledgeBaseID: "kb-multi",
			EnableStatus: "enabled", ParseStatus: types.ParseStatusCompleted,
			Title: d.id, Metadata: types.JSON(d.metadata),
		}).Error)
		require.NoError(t, db.Create(&types.Chunk{
			ID: d.chunkID, TenantID: 9, KnowledgeBaseID: "kb-multi", KnowledgeID: d.id,
			TagID: d.tagID, Content: d.content, IsEnabled: true, IndexStatus: "ready",
		}).Error)
	}

	repo := NewGraphSearchEvidenceRepository(db)
	rows, err := repo.GetGraphSourceChunks(context.Background(), 9, "kb-multi", []string{
		"chk-seed", "chk-hop1", "chk-hop2-clean", "chk-hop2-risk-tag", "chk-hop2-risk-meta",
	})
	require.NoError(t, err)
	gotIDs := make([]string, 0, len(rows))
	for _, row := range rows {
		gotIDs = append(gotIDs, row.ID)
	}
	require.ElementsMatch(t, []string{"chk-seed", "chk-hop1", "chk-hop2-clean"}, gotIDs)
}
