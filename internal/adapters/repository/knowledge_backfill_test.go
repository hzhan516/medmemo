package repository

import (
	"context"
	"testing"

	"github.com/hzhan516/medmemo/internal/application/usecase"
	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBackfillEmbeddings_VectorisesKnowledgeImportedWithoutAModel(t *testing.T) {
	repo, cleanup := newTestKnowledgeRepo(t)
	defer cleanup()
	ctx := context.Background()
	chunker, tokenizer := usecase.NewKnowledgeChunker(512, 32), usecase.NewKnowledgeTokenizer()
	_, err := usecase.NewKnowledgeImporter(repo, chunker, tokenizer, nil).ImportFile(ctx, "a.md", []byte("# 睡眠\n\n规律作息有助于睡眠。"), false)
	require.NoError(t, err)
	vec := []float32{1, 0, 0}
	// 旧模型留下的其它维度向量不能与当前查询向量混算
	require.NoError(t, repo.SaveDocument(ctx, &entity.KnowledgeDocument{DocumentID: "old", Title: "old", SourceType: entity.KnowledgeSourceMarkdown}))
	require.NoError(t, repo.SaveChunks(ctx, []*entity.KnowledgeChunk{{ChunkID: "old-0", DocumentID: "old", Content: "旧内容"}}))
	require.NoError(t, repo.SaveEmbedding(ctx, "old-0", "previous-model", 2, []float32{1, 0}))

	added, err := usecase.NewKnowledgeImporter(repo, chunker, tokenizer, &staticEmbeddingSvc{vec: vec}).BackfillEmbeddings(ctx)

	require.NoError(t, err)
	assert.Equal(t, 2, added)
	results, err := repo.SearchVector(ctx, vec, 10)
	require.NoError(t, err)
	assert.Len(t, results, 2)
	jobs, err := repo.ListImportJobs(ctx, 10)
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	assert.Equal(t, entity.KnowledgeImportIndexed, jobs[0].Status)
}
