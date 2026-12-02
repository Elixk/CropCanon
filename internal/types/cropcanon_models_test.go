package types

import (
	"context"
	"crypto/rand"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

type failedEntropyReader struct{}

func (failedEntropyReader) Read([]byte) (int, error) { return 0, errors.New("entropy unavailable") }

// Serial test: parallel tests do not run until this test restores rand.Reader.
func TestModelSecretEncryptionFailurePreventsDatabaseWrite(t *testing.T) {
	db := setupBuiltinModelsDB(t)
	t.Setenv("SYSTEM_AES_KEY", "01234567890123456789012345678901")
	original := rand.Reader
	rand.Reader = failedEntropyReader{}
	t.Cleanup(func() { rand.Reader = original })
	for name, params := range map[string]ModelParameters{
		"api":     {APIKey: "never-store-api"},
		"app":     {AppSecret: "never-store-app"},
		"gateway": {Provider: "opencode_go", ExtraConfig: map[string]string{"gateway_token": "never-store-extra"}},
	} {
		t.Run(name, func(t *testing.T) {
			value, err := params.Value()
			require.ErrorContains(t, err, "entropy unavailable")
			require.Nil(t, value)
			err = db.Create(&Model{ID: "entropy-" + name, Name: "fixture", Type: ModelTypeKnowledgeQA, Parameters: params}).Error
			require.ErrorContains(t, err, "entropy unavailable")
			var count int64
			require.NoError(t, db.Model(&Model{}).Count(&count).Error)
			require.Zero(t, count)
		})
	}
}

func TestCropCanonModelsReconcileWithoutReplacingRuntimeOverrides(t *testing.T) {
	db := setupBuiltinModelsDB(t)
	entries := []BuiltinModelEntry{{ID: "cropcanon-chat", Name: "test-chat", Type: ModelTypeKnowledgeQA, Parameters: ModelParameters{Provider: "opencode_go", BaseURL: "https://example.org/v1"}}}
	ctx := context.Background()
	require.NoError(t, ReconcileCropCanonModels(ctx, db, entries))
	require.NoError(t, ReconcileCropCanonModels(ctx, db, entries))
	var count int64
	require.NoError(t, db.Model(&Model{}).Count(&count).Error)
	require.EqualValues(t, 1, count)
	var model Model
	require.NoError(t, db.First(&model, "id = ?", entries[0].ID).Error)
	require.Equal(t, CropCanonModelManagedBy, model.ManagedBy)
	require.Equal(t, "opencode_go", model.Parameters.Provider)
	require.False(t, model.IsDefault)
	require.NoError(t, db.Model(&Model{}).Where("id = ?", model.ID).Updates(map[string]interface{}{"managed_by": "", "name": "runtime-choice"}).Error)
	require.NoError(t, ReconcileCropCanonModels(ctx, db, entries))
	require.NoError(t, ReconcileCropCanonModels(ctx, db, nil))
	require.NoError(t, db.First(&model, "id = ?", entries[0].ID).Error)
	require.Equal(t, "runtime-choice", model.Name)
}

func TestCropCanonModelsInvalidConfigDoesNotPruneAndValidEmptyRetiresOnlyOwned(t *testing.T) {
	db := setupBuiltinModelsDB(t)
	entry := BuiltinModelEntry{ID: "cropcanon-chat", Name: "chat", Type: ModelTypeKnowledgeQA}
	require.NoError(t, ReconcileCropCanonModels(context.Background(), db, []BuiltinModelEntry{entry}))
	require.NoError(t, db.Create(&Model{ID: "yaml-chat", Name: "yaml", Type: ModelTypeKnowledgeQA, ManagedBy: BuiltinModelManagedBy}).Error)
	bad := entry
	bad.Type = "invalid"
	require.Error(t, ReconcileCropCanonModels(context.Background(), db, []BuiltinModelEntry{bad}))
	var count int64
	require.NoError(t, db.Model(&Model{}).Count(&count).Error)
	require.EqualValues(t, 2, count)
	require.NoError(t, ReconcileCropCanonModels(context.Background(), db, nil))
	require.NoError(t, db.Model(&Model{}).Count(&count).Error)
	require.EqualValues(t, 1, count)
}

func TestCropCanonGatewaySecretsRequireEncryptionBeforeAnyWrite(t *testing.T) {
	db := setupBuiltinModelsDB(t)
	entry := BuiltinModelEntry{ID: "cropcanon-secret", Name: "chat", Type: ModelTypeKnowledgeQA, Parameters: ModelParameters{APIKey: "fixture-secret"}}
	for _, key := range []string{"", "too-short"} {
		t.Setenv("SYSTEM_AES_KEY", key)
		require.ErrorContains(t, ReconcileCropCanonModels(context.Background(), db, []BuiltinModelEntry{entry}), "32-byte SYSTEM_AES_KEY")
		var count int64
		require.NoError(t, db.Model(&Model{}).Count(&count).Error)
		require.Zero(t, count)
	}
	t.Setenv("SYSTEM_AES_KEY", "01234567890123456789012345678901")
	require.NoError(t, ReconcileCropCanonModels(context.Background(), db, []BuiltinModelEntry{entry}))
	var raw string
	require.NoError(t, db.Raw("SELECT parameters FROM models WHERE id = ?", entry.ID).Scan(&raw).Error)
	require.NotContains(t, raw, "fixture-secret")
	require.Contains(t, raw, "enc:v1:")
}

func TestCropCanonExtraCredentialsEncryptWithoutMutatingLiveParameters(t *testing.T) {
	for provider, key := range map[string]string{"opencode_go": "gateway_token", "local_crop_inference": "auth_token"} {
		t.Run(provider, func(t *testing.T) {
			p := ModelParameters{Provider: provider, ExtraConfig: map[string]string{key: "fixture-private", "user_agent": "agent"}}
			t.Setenv("SYSTEM_AES_KEY", "")
			_, err := p.Value()
			require.Error(t, err)
			t.Setenv("SYSTEM_AES_KEY", "01234567890123456789012345678901")
			value, err := p.Value()
			require.NoError(t, err)
			require.NotContains(t, string(value.([]byte)), "fixture-private")
			require.Equal(t, "fixture-private", p.ExtraConfig[key])
			var loaded ModelParameters
			require.NoError(t, loaded.Scan(value))
			require.Equal(t, p.ExtraConfig, loaded.ExtraConfig)
		})
	}
}
