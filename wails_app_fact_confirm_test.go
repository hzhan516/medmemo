package main

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMeasurementTimeDoesNotOverstateFreshness(t *testing.T) {
	now := time.Date(2026, 12, 12, 15, 30, 0, 0, time.UTC)

	today, err := measurementTime("2026-12-12", now)
	require.NoError(t, err)
	assert.Equal(t, now, today)

	earlier, err := measurementTime("2026-12-05", now)
	require.NoError(t, err)
	assert.Equal(t, time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC), earlier)

	_, err = measurementTime("yesterday", now)
	assert.Error(t, err)
}
