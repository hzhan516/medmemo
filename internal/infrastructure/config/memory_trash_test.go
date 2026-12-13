package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/pkg/models"
)

func TestLoad_MemoryTrashDays(t *testing.T) {
	cfg, err := loadConfig(t, "language: zh-CN\n")
	require.NoError(t, err)
	assert.Equal(t, 30, cfg.MemoryTrashDays)

	cfg, err = loadConfig(t, "memory_trash_days: 7\n")
	require.NoError(t, err)
	assert.Equal(t, 7, cfg.MemoryTrashDays)

	_, err = loadConfig(t, "memory_trash_days: 0\n")
	assert.ErrorIs(t, err, models.ErrInvalidConfig)
}

func TestSaveMemoryTrashDays_KeepsOtherSettings(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	require.NoError(t, SaveDataRetentionDays(90))

	require.NoError(t, SaveMemoryTrashDays(7))

	cfg, err := NewLoader("", models.ChannelBeta).Load()
	require.NoError(t, err)
	assert.Equal(t, 7, cfg.MemoryTrashDays)
	assert.Equal(t, 90, cfg.DataRetentionDays)
}
