package usecase

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/domain/entity"
)

func approvedFact(id, predicate, object string, age time.Duration) *entity.ExtractedFact {
	return &entity.ExtractedFact{
		FactID: id, Subject: "用户", Predicate: predicate, Object: object,
		Confidence: 0.95, Status: entity.FactStatusApproved, CreatedAt: time.Now().Add(-age),
	}
}

func recalled(t *testing.T, query string, similar []*entity.ScoredEmbedding, facts ...*entity.ExtractedFact) []string {
	t.Helper()
	repo := &mockFactRepository{facts: map[string]*entity.ExtractedFact{}}
	for _, f := range facts {
		repo.facts[f.FactID] = f
	}
	retriever := NewMemoryRetriever(&stubEmbeddingService{}, &stubEmbeddingRepository{results: similar},
		repo, nil, NewDecayScorer(), nil, nil, nil)
	memories, err := retriever.RetrieveForContext(context.Background(), query, "", 1)
	require.NoError(t, err)
	var contents []string
	for _, m := range memories {
		contents = append(contents, m.Content)
	}
	return contents
}

func TestMemoryRetriever_AllergiesAccompanyEveryQuery(t *testing.T) {
	old := 400 * 24 * time.Hour
	typed := approvedFact("typed", "不能用", "青霉素", old)
	typed.FactType = entity.FactTypeAllergy
	pending := approvedFact("pending", "过敏", "虾", 0)
	pending.Status = entity.FactStatusPending
	sensitive := approvedFact("sensitive", "过敏", "某药", 0)
	sensitive.IsSensitive = true

	got := recalled(t, "帮我看看天气", []*entity.ScoredEmbedding{
		{SemanticEmbedding: &entity.SemanticEmbedding{FactID: "height"}, Similarity: 0.9},
	}, approvedFact("height", "身高是", "175厘米", 0), approvedFact("peanut", "过敏", "花生", old), typed, pending, sensitive)

	assert.ElementsMatch(t, []string{"用户 身高是 175厘米", "用户 过敏 花生", "用户 不能用 青霉素"}, got,
		"allergies come on top of the limit, unapproved and sensitive ones never")
}

func TestMemoryRetriever_RecallsAtTheCalibratedSimilarity(t *testing.T) {
	similar := []*entity.ScoredEmbedding{
		{SemanticEmbedding: &entity.SemanticEmbedding{FactID: "migraine"}, Similarity: 0.536},
		{SemanticEmbedding: &entity.SemanticEmbedding{FactID: "smoking"}, Similarity: 0.52},
	}

	got := recalled(t, "zzz", similar, approvedFact("migraine", "患有", "偏头痛", 0), approvedFact("smoking", "吸烟", "已戒烟", 0))

	assert.Equal(t, []string{"用户 患有 偏头痛"}, got, "0.95*0.536 passes the floor, 0.95*0.52 does not")
}
