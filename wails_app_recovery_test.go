package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The reader receives the database key, so only the installed package may supply it.
func TestReaderDir_ComesFromTheInstallationOnly(t *testing.T) {
	install, elsewhere := t.TempDir(), t.TempDir()
	shipped := filepath.Join(install, "resources", "readback", "linux")
	planted := filepath.Join(elsewhere, "resources", "readback", "linux")
	require.NoError(t, os.MkdirAll(shipped, 0o755))
	require.NoError(t, os.MkdirAll(planted, 0o755))
	t.Setenv("MEDMEMO_RESOURCE_DIR", filepath.Join(elsewhere, "resources"))
	t.Chdir(elsewhere)

	assert.Equal(t, shipped, readerDir(filepath.Join(install, "MedMemo"), "linux"))
	assert.NotContains(t, readerDir(filepath.Join(elsewhere, "bin", "MedMemo"), "linux"), elsewhere+"/resources")
}
