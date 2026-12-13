package main

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/adapters/repository"
	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/internal/infrastructure/config"
	"github.com/hzhan516/medmemo/internal/infrastructure/database"
	"github.com/hzhan516/medmemo/pkg/models"
)

type memoryKeyStore map[string][]byte

func (m memoryKeyStore) Get(key string) ([]byte, error) {
	if v, ok := m[key]; ok {
		return v, nil
	}
	return nil, os.ErrNotExist
}
func (m memoryKeyStore) Set(key string, value []byte) error { m[key] = value; return nil }
func (m memoryKeyStore) Delete(key string) error            { delete(m, key); return nil }

func curationApp(t *testing.T) (*WailsApp, *repository.FactRepoSQLite) {
	t.Helper()
	connector, err := database.NewSQLCipherConnector(t.TempDir(), memoryKeyStore{})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, connector.Close()) })
	require.NoError(t, connector.Migrate(context.Background()))
	repo := repository.NewFactRepoSQLite(connector)
	app := setupMemoryWailsApp()
	app.factRepo, app.factCurator = repo, repo
	app.auditLogRepo = repository.NewAuditLogRepoSQLite(connector)
	return app, repo
}

func TestUpdateMemory_KeepsHistoryAndDoesNotStoreTheMask(t *testing.T) {
	app, repo := curationApp(t)
	require.NoError(t, repo.Save(context.Background(), &entity.ExtractedFact{
		FactID: "f1", Subject: "用户", Predicate: "电话是", Object: "13800138000",
		Confidence: 0.9, Status: entity.FactStatusApproved, IsSensitive: true, CreatedAt: time.Now(),
	}))
	shown, err := app.GetMemoryByID("f1")
	require.NoError(t, err)

	got, err := app.UpdateMemory("f1", MemoryEdit{
		Subject: shown.Subject, Predicate: shown.Predicate, Object: shown.Object,
		Confidence: 0.5, FactType: "other",
	})

	require.NoError(t, err)
	assert.Equal(t, "other", got.FactType)
	entries, err := app.auditLogRepo.ListByTarget(context.Background(), "fact", "f1", 10)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, entity.AuditActionUpdate, entries[0].Action)
	stored, err := repo.GetByID(context.Background(), "f1")
	require.NoError(t, err)
	assert.Equal(t, "13800138000", stored.Object, "an untouched masked value must keep the original")
	history, err := app.GetMemoryHistory("f1")
	require.NoError(t, err)
	require.Len(t, history, 1)
	assert.Equal(t, shown.Object, history[0].Object, "history is masked like the record")
}

func TestUpdateMemory_RejectsIncompleteOrOutOfRangeInput(t *testing.T) {
	app, repo := curationApp(t)
	require.NoError(t, repo.Save(context.Background(), &entity.ExtractedFact{
		FactID: "f1", Subject: "用户", Predicate: "体重是", Object: "70公斤",
		Confidence: 0.9, Status: entity.FactStatusApproved, CreatedAt: time.Now(),
	}))
	for _, edit := range []MemoryEdit{
		{Subject: "用户", Predicate: "体重是", Object: " ", Confidence: 0.9},
		{Subject: "用户", Predicate: "体重是", Object: "71公斤", Confidence: 1.5},
	} {
		_, err := app.UpdateMemory("f1", edit)
		assert.Error(t, err, "%+v", edit)
	}
}

func TestQueryMemories_FiltersByTypeAndStatus(t *testing.T) {
	app, repo := curationApp(t)
	for id, factType := range map[string]entity.FactType{"a": entity.FactTypeAllergy, "m": entity.FactTypeMedication} {
		require.NoError(t, repo.Save(context.Background(), &entity.ExtractedFact{
			FactID: id, Subject: "用户", Predicate: "记录", Object: id, Confidence: 0.9,
			Status: entity.FactStatusPending, FactType: factType, CreatedAt: time.Now(),
		}))
	}

	items, err := app.QueryMemories(MemoryQuery{FactType: "allergy", Status: "pending"})

	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, "a", items[0].FactID)
}

func TestSourceMessageID_FindsTheUserTurnThatIsBeingExtracted(t *testing.T) {
	connector, err := database.NewSQLCipherConnector(t.TempDir(), memoryKeyStore{})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, connector.Close()) })
	require.NoError(t, connector.Migrate(context.Background()))
	dialogues := repository.NewDialogueRepoSQLite(connector)
	user := entity.NewRawDialogue("c1", entity.RoleUser, "我体重70公斤", "")
	require.NoError(t, dialogues.Insert(context.Background(), user))
	require.NoError(t, dialogues.Insert(context.Background(), entity.NewRawDialogue("c1", entity.RoleAssistant, "我体重70公斤", "")))
	app := &WailsApp{dialogueRepo: dialogues}

	assert.Equal(t, user.MessageID, app.sourceMessageID(context.Background(), "c1", "我体重70公斤"))
	assert.Empty(t, app.sourceMessageID(context.Background(), "c1", "别的话"))
}

func TestDeleteMemory_CanBeUndoneFromTheTrash(t *testing.T) {
	app, repo := curationApp(t)
	require.NoError(t, repo.Save(context.Background(), &entity.ExtractedFact{
		FactID: "f1", Subject: "用户", Predicate: "体重是", Object: "70公斤",
		Confidence: 0.9, Status: entity.FactStatusApproved, CreatedAt: time.Now(),
	}))

	require.NoError(t, app.DeleteMemory("f1"))
	deleted, err := app.GetDeletedMemories()
	require.NoError(t, err)
	require.Len(t, deleted, 1)

	require.NoError(t, app.RestoreMemory("f1"))
	got, err := app.GetMemoryByID("f1")
	require.NoError(t, err)
	assert.Equal(t, "70公斤", got.Object)

	require.NoError(t, app.DeleteMemory("f1"))
	require.NoError(t, app.PurgeMemory("f1"))
	assert.Error(t, app.RestoreMemory("f1"))
}

func TestMemoryTrashDays_DecideWhenDeletedRecordsAreErased(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	app, repo := curationApp(t)
	app.config = &models.AppConfig{MemoryTrashDays: 30}
	require.NoError(t, repo.Save(context.Background(), &entity.ExtractedFact{
		FactID: "f1", Subject: "用户", Predicate: "体重是", Object: "70公斤",
		Confidence: 0.9, Status: entity.FactStatusApproved, CreatedAt: time.Now(),
	}))
	require.NoError(t, repo.Trash(context.Background(), "f1", time.Now().AddDate(0, 0, -10)))

	deleted, err := app.GetDeletedMemories()
	require.NoError(t, err)
	assert.Len(t, deleted, 1, "10 days old survives a 30-day window")

	require.NoError(t, app.SetMemoryTrashDays(7))
	deleted, err = app.GetDeletedMemories()
	require.NoError(t, err)
	assert.Empty(t, deleted)
	assert.Equal(t, 7, app.GetMemoryTrashDays())
	for _, days := range []int{0, 366} {
		assert.Error(t, app.SetMemoryTrashDays(days), "%d", days)
	}
}

func TestMemoryRecallLimit_IsValidatedAndKept(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	app, _ := curationApp(t)

	assert.Equal(t, 3, app.GetMemoryRecallLimit())
	require.NoError(t, app.SetMemoryRecallLimit(2))
	assert.Equal(t, 2, app.GetMemoryRecallLimit())
	for _, limit := range []int{0, 4} {
		assert.Error(t, app.SetMemoryRecallLimit(limit), "%d", limit)
	}

	cfg, err := config.NewLoader("", models.ChannelBeta).Load()
	require.NoError(t, err)
	assert.Equal(t, 2, cfg.MemoryRecallLimit, "the choice survives a restart")
}
