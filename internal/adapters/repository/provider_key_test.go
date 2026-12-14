package repository

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/infrastructure/database"
	"github.com/hzhan516/medmemo/internal/infrastructure/secret"
)

type emptyStore struct{ written bool }

func (s *emptyStore) Get(string) ([]byte, error) { return nil, secret.ErrNotFound }
func (s *emptyStore) Set(string, []byte) error   { s.written = true; return nil }
func (s *emptyStore) Delete(string) error        { return nil }

func TestProviderRepo_NeverReplacesTheKeyOfStoredSecrets(t *testing.T) {
	store := &fixedKey{}
	conn, err := database.NewSQLCipherConnector(t.TempDir(), store)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	require.NoError(t, conn.Migrate(t.Context()))
	_, err = conn.DB().Exec(`INSERT INTO providers (id, name, api_host, api_key, model_id, created_at, updated_at) VALUES ('p', 'n', 'h', x'0102', 'm', 1, 1)`)
	require.NoError(t, err)
	lost := &emptyStore{}

	_, err = NewProviderRepoSQLite(conn, lost)

	assert.Error(t, err)
	assert.False(t, lost.written)
}

type fixedKey struct{}

func (fixedKey) Get(string) ([]byte, error) { return make([]byte, 32), nil }
func (fixedKey) Set(string, []byte) error   { return nil }
func (fixedKey) Delete(string) error        { return nil }
