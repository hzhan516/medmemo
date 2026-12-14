package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/adapters/repository"
	"github.com/hzhan516/medmemo/internal/application/usecase"
	"github.com/hzhan516/medmemo/internal/infrastructure/database"
)

func knowledgeApp(t *testing.T) *WailsApp {
	t.Helper()
	connector, err := database.NewSQLCipherConnector(t.TempDir(), memoryKeyStore{})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, connector.Close()) })
	require.NoError(t, connector.Migrate(context.Background()))
	repo := repository.NewKnowledgeRepoSQLite(connector)
	importer := usecase.NewKnowledgeImporter(repo, usecase.NewDefaultKnowledgeChunker(), usecase.NewKnowledgeTokenizer(), nil)
	app := &WailsApp{ctx: context.Background(), knowledgeRepo: repo}
	app.knowledgeQueue = usecase.NewKnowledgeImportQueue(importer, readKnowledgeFile)
	return app
}

func TestQueueKnowledgeImports_ReportsEachFileSeparately(t *testing.T) {
	app := knowledgeApp(t)
	good := filepath.Join(t.TempDir(), "good.md")
	require.NoError(t, os.WriteFile(good, []byte("# t\nbody\n"), 0o600))

	results := app.QueueKnowledgeImports([]string{good, "missing.md", "scan.pdf"})

	require.Len(t, results, 3)
	assert.Equal(t, "good.md", results[0].FileName)
	assert.Equal(t, "pending", results[0].Status)
	for _, failed := range results[1:] {
		assert.Equal(t, "error", failed.Status, failed.FileName)
		assert.NotEmpty(t, failed.Error)
	}
	jobs, err := app.ListKnowledgeImports()
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	require.NoError(t, app.CancelKnowledgeImport(jobs[0].JobID))
	jobs, err = app.ListKnowledgeImports()
	require.NoError(t, err)
	assert.Equal(t, "cancelled", jobs[0].Status)
}

func TestReadKnowledgeFile_RefusesFilesOverTheLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "huge.md")
	f, err := os.Create(path)
	require.NoError(t, err)
	require.NoError(t, f.Truncate(maxKnowledgeFileBytes+1))
	require.NoError(t, f.Close())

	_, err = readKnowledgeFile(path)

	assert.ErrorContains(t, err, "100 MB")
}
