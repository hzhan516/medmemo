package main

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/adapters/repository"
	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/internal/infrastructure/database"
)

func TestSubmitExtraction_PersistsJobAndReportsItAsFailedWhenDead(t *testing.T) {
	ctx := context.Background()
	connector, err := database.NewSQLCipherConnector(t.TempDir(), memoryKeyStore{})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, connector.Close()) })
	require.NoError(t, connector.Migrate(ctx))
	repo := repository.NewFactRepoSQLite(connector)

	app := setupMemoryWailsApp()
	app.extractionRepo = repo
	app.extractionQueue = app.newExtractionQueue(repo)

	now := time.Now()
	app.submitExtraction(ctx, entity.ExtractionJob{JobID: "m1", ConversationID: "c1", Content: "synthetic", ProviderID: "p"})
	due, err := repo.DueExtractionJobs(ctx, now.Add(time.Minute))
	require.NoError(t, err)
	require.Len(t, due, 1)

	dead := due[0]
	dead.Dead = true
	require.NoError(t, repo.UpdateExtractionJob(ctx, dead))
	stats, err := app.GetMemoryStats()
	require.NoError(t, err)
	assert.EqualValues(t, 1, stats.Failed)

	require.NoError(t, app.RetryFailedExtractions())
	stats, err = app.GetMemoryStats()
	require.NoError(t, err)
	assert.Zero(t, stats.Failed)
}
