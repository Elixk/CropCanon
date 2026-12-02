package config

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

// CropCanonBuiltinModels converts the already environment-expanded gateway
// templates into the same runtime model parameters consumed by the API.
func (c *Config) CropCanonBuiltinModels() ([]types.BuiltinModelEntry, error) {
	if c == nil || !strings.EqualFold(c.Edition, "cropcanon") {
		return nil, nil
	}
	entries := make([]types.BuiltinModelEntry, 0, len(c.Models))
	for _, model := range c.Models {
		raw, err := json.Marshal(model.Parameters)
		if err != nil {
			return nil, fmt.Errorf("invalid CropCanon model parameters")
		}
		var parameters types.ModelParameters
		if err = json.Unmarshal(raw, &parameters); err != nil {
			return nil, fmt.Errorf("invalid CropCanon model parameters for %s", model.Type)
		}
		if strings.TrimSpace(model.ModelName) == "" || parameters.Provider == "" || parameters.BaseURL == "" {
			return nil, fmt.Errorf("CropCanon model requires name, provider and base_url")
		}
		key := sha256.Sum256([]byte(model.Type + "\x00" + parameters.Provider + "\x00" + model.ModelName))
		entries = append(entries, types.BuiltinModelEntry{ID: fmt.Sprintf("cropcanon-%x", key[:16]), Name: model.ModelName, Type: types.ModelType(model.Type), Source: types.ModelSource(model.Source), Parameters: parameters})
	}
	return entries, nil
}
