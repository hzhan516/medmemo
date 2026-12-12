package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/pkg/models"
)

func loadConfig(t *testing.T, yaml string) (*models.AppConfig, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(yaml), 0o600))
	return NewLoader(path, models.ChannelBeta).Load()
}

func TestLoad_RetrievalWeights(t *testing.T) {
	cfg, err := loadConfig(t, "language: zh-CN\n")
	require.NoError(t, err)
	assert.Equal(t, 1.0, cfg.KeywordSearchWeight)
	assert.Equal(t, 1.0, cfg.VectorSearchWeight)

	cfg, err = loadConfig(t, "keyword_search_weight: 2.5\nvector_search_weight: 0\n")
	require.NoError(t, err)
	assert.Equal(t, 2.5, cfg.KeywordSearchWeight)
	assert.Zero(t, cfg.VectorSearchWeight)

	_, err = loadConfig(t, "vector_search_weight: -1\n")
	assert.ErrorIs(t, err, models.ErrInvalidConfig)
	_, err = loadConfig(t, "keyword_search_weight: 0\nvector_search_weight: 0\n")
	assert.ErrorIs(t, err, models.ErrInvalidConfig, "disabling both paths is a mistake")
}
