package repository

import (
	"context"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"testing"
)

func TestMessageCropCanonResultsSurviveReloadAndCitationClear(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	defer sqlDB.Close()
	require.NoError(t, db.AutoMigrate(&types.Message{}, &types.MessageArtifactRecord{}))
	repo := NewMessageRepository(db)
	ctx := context.Background()
	msg := &types.Message{ID: "msg", SessionID: "session", Role: "assistant", KnowledgeReferences: types.References{{ID: "source"}}}
	_, err = repo.CreateMessage(ctx, msg)
	require.NoError(t, err)
	msg.Verification = types.JSON(`{"status":"abstained","citations_cleared":true}`)
	msg.AgriStats = types.JSON(`{"rows":[[1,2]]}`)
	msg.KnowledgeReferences = types.References{}
	require.NoError(t, repo.UpdateMessage(ctx, msg))
	stored, err := repo.GetMessage(ctx, "session", msg.ID)
	require.NoError(t, err)
	require.JSONEq(t, string(msg.Verification), string(stored.Verification))
	require.JSONEq(t, string(msg.AgriStats), string(stored.AgriStats))
	require.Empty(t, stored.KnowledgeReferences)
	msg.AgriStats = types.JSON("null")
	require.NoError(t, repo.UpdateMessage(ctx, msg))
	stored, err = repo.GetMessage(ctx, "session", msg.ID)
	require.NoError(t, err)
	require.Equal(t, "null", string(stored.AgriStats))
}
