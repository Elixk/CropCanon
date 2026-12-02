package types

import (
	"context"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/utils"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const CropCanonModelManagedBy = "cropcanon"

func cropCanonExtraSecretKeys(provider string) []string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "opencode_go":
		return []string{"gateway_token"}
	case "local_crop_inference":
		return []string{"auth_token"}
	}
	return nil
}

func cropCanonHasCredentials(p ModelParameters) bool {
	if p.APIKey != "" || p.AppSecret != "" {
		return true
	}
	for _, key := range cropCanonExtraSecretKeys(p.Provider) {
		if p.ExtraConfig[key] != "" {
			return true
		}
	}
	return false
}

// ReconcileCropCanonModels owns only rows tagged cropcanon. A UI override or
// a separate builtin_models.yaml row is never reclaimed, including deletions.
// Validate every entry before an atomic reconciliation; a bad template cannot
// prune working models or leave a partially updated catalog.
func ReconcileCropCanonModels(ctx context.Context, db *gorm.DB, entries []BuiltinModelEntry) error {
	seen := map[string]bool{}
	for i := range entries {
		if cropCanonHasCredentials(entries[i].Parameters) && utils.GetAESKey() == nil {
			return fmt.Errorf("CropCanon gateway credentials require a 32-byte SYSTEM_AES_KEY before persistence")
		}
		if err := validateBuiltinModelEntry(&entries[i], i); err != nil {
			return err
		}
		if seen[entries[i].ID] {
			return fmt.Errorf("duplicate CropCanon model ID %s", entries[i].ID)
		}
		seen[entries[i].ID] = true
		if ValidateModelParameters != nil {
			if err := ValidateModelParameters(entries[i].Name, entries[i].Type, &entries[i].Parameters); err != nil {
				return fmt.Errorf("invalid CropCanon gateway %s: %w", entries[i].ID, err)
			}
		}
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		ids := make([]string, 0, len(entries))
		for _, entry := range entries {
			ids = append(ids, entry.ID)
			model := entry.toModel()
			model.ManagedBy = CropCanonModelManagedBy
			// Template registration does not change an operator-selected default.
			model.IsDefault = false
			if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}},
				Where:     clause.Where{Exprs: []clause.Expression{clause.Eq{Column: clause.Column{Table: "models", Name: "managed_by"}, Value: CropCanonModelManagedBy}}},
				DoUpdates: clause.AssignmentColumns([]string{"name", "type", "source", "parameters", "status", "is_builtin", "deleted_at", "updated_at"}),
			}).Create(&model).Error; err != nil {
				return err
			}
		}
		q := tx.Where("managed_by = ?", CropCanonModelManagedBy)
		if len(ids) > 0 {
			q = q.Where("id NOT IN ?", ids)
		}
		return q.Delete(&Model{}).Error
	})
}
