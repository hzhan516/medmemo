package repository

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/domain/entity"
	domainRepo "github.com/hzhan516/medmemo/internal/domain/repository"
	"github.com/hzhan516/medmemo/pkg/models"
)

func curationFact(id, object string, confidence float64, status entity.FactStatus, factType entity.FactType, age time.Duration) *entity.ExtractedFact {
	return &entity.ExtractedFact{
		FactID: id, Subject: "用户", Predicate: "记录", Object: object, Confidence: confidence,
		Status: status, FactType: factType, CreatedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Add(-age),
	}
}

func ids(facts []*entity.ExtractedFact) []string {
	out := make([]string, len(facts))
	for i, f := range facts {
		out[i] = f.FactID
	}
	return out
}

func TestFactCuration_ListFiltersAndSorts(t *testing.T) {
	ctx := context.Background()
	repo := NewFactRepoSQLite(setupTestConnector(t))
	require.NoError(t, repo.Save(ctx, curationFact("old-high", "a", 0.9, entity.FactStatusApproved, entity.FactTypeMedication, 2*time.Hour)))
	require.NoError(t, repo.Save(ctx, curationFact("new-low", "b", 0.3, entity.FactStatusPending, entity.FactTypeMedication, 0)))
	require.NoError(t, repo.Save(ctx, curationFact("mid", "c", 0.6, entity.FactStatusApproved, entity.FactTypeAllergy, time.Hour)))

	list := func(q domainRepo.FactQuery) []string {
		got, err := repo.ListFacts(ctx, q)
		require.NoError(t, err)
		return ids(got)
	}
	assert.Equal(t, []string{"new-low", "mid", "old-high"}, list(domainRepo.FactQuery{Limit: 10}))
	assert.Equal(t, []string{"old-high", "mid", "new-low"}, list(domainRepo.FactQuery{SortBy: domainRepo.SortByConfidence, Limit: 10}))
	assert.Equal(t, []string{"new-low", "old-high"}, list(domainRepo.FactQuery{FactType: entity.FactTypeMedication, Limit: 10}))
	assert.Equal(t, []string{"new-low"}, list(domainRepo.FactQuery{Status: entity.FactStatusPending, Limit: 10}))
	assert.Equal(t, []string{"mid"}, list(domainRepo.FactQuery{Limit: 1, Offset: 1}))
}

func TestFactCuration_ReviseKeepsHistoryUntilDeletion(t *testing.T) {
	ctx := context.Background()
	repo := NewFactRepoSQLite(setupTestConnector(t))
	require.NoError(t, repo.Save(ctx, curationFact("f1", "70公斤", 0.9, entity.FactStatusApproved, "", 0)))

	revised := curationFact("f1", "72公斤", 1, entity.FactStatusApproved, entity.FactTypeMeasurement, 0)
	require.NoError(t, repo.Revise(ctx, revised))

	got, err := repo.GetByID(ctx, "f1")
	require.NoError(t, err)
	assert.Equal(t, "72公斤", got.Object)
	assert.Equal(t, entity.FactTypeMeasurement, got.FactType)

	history, err := repo.Versions(ctx, "f1")
	require.NoError(t, err)
	require.Len(t, history, 1)
	assert.Equal(t, "70公斤", history[0].Object)
	assert.Equal(t, 0.9, history[0].Confidence)

	require.NoError(t, repo.Delete(ctx, "f1"))
	history, err = repo.Versions(ctx, "f1")
	require.NoError(t, err)
	assert.Empty(t, history, "deleting a record erases its history")

	assert.ErrorIs(t, repo.Revise(ctx, revised), entity.ErrFactNotFound)
}

func TestFactCuration_SourcesComeFromLiveConversations(t *testing.T) {
	ctx := context.Background()
	connector := setupTestConnector(t)
	repo := NewFactRepoSQLite(connector)
	conversations := NewConversationRepoSQLite(connector)
	dialogues := NewDialogueRepoSQLite(connector)
	require.NoError(t, conversations.Save(ctx, &entity.Conversation{ID: models.ConversationID("c1"), Title: "t", CreatedAt: time.Now(), UpdatedAt: time.Now()}))
	d := entity.NewRawDialogue("c1", entity.RoleUser, "我体重70公斤", "")
	require.NoError(t, dialogues.Insert(ctx, d))
	fact := curationFact("f1", "70公斤", 0.9, entity.FactStatusApproved, "", 0)
	fact.SourceMsgIDs = []string{d.MessageID}
	require.NoError(t, repo.Save(ctx, fact))

	sources, err := repo.Sources(ctx, "f1")
	require.NoError(t, err)
	require.Len(t, sources, 1)
	assert.Equal(t, "我体重70公斤", sources[0].Content)

	require.NoError(t, conversations.Delete(ctx, "c1"))
	sources, err = repo.Sources(ctx, "f1")
	require.NoError(t, err)
	assert.Empty(t, sources)
}
