package database

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func schemaVersion(t *testing.T, conn *SQLCipherConnector) int {
	t.Helper()
	var version int
	require.NoError(t, conn.DB().QueryRow("PRAGMA user_version").Scan(&version))
	return version
}

func TestMigrate_KeepsEncryptedBackupBeforeUpgrading(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store := newMockSecretStore()

	conn, err := NewSQLCipherConnector(dir, store)
	require.NoError(t, err)
	require.NoError(t, applyMigrationsUpTo(ctx, conn.DB(), 15))
	_, err = conn.DB().Exec(`CREATE TABLE marker (v TEXT); INSERT INTO marker VALUES ('before-upgrade')`)
	require.NoError(t, err)
	stale := filepath.Join(dir, "medmemo.db.v14.bak")
	require.NoError(t, os.WriteFile(stale, []byte("old"), 0o600))

	require.NoError(t, conn.Migrate(ctx))
	require.NoError(t, conn.Close())

	backup := filepath.Join(dir, "medmemo.db.v15.bak")
	raw, err := os.ReadFile(backup)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "SQLite format 3", "backup must stay encrypted")
	assert.NotContains(t, string(raw), "before-upgrade")
	info, err := os.Stat(backup)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	assert.NoFileExists(t, stale, "only the latest pre-upgrade copy is kept")

	// 用同一密钥打开备份，应看到升级前的版本和数据
	restored := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(restored, "medmemo.db"), raw, 0o600))
	old, err := NewSQLCipherConnector(restored, store)
	require.NoError(t, err)
	defer func() { _ = old.Close() }()
	assert.Equal(t, 15, schemaVersion(t, old))
	var v string
	require.NoError(t, old.DB().QueryRow("SELECT v FROM marker").Scan(&v))
	assert.Equal(t, "before-upgrade", v)
}

func TestMigrate_NoBackupForNewOrCurrentDatabase(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	conn, err := NewSQLCipherConnector(dir, newMockSecretStore())
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	require.NoError(t, conn.Migrate(ctx))
	require.NoError(t, conn.Migrate(ctx))

	found, err := filepath.Glob(filepath.Join(dir, "*.bak*"))
	require.NoError(t, err)
	assert.Empty(t, found)
}

func TestApplyMigrations_FailedStepLeavesNoPartialSchema(t *testing.T) {
	ctx := context.Background()
	conn, err := NewSQLCipherConnector(t.TempDir(), newMockSecretStore())
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	require.NoError(t, conn.Migrate(ctx))
	latest := schemaVersion(t, conn)

	original := migrations
	defer func() { migrations = original }()
	migrations = append([]schemaMigration(nil), original...)
	migrations = append(migrations, schemaMigration{
		version: latest + 1,
		sql:     "CREATE TABLE half_done (id INTEGER); INSERT INTO no_such_table VALUES (1);",
	})

	require.Error(t, conn.Migrate(ctx))
	assert.Equal(t, latest, schemaVersion(t, conn))
	var tables int
	require.NoError(t, conn.DB().QueryRow(fmt.Sprintf("SELECT count(*) FROM sqlite_master WHERE name = '%s'", "half_done")).Scan(&tables))
	assert.Zero(t, tables)
}
