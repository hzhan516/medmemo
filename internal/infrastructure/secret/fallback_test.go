package secret

import (
	"os"
	"testing"

	"github.com/99designs/keyring"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A fallback that exists but cannot be read is a read failure, never "no key yet".
func TestKeyringStore_UnreadableFallbackIsNotNotFound(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	files, err := NewFileStore()
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(files.filePath("k"), []byte("corrupted"), 0o600))
	store := &KeyringStore{ring: keyring.NewArrayKeyring(nil)}

	_, err = store.Get("k")

	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrNotFound)
	_, err = store.Get("absent")
	assert.ErrorIs(t, err, ErrNotFound)
}
