package filelock

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAcquire_RecoveryExcludesRunningInstances(t *testing.T) {
	dir := t.TempDir()
	first, err := Acquire(dir, Shared)
	require.NoError(t, err)
	// an updater starts the new version before the old one has exited
	second, err := Acquire(dir, Shared)
	require.NoError(t, err)

	_, err = Acquire(dir, Exclusive)
	assert.ErrorIs(t, err, ErrHeld)

	require.NoError(t, first())
	require.NoError(t, second())
	recovery, err := Acquire(dir, Exclusive)
	require.NoError(t, err)
	_, err = Acquire(dir, Shared)
	assert.ErrorIs(t, err, ErrHeld)
	require.NoError(t, recovery())
}
