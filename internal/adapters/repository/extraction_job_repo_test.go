package repository

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/pkg/models"
)

func TestExtractionJobRepo_LifecycleAndConversationDeletion(t *testing.T) {
	ctx := context.Background()
	connector := setupTestConnector(t)
	facts := NewFactRepoSQLite(connector)
	conversations := NewConversationRepoSQLite(connector)
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)

	for _, id := range []string{"c1", "c2"} {
		require.NoError(t, conversations.Save(ctx, &entity.Conversation{ID: models.ConversationID(id), Title: id, CreatedAt: now, UpdatedAt: now}))
		job := entity.ExtractionJob{JobID: "m-" + id, ConversationID: id, Content: "synthetic", ProviderID: "p", CreatedAt: now, NextAttemptAt: now}
		require.NoError(t, facts.AddExtractionJob(ctx, job))
		require.NoError(t, facts.AddExtractionJob(ctx, job), "redelivery is ignored")
	}

	due, err := facts.DueExtractionJobs(ctx, now)
	require.NoError(t, err)
	require.Len(t, due, 2)

	failed := due[0]
	failed.Attempts, failed.Dead, failed.LastError = 4, true, "boom"
	require.NoError(t, facts.UpdateExtractionJob(ctx, failed))
	dead, err := facts.CountExtractionJobs(ctx, true)
	require.NoError(t, err)
	assert.Equal(t, 1, dead)
	require.NoError(t, facts.ReviveExtractionJobs(ctx))
	due, err = facts.DueExtractionJobs(ctx, now)
	require.NoError(t, err)
	require.Len(t, due, 2)
	assert.Zero(t, due[0].Attempts)

	require.NoError(t, conversations.Delete(ctx, "c1"))
	due, err = facts.DueExtractionJobs(ctx, now)
	require.NoError(t, err)
	require.Len(t, due, 1, "deleting a conversation removes its queued text")
	assert.Equal(t, "c2", due[0].ConversationID)

	require.NoError(t, facts.DeleteExtractionJob(ctx, due[0].JobID))
	pending, err := facts.CountExtractionJobs(ctx, false)
	require.NoError(t, err)
	assert.Zero(t, pending)
}
