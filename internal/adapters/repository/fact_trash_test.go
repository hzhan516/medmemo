package repository

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/domain/entity"
	domainRepo "github.com/hzhan516/medmemo/internal/domain/repository"
)

func TestFactTrash_DeletedRecordsAreWithdrawnButRestorable(t *testing.T) {
	ctx := context.Background()
	repo := NewFactRepoSQLite(setupTestConnector(t))
	require.NoError(t, repo.Save(ctx, curationFact("f1", "70公斤", 0.9, entity.FactStatusApproved, "", 0)))
	require.NoError(t, repo.Revise(ctx, curationFact("f1", "72公斤", 0.9, entity.FactStatusApproved, "", 0)))

	require.NoError(t, repo.Trash(ctx, "f1", time.Now()))

	_, err := repo.GetByID(ctx, "f1")
	assert.ErrorIs(t, err, entity.ErrFactNotFound, "a deleted record must leave every read at once")
	deleted, err := repo.ListTrash(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, []string{"f1"}, ids(deleted))

	require.NoError(t, repo.Restore(ctx, "f1"))
	got, err := repo.GetByID(ctx, "f1")
	require.NoError(t, err)
	assert.Equal(t, "72公斤", got.Object)
	history, err := repo.Versions(ctx, "f1")
	require.NoError(t, err)
	assert.Len(t, history, 1)
}

func TestFactTrash_PurgeErasesExpiredRecordsAndTheirHistory(t *testing.T) {
	ctx := context.Background()
	repo := NewFactRepoSQLite(setupTestConnector(t))
	now := time.Now()
	for id, deletedAt := range map[string]time.Time{"expired": now.Add(-domainRepo.TrashRetention - time.Hour), "recent": now} {
		require.NoError(t, repo.Save(ctx, curationFact(id, id, 0.9, entity.FactStatusApproved, "", 0)))
		require.NoError(t, repo.Revise(ctx, curationFact(id, id, 0.9, entity.FactStatusApproved, "", 0)))
		require.NoError(t, repo.Trash(ctx, id, deletedAt))
	}

	require.NoError(t, repo.PurgeTrashBefore(ctx, now.Add(-domainRepo.TrashRetention)))

	deleted, err := repo.ListTrash(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, []string{"recent"}, ids(deleted))
	history, err := repo.Versions(ctx, "expired")
	require.NoError(t, err)
	assert.Empty(t, history)

	require.NoError(t, repo.PurgeTrash(ctx, "recent"))
	history, err = repo.Versions(ctx, "recent")
	require.NoError(t, err)
	assert.Empty(t, history)
	assert.ErrorIs(t, repo.Restore(ctx, "recent"), entity.ErrFactNotFound)
}
