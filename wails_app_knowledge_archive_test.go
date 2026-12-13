package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/adapters/repository"
	"github.com/hzhan516/medmemo/internal/application/usecase"
	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/internal/infrastructure/database"
	"github.com/hzhan516/medmemo/pkg/models"
)

// versionedEmbedder returns a vector that identifies the model version that made it.
type versionedEmbedder struct {
	version atomic.Int32
	delay   time.Duration
	broken  atomic.Bool
}

func (e *versionedEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	time.Sleep(e.delay)
	if e.broken.Load() {
		return nil, assert.AnError
	}
	out := make([][]float32, len(texts))
	for i := range out {
		out[i] = []float32{float32(e.version.Load()), 1}
	}
	return out, nil
}

func (e *versionedEmbedder) EmbedSingle(ctx context.Context, text string) ([]float32, error) {
	out, err := e.Embed(ctx, []string{text})
	if err != nil {
		return nil, err
	}
	return out[0], nil
}

func (e *versionedEmbedder) ModelVersion() string {
	return fmt.Sprintf("test-v%d", e.version.Load())
}
func (e *versionedEmbedder) IsAvailable() bool { return true }

func archiveApp(t *testing.T) (*WailsApp, *versionedEmbedder) {
	t.Helper()
	app := knowledgeApp(t)
	repo := app.knowledgeRepo.(*repository.KnowledgeRepoSQLite)
	embedder := &versionedEmbedder{}
	embedder.version.Store(1)
	app.knowledgeImporter = usecase.NewKnowledgeImporter(repo, usecase.NewDefaultKnowledgeChunker(), usecase.NewKnowledgeTokenizer(), embedder)
	app.knowledgeMaintenance = usecase.NewKnowledgeMaintenance(repo, usecase.NewKnowledgeTokenizer(), embedder)
	return app, embedder
}

func importNote(t *testing.T, app *WailsApp, name, body string) {
	t.Helper()
	_, err := app.knowledgeImporter.ImportFile(context.Background(), name+".md", []byte("# "+name+"\n\n"+body+"\n"), false)
	require.NoError(t, err)
}

func exported(t *testing.T, app *WailsApp) entity.KnowledgeArchive {
	t.Helper()
	path := filepath.Join(t.TempDir(), "out.json")
	require.NoError(t, app.exportKnowledgeTo(context.Background(), path))
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "the export holds health notes in clear text")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var archive entity.KnowledgeArchive
	require.NoError(t, json.Unmarshal(data, &archive))
	return archive
}

func titles(a entity.KnowledgeArchive) []string {
	var out []string
	for _, d := range a.Documents {
		out = append(out, d.Document.Title)
	}
	return out
}

func matches(t *testing.T, app *WailsApp, term string) int {
	t.Helper()
	found, err := app.knowledgeRepo.SearchKeyword(context.Background(), []string{term}, 10)
	require.NoError(t, err)
	return len(found)
}

func TestExportKnowledge_HasWholeDocumentsAndVectors(t *testing.T) {
	app, _ := archiveApp(t)
	importNote(t, app, "salt", "控制食盐摄入")

	archive := exported(t, app)

	assert.Equal(t, "medmemo-knowledge", archive.Format)
	require.Len(t, archive.Documents, 1)
	doc := archive.Documents[0]
	assert.Equal(t, "salt", doc.Document.Title)
	require.NotEmpty(t, doc.Chunks)
	assert.Contains(t, doc.Chunks[0].Content, "控制食盐摄入")
	require.NotNil(t, doc.Chunks[0].Embedding)
	assert.Equal(t, "test-v1", doc.Chunks[0].Embedding.ModelVersion)
	assert.Equal(t, []float32{1, 1}, doc.Chunks[0].Embedding.Vector)
}

func TestKnowledgeSnapshots_RestoreAnEarlierStateAndKeepTheReplacedOne(t *testing.T) {
	app, _ := archiveApp(t)
	importNote(t, app, "salt", "控制食盐摄入")
	first, err := app.CreateKnowledgeSnapshot("第一版")
	require.NoError(t, err)
	before := exported(t, app)

	require.NoError(t, app.DeleteKnowledgeDocument(before.Documents[0].Document.DocumentID))
	importNote(t, app, "sleep", "规律作息")
	require.NoError(t, app.RestoreKnowledgeSnapshot(first.ID))

	assert.Equal(t, before.Documents, exported(t, app).Documents)
	assert.Positive(t, matches(t, app, "食盐"))
	assert.Zero(t, matches(t, app, "作息"))
	list, err := app.ListKnowledgeSnapshots()
	require.NoError(t, err)
	require.Len(t, list, 2, "the replaced state is saved before restoring")
	assert.Equal(t, "第一版", list[1].Note)
	assert.Equal(t, 1, list[1].Documents)

	require.NoError(t, app.RestoreKnowledgeSnapshot(list[0].ID))
	assert.Equal(t, []string{"sleep"}, titles(exported(t, app)))

	require.NoError(t, app.DeleteKnowledgeSnapshot(first.ID))
	assert.Error(t, app.RestoreKnowledgeSnapshot(first.ID))
}

func TestKnowledgeSnapshots_RestoreWaitsForImports(t *testing.T) {
	app, _ := archiveApp(t)
	snapshot, err := app.CreateKnowledgeSnapshot("")
	require.NoError(t, err)
	_, err = app.knowledgeImporter.Enqueue(context.Background(), "later.md", []byte("# later\n"), false)
	require.NoError(t, err)

	assert.ErrorContains(t, app.RestoreKnowledgeSnapshot(snapshot.ID), "import")
}

func TestRebuildKnowledgeIndex_KeepsAnsweringAndSwapsBothIndexes(t *testing.T) {
	app, embedder := archiveApp(t)
	importNote(t, app, "salt", "控制食盐摄入")
	repo := app.knowledgeRepo.(*repository.KnowledgeRepoSQLite)
	doc := exported(t, app).Documents[0]
	outdated := usecase.NewKnowledgeTokenizer().Tokenize(doc.Chunks[0].Content)
	outdated["陈旧词"] = 1
	require.NoError(t, repo.SaveTerms(context.Background(), doc.Chunks[0].ChunkID, doc.Document.DocumentID, outdated))
	require.Positive(t, matches(t, app, "食盐"))
	embedder.version.Store(2)
	embedder.delay = 50 * time.Millisecond

	var rebuilding sync.WaitGroup
	var done atomic.Bool
	rebuilding.Go(func() {
		defer done.Store(true)
		count, err := app.RebuildKnowledgeIndex()
		assert.NoError(t, err)
		assert.Positive(t, count)
	})
	for !done.Load() {
		assert.Positive(t, matches(t, app, "食盐"), "search must keep working during a rebuild")
	}
	rebuilding.Wait()

	assert.Zero(t, matches(t, app, "陈旧词"))
	chunk := exported(t, app).Documents[0].Chunks[0]
	assert.Equal(t, "test-v2", chunk.Embedding.ModelVersion)
}

func TestRebuildKnowledgeIndex_LeavesTheOldIndexWhenVectorsFail(t *testing.T) {
	app, embedder := archiveApp(t)
	importNote(t, app, "salt", "控制食盐摄入")
	before := exported(t, app)
	embedder.version.Store(2)
	embedder.broken.Store(true)

	_, err := app.RebuildKnowledgeIndex()

	assert.Error(t, err)
	assert.Equal(t, before.Documents, exported(t, app).Documents)
	assert.Positive(t, matches(t, app, "食盐"))
}

// A write that outgrows the page cache takes an exclusive lock until commit, so
// one-chunk fixtures cannot show whether searches are really uninterrupted.
func TestKnowledgeMaintenance_SearchStaysResponsiveOnALargeBase(t *testing.T) {
	app, _ := archiveApp(t)
	repo := app.knowledgeRepo.(*repository.KnowledgeRepoSQLite)
	tokenizer := usecase.NewKnowledgeTokenizer()
	now := time.Now()
	doc := entity.ArchivedDocument{Document: entity.KnowledgeDocument{DocumentID: "big", Title: "big", SourceType: entity.KnowledgeSourceMarkdown, Checksum: "big", CreatedAt: now, UpdatedAt: now}}
	var index []entity.ChunkIndexEntry
	for i := range 4000 {
		var body strings.Builder
		body.WriteString("食盐 ")
		for j := range 40 {
			fmt.Fprintf(&body, "w%dx%d ", i, j)
		}
		id := fmt.Sprintf("big-%d", i)
		doc.Chunks = append(doc.Chunks, entity.ArchivedChunk{ChunkID: id, ChunkIndex: i, Content: body.String(), CreatedAt: now})
		index = append(index, entity.ChunkIndexEntry{ChunkID: id, DocumentID: "big", Terms: tokenizer.Tokenize(body.String())})
	}
	require.NoError(t, repo.ReplaceArchive(context.Background(), []entity.ArchivedDocument{doc}, index))
	snapshot, err := app.CreateKnowledgeSnapshot("large")
	require.NoError(t, err)

	for name, operation := range map[string]func() error{
		"rebuild": func() error { _, err := app.RebuildKnowledgeIndex(); return err },
		"restore": func() error { return app.RestoreKnowledgeSnapshot(snapshot.ID) },
	} {
		var done atomic.Bool
		var running sync.WaitGroup
		running.Go(func() {
			defer done.Store(true)
			assert.NoError(t, operation(), name)
		})
		var slowest, slowestWrite time.Duration
		for !done.Load() {
			start := time.Now()
			_, err := app.ListKnowledgeDocuments()
			require.NoError(t, err, name)
			slowest = max(slowest, time.Since(start))
			// 对话与记忆的保存和整库操作共用一把写锁，超过 busy_timeout 会直接失败。
			start = time.Now()
			require.NoError(t, repo.SaveImportJob(context.Background(), &entity.KnowledgeImportJob{
				JobID: "probe", Status: entity.KnowledgeImportIndexed, CreatedAt: now, UpdatedAt: now,
			}), "%s blocked writers past the busy timeout", name)
			slowestWrite = max(slowestWrite, time.Since(start))
			time.Sleep(5 * time.Millisecond)
		}
		running.Wait()
		assert.Less(t, slowest, 2*time.Second, "%s blocked readers", name)
		t.Logf("%s: slowest read %s, slowest write %s", name, slowest, slowestWrite)
	}
}

func TestKnowledgeAPI_ReportsStorageFailures(t *testing.T) {
	connector, err := database.NewSQLCipherConnector(t.TempDir(), memoryKeyStore{})
	require.NoError(t, err)
	require.NoError(t, connector.Migrate(context.Background()))
	repo := repository.NewKnowledgeRepoSQLite(connector)
	app := &WailsApp{ctx: context.Background(), knowledgeRepo: repo,
		knowledgeMaintenance: usecase.NewKnowledgeMaintenance(repo, usecase.NewKnowledgeTokenizer(), nil)}
	require.NoError(t, connector.Close())
	target := filepath.Join(t.TempDir(), "out.json")

	calls := map[string]func() error{
		"documents":       func() error { _, err := app.ListKnowledgeDocuments(); return err },
		"imports":         func() error { _, err := app.ListKnowledgeImports(); return err },
		"delete document": func() error { return app.DeleteKnowledgeDocument("d") },
		"empty id":        func() error { return app.DeleteKnowledgeDocument("") },
		"export":          func() error { return app.exportKnowledgeTo(context.Background(), target) },
		"create":          func() error { _, err := app.CreateKnowledgeSnapshot(""); return err },
		"list":            func() error { _, err := app.ListKnowledgeSnapshots(); return err },
		"restore":         func() error { return app.RestoreKnowledgeSnapshot("s") },
		"delete":          func() error { return app.DeleteKnowledgeSnapshot("s") },
		"rebuild":         func() error { _, err := app.RebuildKnowledgeIndex(); return err },
	}

	for name, call := range calls {
		assert.Error(t, call(), name)
	}
	assert.NoFileExists(t, target, "a failed export must not leave a file behind")
}

func TestExportKnowledge_KeepsTheOldFileWhenTheFolderIsUnwritable(t *testing.T) {
	app, _ := archiveApp(t)

	err := app.exportKnowledgeTo(context.Background(), filepath.Join(t.TempDir(), "missing", "out.json"))

	assert.ErrorContains(t, err, "create export file")
}

func TestSweepExpiredData_RemovesSnapshotsPastTheTrashRetention(t *testing.T) {
	app, _ := archiveApp(t)
	app.config = &models.AppConfig{MemoryTrashDays: 7}
	repo := app.knowledgeRepo.(*repository.KnowledgeRepoSQLite)
	for id, age := range map[string]int{"expired": 8, "kept": 6} {
		require.NoError(t, repo.SaveSnapshot(context.Background(),
			entity.KnowledgeSnapshot{ID: id, CreatedAt: time.Now().AddDate(0, 0, -age)}, []byte("x")))
	}

	app.sweepExpiredData(context.Background())

	list, err := app.ListKnowledgeSnapshots()
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "kept", list[0].ID)
}
