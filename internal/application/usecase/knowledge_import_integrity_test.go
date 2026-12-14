package usecase

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/internal/domain/repository"
)

func TestKnowledgeChunker_ChunkMarkdownKeepsMultibyteRunesWhole(t *testing.T) {
	text := strings.Repeat("高血压患者应关注血压变化。", 40)
	chunks := NewKnowledgeChunker(50, 10).ChunkMarkdown("t", []byte(text))

	require.Greater(t, len(chunks), 1)
	rebuilt := []rune(chunks[0].Content)
	for _, c := range chunks[1:] {
		require.True(t, utf8.ValidString(c.Content), "chunk %d is not valid UTF-8", c.ChunkIndex)
		assert.LessOrEqual(t, utf8.RuneCountInString(c.Content), 50)
		rebuilt = append(rebuilt, []rune(c.Content)[10:]...)
	}
	assert.Equal(t, text, string(rebuilt), "overlap must be counted in characters")
}

func TestKnowledgeChunker_ChunkJSONLKeepsQuestionWithEveryAnswerPart(t *testing.T) {
	answer := strings.Repeat("可能与多种因素有关。", 30)
	content := `{"question":"头晕是什么原因","answer":"` + answer + `","source":"synthetic"}`

	chunks, err := NewKnowledgeChunker(80, 10).ChunkJSONL([]byte(content))

	require.NoError(t, err)
	require.Greater(t, len(chunks), 1)
	for i, c := range chunks {
		assert.Equal(t, i, c.ChunkIndex)
		assert.True(t, strings.HasPrefix(c.Content, "问：头晕是什么原因\n答："), c.Content)
		assert.JSONEq(t, `{"line":1,"source":"synthetic"}`, c.MetadataJSON)
	}
}

func TestKnowledgeChunker_ChunkJSONLAcceptsNestedQuestionLists(t *testing.T) {
	chunks, err := NewDefaultKnowledgeChunker().ChunkJSONL([]byte(`{"questions":[["什么是感冒","感冒是什么"]],"answers":["一种常见的呼吸道不适。"]}`))

	require.NoError(t, err)
	require.Len(t, chunks, 1)
	assert.Equal(t, "问：什么是感冒\n问：感冒是什么\n答：一种常见的呼吸道不适。", chunks[0].Content)
}

func TestKnowledgeChunker_ChunkJSONLRejectsQuestionWithoutAnswer(t *testing.T) {
	_, err := NewDefaultKnowledgeChunker().ChunkJSONL([]byte(`{"question":"只有问题"}`))
	assert.Error(t, err)
}

func TestKnowledgeChunker_ChunkJSONLReadsLinesOverScannerDefault(t *testing.T) {
	_, err := NewDefaultKnowledgeChunker().ChunkJSONL([]byte(`{"text":"` + strings.Repeat("a", 100_000) + `"}`))
	assert.NoError(t, err)
}

// memoryKnowledgeRepo implements only what ImportFile touches.
type memoryKnowledgeRepo struct {
	repository.KnowledgeRepository
	docs     map[string]*entity.KnowledgeDocument
	failTerm bool
}

func (r *memoryKnowledgeRepo) FindDocumentByChecksum(_ context.Context, sum string) (*entity.KnowledgeDocument, error) {
	for _, d := range r.docs {
		if d.Checksum == sum {
			return d, nil
		}
	}
	return nil, nil
}

func (r *memoryKnowledgeRepo) FindDocument(_ context.Context, id string) (*entity.KnowledgeDocument, error) {
	return r.docs[id], nil
}

func (r *memoryKnowledgeRepo) ListPendingImportJobs(context.Context) ([]*entity.KnowledgeImportJob, error) {
	return nil, nil
}

func (r *memoryKnowledgeRepo) SaveDocument(_ context.Context, d *entity.KnowledgeDocument) error {
	r.docs[d.DocumentID] = d
	return nil
}

func (r *memoryKnowledgeRepo) DeleteDocument(_ context.Context, id string) error {
	delete(r.docs, id)
	return nil
}

func (r *memoryKnowledgeRepo) SaveChunks(context.Context, []*entity.KnowledgeChunk) error { return nil }

func (r *memoryKnowledgeRepo) SaveTerms(context.Context, string, string, map[string]int) error {
	if r.failTerm {
		return errors.New("disk full")
	}
	return nil
}

func (r *memoryKnowledgeRepo) SaveImportJob(context.Context, *entity.KnowledgeImportJob) error {
	return nil
}

func TestKnowledgeImporter_FailedImportCanBeRetried(t *testing.T) {
	repo := &memoryKnowledgeRepo{docs: map[string]*entity.KnowledgeDocument{}, failTerm: true}
	importer := NewKnowledgeImporter(repo, NewDefaultKnowledgeChunker(), NewKnowledgeTokenizer(), nil)
	content := []byte("# 标题\n正文内容")

	_, err := importer.ImportFile(context.Background(), "a.md", content, false)
	require.Error(t, err)
	assert.Empty(t, repo.docs, "a half-imported document must not survive")

	repo.failTerm = false
	job, err := importer.ImportFile(context.Background(), "a.md", content, false)
	require.NoError(t, err)
	assert.Equal(t, entity.KnowledgeImportIndexed, job.Status)
	assert.Len(t, repo.docs, 1)
}

func TestKnowledgeImporter_RejectsContentThatIsNotUTF8(t *testing.T) {
	repo := &memoryKnowledgeRepo{docs: map[string]*entity.KnowledgeDocument{}}
	importer := NewKnowledgeImporter(repo, NewDefaultKnowledgeChunker(), NewKnowledgeTokenizer(), nil)

	_, err := importer.ImportFile(context.Background(), "gbk.md", []byte{0xb8, 0xdf, 0xd1, 0xaa}, false)

	assert.Error(t, err)
	assert.Empty(t, repo.docs)
}
