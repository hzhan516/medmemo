package database

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// oldDatabase creates a database left at schema 15 with one marker row.
func oldDatabase(t *testing.T) (string, *mockSecretStore, *SQLCipherConnector) {
	t.Helper()
	dir, store := t.TempDir(), newMockSecretStore()
	conn, err := NewSQLCipherConnector(dir, store)
	require.NoError(t, err)
	require.NoError(t, applyMigrationsUpTo(context.Background(), conn.DB(), 15))
	t.Cleanup(func() { _ = conn.Close() })
	return dir, store, conn
}

func TestNewConnector_NeverReplacesAKeyItCannotRead(t *testing.T) {
	dir, store, conn := oldDatabase(t)
	require.NoError(t, conn.Close())

	lost := newMockSecretStore()
	_, err := NewSQLCipherConnector(dir, lost)
	assert.ErrorIs(t, err, ErrKeyUnavailable)
	assert.Empty(t, lost.data, "no replacement key for existing data")

	broken := newMockSecretStore()
	broken.getErr = errors.New("keyring locked")
	_, err = NewSQLCipherConnector(t.TempDir(), broken)
	assert.ErrorIs(t, err, ErrKeyUnavailable)
	assert.Empty(t, broken.data, "a read failure is not a fresh install")

	require.NoError(t, os.Remove(filepath.Join(dir, "medmemo.db")))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "medmemo.db.v15.bak"), []byte("x"), 0o600))
	_, err = NewSQLCipherConnector(dir, lost)
	assert.ErrorIs(t, err, ErrKeyUnavailable, "a leftover backup still needs its key")
	assert.NotEmpty(t, store.data)
}

func TestSnapshot_BindsProfileKeyVersionAndContent(t *testing.T) {
	ctx := context.Background()
	dir, store, conn := oldDatabase(t)
	require.NoError(t, conn.Migrate(ctx))
	backup := filepath.Join(dir, "medmemo.db.v15.bak")
	key, err := store.Get(dbKeyName)
	require.NoError(t, err)

	manifest, err := VerifySnapshot(ctx, backup, dir, key)

	require.NoError(t, err)
	assert.Equal(t, KindPreUpgrade, manifest.Kind)
	assert.Equal(t, 15, manifest.SchemaVersion)
	assert.True(t, manifest.Completed)

	_, err = VerifySnapshot(ctx, backup, t.TempDir(), key)
	assert.ErrorIs(t, err, ErrUntrustedSnapshot, "another profile")
	_, err = VerifySnapshot(ctx, backup, dir, make([]byte, 32))
	assert.ErrorIs(t, err, ErrUntrustedSnapshot, "another key")

	forged, err := os.ReadFile(backup + manifestSuffix)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(backup+manifestSuffix, []byte(strings.Replace(string(forged), `"schema_version":15`, `"schema_version":10`, 1)), 0o600))
	_, err = VerifySnapshot(ctx, backup, dir, key)
	assert.ErrorIs(t, err, ErrUntrustedSnapshot, "edited manifest")

	require.NoError(t, os.Remove(backup+manifestSuffix))
	_, err = VerifySnapshot(ctx, backup, dir, key)
	assert.ErrorIs(t, err, ErrUntrustedSnapshot, "no provenance")
}

func TestMigrate_DoesNotReuseAnUnverifiedBackupOfTheSameName(t *testing.T) {
	ctx := context.Background()
	dir, store, conn := oldDatabase(t)
	bad := filepath.Join(dir, "medmemo.db.v15.bak")
	require.NoError(t, os.WriteFile(bad, []byte("not a database"), 0o600))
	key, err := store.Get(dbKeyName)
	require.NoError(t, err)

	require.NoError(t, conn.Migrate(ctx))

	found, err := filepath.Glob(filepath.Join(dir, "medmemo.db.v15*.bak"))
	require.NoError(t, err)
	require.Len(t, found, 1, "the bad file is dropped only after a verified copy and a finished upgrade")
	_, err = VerifySnapshot(ctx, found[0], dir, key)
	assert.NoError(t, err)
}

func TestMigrate_FailedSnapshotBlocksTheUpgrade(t *testing.T) {
	ctx := context.Background()
	dir, _, conn := oldDatabase(t)
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if f, err := os.CreateTemp(dir, "probe"); err == nil {
		_ = f.Close()
		t.Skip("running as a user that ignores directory permissions")
	}

	assert.Error(t, conn.Migrate(ctx))

	assert.Equal(t, 15, schemaVersion(t, conn))
}

func TestPurge_KeepsAPreservedCopyUntilItsDate(t *testing.T) {
	ctx := context.Background()
	dir, store, conn := oldDatabase(t)
	require.NoError(t, conn.Migrate(ctx))
	key, err := store.Get(dbKeyName)
	require.NoError(t, err)
	until := time.Now().Add(48 * time.Hour)
	target := filepath.Join(dir, RecoveryDir, "preserved-1.db")
	require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o700))
	require.NoError(t, WriteSnapshot(ctx, filepath.Join(dir, "medmemo.db"), target, key,
		Manifest{Kind: KindPreserved, RetainUntil: until}))

	for _, at := range []time.Time{until.Add(-time.Second), until.Add(-24 * time.Hour)} {
		require.NoError(t, PurgePreserved(dir, key, at))
		require.FileExists(t, target)
	}
	// a shorter trash period must not shorten the promise
	require.NoError(t, conn.PurgeBackupsBefore(time.Now().Add(time.Hour)))
	require.FileExists(t, target)

	require.NoError(t, PurgePreserved(dir, key, until))
	assert.NoFileExists(t, target)
	assert.NoFileExists(t, target+manifestSuffix)
}

func TestMigrate_InterruptedUpgradeKeepsTheOriginalSnapshot(t *testing.T) {
	ctx := context.Background()
	dir, _, conn := oldDatabase(t)
	original, err := conn.snapshotBeforeUpgrade(ctx)
	require.NoError(t, err)
	require.NoError(t, applyMigrationsUpTo(ctx, conn.DB(), 19)) // stopped half way

	require.NoError(t, conn.Migrate(ctx))

	found, err := filepath.Glob(filepath.Join(dir, "medmemo.db.v*.bak"))
	require.NoError(t, err)
	assert.Equal(t, []string{original}, found)
}

// A snapshot left by a failed upgrade stops being current once the old data has moved on.
func TestMigrate_DoesNotReuseASnapshotOlderThanTheData(t *testing.T) {
	ctx := context.Background()
	dir, _, conn := oldDatabase(t)
	first, err := conn.snapshotBeforeUpgrade(ctx)
	require.NoError(t, err)
	_, err = conn.DB().Exec(`INSERT INTO conversations (id, title, model, created_at, updated_at) VALUES ('later', 't', 'm', 1, 1)`)
	require.NoError(t, err)

	second, err := conn.snapshotBeforeUpgrade(ctx)

	require.NoError(t, err)
	assert.NotEqual(t, first, second)
	assert.True(t, strings.HasPrefix(second, filepath.Join(dir, "medmemo.db.v15-")))
}

func TestNewConnector_DoesNotStartAnEmptyDatabaseOverBackups(t *testing.T) {
	dir, store, conn := oldDatabase(t)
	_, err := conn.snapshotBeforeUpgrade(context.Background())
	require.NoError(t, err)
	require.NoError(t, conn.Close())
	require.NoError(t, os.Remove(filepath.Join(dir, "medmemo.db")))

	_, err = NewSQLCipherConnector(dir, store)

	assert.ErrorIs(t, err, ErrDatabaseMissing)
	assert.NoFileExists(t, filepath.Join(dir, "medmemo.db"))
}
