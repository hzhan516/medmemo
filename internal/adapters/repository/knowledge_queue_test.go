package repository

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/application/usecase"
	"github.com/hzhan516/medmemo/internal/domain/entity"
)

// largeGuide 生成超过一个批次的合成文档。
func largeGuide(t *testing.T, name string) string {
	t.Helper()
	var b strings.Builder
	for i := range 80 {
		fmt.Fprintf(&b, "# 合成章节%d\n合成内容%d。\n\n", i, i)
	}
	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, []byte(b.String()), 0o600))
	return path
}

func newImportQueue(t *testing.T, read usecase.FileReader) (*usecase.KnowledgeImportQueue, *KnowledgeRepoSQLite) {
	t.Helper()
	repo := NewKnowledgeRepoSQLite(setupTestConnector(t))
	importer := usecase.NewKnowledgeImporter(repo, usecase.NewDefaultKnowledgeChunker(), usecase.NewKnowledgeTokenizer(), nil)
	return usecase.NewKnowledgeImportQueue(importer, read), repo
}

func TestKnowledgeImportQueue_ReportsProgressPerChunk(t *testing.T) {
	ctx := context.Background()
	queue, repo := newImportQueue(t, os.ReadFile)
	job, err := queue.Add(ctx, largeGuide(t, "guide.md"))
	require.NoError(t, err)

	queue.RunPending(ctx)

	got, err := repo.GetImportJob(ctx, job.JobID)
	require.NoError(t, err)
	chunks, err := repo.CountChunks(ctx)
	require.NoError(t, err)
	assert.Equal(t, entity.KnowledgeImportIndexed, got.Status)
	assert.Equal(t, chunks, got.Total)
	assert.Equal(t, chunks, got.Processed)
	assert.Greater(t, chunks, 32)
}

func TestKnowledgeImportQueue_ResumesAfterAnInterruption(t *testing.T) {
	queue, repo := newImportQueue(t, os.ReadFile)
	job, err := queue.Add(context.Background(), largeGuide(t, "guide.md"))
	require.NoError(t, err)

	// 第一批写完后模拟应用退出
	ctx, stop := context.WithCancel(context.Background())
	queue.OnProgress(func(entity.KnowledgeImportJob) { stop() })
	queue.RunPending(ctx)
	partial, err := repo.GetImportJob(context.Background(), job.JobID)
	require.NoError(t, err)
	require.Equal(t, entity.KnowledgeImportPending, partial.Status)
	require.Equal(t, 32, partial.Processed)

	var resumedFrom []int
	queue.OnProgress(func(j entity.KnowledgeImportJob) { resumedFrom = append(resumedFrom, j.Processed) })
	queue.RunPending(context.Background())

	done, err := repo.GetImportJob(context.Background(), job.JobID)
	require.NoError(t, err)
	assert.Equal(t, done.Total, done.Processed)
	assert.Equal(t, 64, resumedFrom[0], "work already stored must not be redone")
}

func TestKnowledgeImportQueue_CancelRemovesThePartialDocument(t *testing.T) {
	ctx := context.Background()
	queue, repo := newImportQueue(t, os.ReadFile)
	job, err := queue.Add(ctx, largeGuide(t, "guide.md"))
	require.NoError(t, err)
	queue.OnProgress(func(j entity.KnowledgeImportJob) { require.NoError(t, queue.Cancel(ctx, j.JobID)) })

	queue.RunPending(ctx)

	got, err := repo.GetImportJob(ctx, job.JobID)
	require.NoError(t, err)
	assert.Equal(t, entity.KnowledgeImportCancelled, got.Status)
	docs, err := repo.ListDocuments(ctx)
	require.NoError(t, err)
	assert.Empty(t, docs)
}

func TestKnowledgeImportQueue_OneBadFileDoesNotStopTheBatch(t *testing.T) {
	ctx := context.Background()
	queue, repo := newImportQueue(t, os.ReadFile)
	bad := filepath.Join(t.TempDir(), "bad.jsonl")
	require.NoError(t, os.WriteFile(bad, []byte("not json"), 0o600))
	first, err := queue.Add(ctx, bad)
	require.NoError(t, err)
	second, err := queue.Add(ctx, largeGuide(t, "good.md"))
	require.NoError(t, err)

	queue.RunPending(ctx)

	failed, err := repo.GetImportJob(ctx, first.JobID)
	require.NoError(t, err)
	assert.Equal(t, entity.KnowledgeImportError, failed.Status)
	assert.NotEmpty(t, failed.ErrorMessage)
	ok, err := repo.GetImportJob(ctx, second.JobID)
	require.NoError(t, err)
	assert.Equal(t, ok.Total, ok.Processed)
}

func TestKnowledgeImportQueue_RefusesAChangedOrUnsupportedFile(t *testing.T) {
	ctx := context.Background()
	queue, repo := newImportQueue(t, os.ReadFile)
	_, err := queue.Add(ctx, filepath.Join(t.TempDir(), "notes.pdf"))
	assert.Error(t, err)

	path := largeGuide(t, "guide.md")
	job, err := queue.Add(ctx, path)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, []byte("# 改过了\n新内容\n"), 0o600))
	queue.RunPending(ctx)

	got, err := repo.GetImportJob(ctx, job.JobID)
	require.NoError(t, err)
	assert.Equal(t, entity.KnowledgeImportError, got.Status)
}

func TestKnowledgeImportQueue_SameContentIsQueuedOnce(t *testing.T) {
	ctx := context.Background()
	read := func(string) ([]byte, error) { return []byte("# t\nbody\n"), nil }
	queue, repo := newImportQueue(t, read)

	first, err := queue.Add(ctx, "a.md")
	require.NoError(t, err)
	second, err := queue.Add(ctx, "b.md")
	require.NoError(t, err)

	assert.Equal(t, first.JobID, second.JobID)
	jobs, err := repo.ListImportJobs(ctx, 10)
	require.NoError(t, err)
	assert.Len(t, jobs, 1)
}

func TestKnowledgeImportQueue_UnreadableFileIsReported(t *testing.T) {
	queue, _ := newImportQueue(t, func(string) ([]byte, error) { return nil, errors.New("too large") })

	_, err := queue.Add(context.Background(), "a.md")

	assert.ErrorContains(t, err, "too large")
}

func TestKnowledgeImportQueue_APanickingFileDoesNotStopTheApp(t *testing.T) {
	ctx := context.Background()
	queued := false // the file is also read when it is added
	queue, repo := newImportQueue(t, func(path string) ([]byte, error) {
		if queued && strings.HasSuffix(path, "broken.md") {
			panic("parser broke")
		}
		return os.ReadFile(path)
	})
	broken := filepath.Join(t.TempDir(), "broken.md")
	require.NoError(t, os.WriteFile(broken, []byte("# broken\n"), 0o600))
	first, err := queue.Add(ctx, broken)
	require.NoError(t, err)
	second, err := queue.Add(ctx, largeGuide(t, "good.md"))
	require.NoError(t, err)

	queued = true
	require.NotPanics(t, func() { queue.RunPending(ctx) })

	failed, err := repo.GetImportJob(ctx, first.JobID)
	require.NoError(t, err)
	assert.Equal(t, entity.KnowledgeImportError, failed.Status)
	ok, err := repo.GetImportJob(ctx, second.JobID)
	require.NoError(t, err)
	assert.Equal(t, entity.KnowledgeImportIndexed, ok.Status)
}
