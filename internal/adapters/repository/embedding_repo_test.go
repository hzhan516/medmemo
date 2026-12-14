package repository

import (
	"context"
	"fmt"
	"testing"

	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/internal/infrastructure/database"
	"github.com/hzhan516/medmemo/pkg/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupEmbeddingTestDB(t *testing.T) (*EmbeddingRepoSQLite, *FactRepoSQLite, func()) {
	t.Helper()
	tmpDir := t.TempDir()
	connector, err := database.NewSQLCipherConnector(tmpDir, testKeyStore)
	require.NoError(t, err)

	ctx := context.Background()
	err = connector.Migrate(ctx)
	require.NoError(t, err)

	embeddingRepo := NewEmbeddingRepoSQLite(connector)
	factRepo := NewFactRepoSQLite(connector)
	cleanup := func() {
		_ = connector.Close()
	}
	return embeddingRepo, factRepo, cleanup
}

func TestEmbeddingRepo_SaveAndGet(t *testing.T) {
	repo, factRepo, cleanup := setupEmbeddingTestDB(t)
	defer cleanup()
	ctx := context.Background()

	// 先插入事实（外键约束）
	f := entity.NewExtractedFact("用户", "患有", "头痛", 0.8, []string{"msg_001"})
	f.FactID = "fact_e1"
	require.NoError(t, factRepo.Save(ctx, f))

	vector := make([]float32, entity.EmbeddingDimension)
	for i := range vector {
		vector[i] = float32(i) * 0.001
	}
	e := entity.NewSemanticEmbedding("fact_e1", vector, models.CurrentEmbeddingVersion)
	err := repo.Save(ctx, e)
	require.NoError(t, err)

	got, err := repo.GetByFactID(ctx, "fact_e1")
	require.NoError(t, err)
	assert.Equal(t, e.EmbeddingID, got.EmbeddingID)
	assert.Equal(t, "fact_e1", got.FactID)
	assert.Equal(t, entity.EmbeddingDimension, len(got.Vector))
	assert.Equal(t, models.CurrentEmbeddingVersion, got.ModelVersion)
	assert.Equal(t, vector, got.Vector)
}

func TestEmbeddingRepo_Save_DuplicateFactID_Idempotent(t *testing.T) {
	repo, factRepo, cleanup := setupEmbeddingTestDB(t)
	defer cleanup()
	ctx := context.Background()

	f := entity.NewExtractedFact("用户", "患有", "头痛", 0.8, []string{"msg_001"})
	f.FactID = "fact_emb_dup"
	require.NoError(t, factRepo.Save(ctx, f))

	vector1 := make([]float32, entity.EmbeddingDimension)
	vector1[0] = 1
	e1 := entity.NewSemanticEmbedding("fact_emb_dup", vector1, models.CurrentEmbeddingVersion)
	require.NoError(t, repo.Save(ctx, e1))

	vector2 := make([]float32, entity.EmbeddingDimension)
	vector2[1] = 1
	e2 := entity.NewSemanticEmbedding("fact_emb_dup", vector2, models.CurrentEmbeddingVersion)
	require.NoError(t, repo.Save(ctx, e2))

	got, err := repo.GetByFactID(ctx, "fact_emb_dup")
	require.NoError(t, err)
	assert.Equal(t, e1.EmbeddingID, got.EmbeddingID)
	assert.Equal(t, vector1, got.Vector)
}

func TestEmbeddingRepo_Save_DuplicateEmbeddingIDDifferentFact_ReturnsError(t *testing.T) {
	repo, factRepo, cleanup := setupEmbeddingTestDB(t)
	defer cleanup()
	ctx := context.Background()

	f1 := entity.NewExtractedFact("用户", "患有", "头痛", 0.8, []string{"msg_001"})
	f1.FactID = "fact_emb_id_1"
	require.NoError(t, factRepo.Save(ctx, f1))

	f2 := entity.NewExtractedFact("用户", "患有", "腹痛", 0.8, []string{"msg_002"})
	f2.FactID = "fact_emb_id_2"
	require.NoError(t, factRepo.Save(ctx, f2))

	vector1 := make([]float32, entity.EmbeddingDimension)
	vector1[0] = 1
	e1 := entity.NewSemanticEmbedding("fact_emb_id_1", vector1, models.CurrentEmbeddingVersion)
	require.NoError(t, repo.Save(ctx, e1))

	vector2 := make([]float32, entity.EmbeddingDimension)
	vector2[1] = 1
	e2 := entity.NewSemanticEmbedding("fact_emb_id_2", vector2, models.CurrentEmbeddingVersion)
	e2.EmbeddingID = e1.EmbeddingID

	err := repo.Save(ctx, e2)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to save embedding")
}

func TestEmbeddingRepo_GetByFactID_NotFound(t *testing.T) {
	repo, _, cleanup := setupEmbeddingTestDB(t)
	defer cleanup()
	ctx := context.Background()

	_, err := repo.GetByFactID(ctx, "nonexistent")
	assert.ErrorIs(t, err, entity.ErrEmbeddingNotFound)
}

func TestEmbeddingRepo_DeleteByFactID(t *testing.T) {
	repo, factRepo, cleanup := setupEmbeddingTestDB(t)
	defer cleanup()
	ctx := context.Background()

	f := entity.NewExtractedFact("用户", "患有", "头痛", 0.8, []string{"msg_002"})
	f.FactID = "fact_e2"
	require.NoError(t, factRepo.Save(ctx, f))

	vector := make([]float32, entity.EmbeddingDimension)
	e := entity.NewSemanticEmbedding("fact_e2", vector, models.CurrentEmbeddingVersion)
	require.NoError(t, repo.Save(ctx, e))

	err := repo.DeleteByFactID(ctx, "fact_e2")
	require.NoError(t, err)

	_, err = repo.GetByFactID(ctx, "fact_e2")
	assert.ErrorIs(t, err, entity.ErrEmbeddingNotFound)
}

func TestEmbeddingRepo_ForeignKeyCascade(t *testing.T) {
	repo, factRepo, cleanup := setupEmbeddingTestDB(t)
	defer cleanup()
	ctx := context.Background()

	f := entity.NewExtractedFact("用户", "患有", "头痛", 0.8, []string{"msg_003"})
	f.FactID = "fact_e3"
	require.NoError(t, factRepo.Save(ctx, f))

	vector := make([]float32, entity.EmbeddingDimension)
	e := entity.NewSemanticEmbedding("fact_e3", vector, models.CurrentEmbeddingVersion)
	require.NoError(t, repo.Save(ctx, e))

	// 删除事实，外键级联删除嵌入
	err := factRepo.Delete(ctx, "fact_e3")
	require.NoError(t, err)

	_, err = repo.GetByFactID(ctx, "fact_e3")
	assert.ErrorIs(t, err, entity.ErrEmbeddingNotFound)
}

func TestEmbeddingRepo_SearchSimilar(t *testing.T) {
	repo, factRepo, cleanup := setupEmbeddingTestDB(t)
	defer cleanup()
	ctx := context.Background()

	// 准备 4 个事实，每个关联不同方向的向量
	facts := []*entity.ExtractedFact{
		entity.NewExtractedFact("用户", "患有", "A", 0.8, []string{"m1"}),
		entity.NewExtractedFact("用户", "患有", "B", 0.8, []string{"m2"}),
		entity.NewExtractedFact("用户", "患有", "C", 0.8, []string{"m3"}),
		entity.NewExtractedFact("用户", "患有", "D", 0.8, []string{"m4"}),
	}
	for i, f := range facts {
		f.FactID = fmt.Sprintf("fact_sim_%d", i)
		require.NoError(t, factRepo.Save(ctx, f))
	}

	// v1: [1, 0, 0, ...] — 与 query 完全一致
	v1 := make([]float32, entity.EmbeddingDimension)
	v1[0] = 1.0

	// v2: [0.9, 0.1, 0, ...] — 高度相似
	v2 := make([]float32, entity.EmbeddingDimension)
	v2[0] = 0.9
	v2[1] = 0.1

	// v3: [0, 1, 0, ...] — 正交
	v3 := make([]float32, entity.EmbeddingDimension)
	v3[1] = 1.0

	// v4: [-1, 0, 0, ...] — 相反
	v4 := make([]float32, entity.EmbeddingDimension)
	v4[0] = -1.0

	vectors := [][]float32{v1, v2, v3, v4}
	for i, v := range vectors {
		e := entity.NewSemanticEmbedding(facts[i].FactID, v, models.CurrentEmbeddingVersion)
		require.NoError(t, repo.Save(ctx, e))
	}

	// query: [1, 0, 0, ...]
	query := make([]float32, entity.EmbeddingDimension)
	query[0] = 1.0

	// topK=2，应返回 v1、v2（按相似度降序）
	results, err := repo.SearchSimilar(ctx, query, 2)
	require.NoError(t, err)
	require.Len(t, results, 2)
	assert.Equal(t, "fact_sim_0", results[0].FactID) // v1 最相似
	assert.InDelta(t, 1.0, results[0].Similarity, 0.001)
	assert.Equal(t, "fact_sim_1", results[1].FactID) // v2 次相似
	assert.Greater(t, results[0].Similarity, results[1].Similarity)

	// topK=10，应返回全部 4 个，顺序为 v1 > v2 > v3 > v4
	results, err = repo.SearchSimilar(ctx, query, 10)
	require.NoError(t, err)
	require.Len(t, results, 4)
	assert.Equal(t, "fact_sim_0", results[0].FactID)
	assert.Equal(t, "fact_sim_1", results[1].FactID)
	assert.Equal(t, "fact_sim_2", results[2].FactID)
	assert.Equal(t, "fact_sim_3", results[3].FactID)
	// 验证相似度单调递减
	for i := 1; i < len(results); i++ {
		assert.GreaterOrEqual(t, results[i-1].Similarity, results[i].Similarity)
	}
}

func TestEmbeddingRepo_SearchSimilar_EmptyResult(t *testing.T) {
	repo, _, cleanup := setupEmbeddingTestDB(t)
	defer cleanup()
	ctx := context.Background()

	query := make([]float32, entity.EmbeddingDimension)
	query[0] = 1.0

	results, err := repo.SearchSimilar(ctx, query, 5)
	require.NoError(t, err)
	assert.Empty(t, results)
}

func TestEmbeddingRepo_SearchSimilarFiltered(t *testing.T) {
	repo, factRepo, cleanup := setupEmbeddingTestDB(t)
	defer cleanup()
	ctx := context.Background()

	facts := []*entity.ExtractedFact{
		entity.NewExtractedFact("用户", "患有", "A", 0.8, []string{"m1"}),
		entity.NewExtractedFact("用户", "患有", "B", 0.8, []string{"m2"}),
	}
	for i, f := range facts {
		f.FactID = fmt.Sprintf("fact_filt_%d", i)
		require.NoError(t, factRepo.Save(ctx, f))
	}

	// fact_0: 当前版本
	v0 := make([]float32, entity.EmbeddingDimension)
	v0[0] = 1.0
	e0 := entity.NewSemanticEmbedding(facts[0].FactID, v0, models.CurrentEmbeddingVersion)
	require.NoError(t, repo.Save(ctx, e0))

	// fact_1: 旧版本
	v1 := make([]float32, entity.EmbeddingDimension)
	v1[0] = 1.0
	e1 := entity.NewSemanticEmbedding(facts[1].FactID, v1, "old-version")
	require.NoError(t, repo.Save(ctx, e1))

	query := make([]float32, entity.EmbeddingDimension)
	query[0] = 1.0

	// 过滤当前版本应只返回 fact_0
	results, err := repo.SearchSimilarFiltered(ctx, query, 10, models.CurrentEmbeddingVersion)
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, facts[0].FactID, results[0].FactID)

	// 空版本应返回全部
	results, err = repo.SearchSimilarFiltered(ctx, query, 10, "")
	require.NoError(t, err)
	require.Len(t, results, 2)
}

func TestEmbeddingRepo_CountByVersionNot(t *testing.T) {
	repo, factRepo, cleanup := setupEmbeddingTestDB(t)
	defer cleanup()
	ctx := context.Background()

	facts := []*entity.ExtractedFact{
		entity.NewExtractedFact("用户", "患有", "A", 0.8, []string{"m1"}),
		entity.NewExtractedFact("用户", "患有", "B", 0.8, []string{"m2"}),
		entity.NewExtractedFact("用户", "患有", "C", 0.8, []string{"m3"}),
	}
	for i, f := range facts {
		f.FactID = fmt.Sprintf("fact_cv_%d", i)
		require.NoError(t, factRepo.Save(ctx, f))
	}

	vector := make([]float32, entity.EmbeddingDimension)
	require.NoError(t, repo.Save(ctx, entity.NewSemanticEmbedding(facts[0].FactID, vector, models.CurrentEmbeddingVersion)))
	require.NoError(t, repo.Save(ctx, entity.NewSemanticEmbedding(facts[1].FactID, vector, "old-version")))
	require.NoError(t, repo.Save(ctx, entity.NewSemanticEmbedding(facts[2].FactID, vector, "other-old")))

	count, err := repo.CountByVersionNot(ctx, models.CurrentEmbeddingVersion)
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)
}

func TestEmbeddingRepo_UpdateEmbedding(t *testing.T) {
	repo, factRepo, cleanup := setupEmbeddingTestDB(t)
	defer cleanup()
	ctx := context.Background()

	f := entity.NewExtractedFact("用户", "患有", "头痛", 0.8, []string{"msg_u1"})
	f.FactID = "fact_upd"
	require.NoError(t, factRepo.Save(ctx, f))

	v1 := make([]float32, entity.EmbeddingDimension)
	v1[0] = 1.0
	e1 := entity.NewSemanticEmbedding(f.FactID, v1, "old-version")
	require.NoError(t, repo.Save(ctx, e1))

	v2 := make([]float32, entity.EmbeddingDimension)
	v2[1] = 1.0
	e2 := entity.NewSemanticEmbedding(f.FactID, v2, models.CurrentEmbeddingVersion)
	// 保留原 embedding_id 以验证 UpdateEmbedding 不生成新 ID
	e2.EmbeddingID = e1.EmbeddingID

	require.NoError(t, repo.UpdateEmbedding(ctx, e2))

	got, err := repo.GetByFactID(ctx, f.FactID)
	require.NoError(t, err)
	assert.Equal(t, e1.EmbeddingID, got.EmbeddingID)
	assert.Equal(t, models.CurrentEmbeddingVersion, got.ModelVersion)
	assert.Equal(t, v2, got.Vector)
}
