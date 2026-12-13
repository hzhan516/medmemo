package usecase

import (
	"context"
	"errors"
	"testing"

	"github.com/hzhan516/medmemo/internal/domain/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// searchRepoStub 实现 KnowledgeSearchService 依赖的检索方法，
// 其余 KnowledgeRepository 方法由内嵌接口占位。
type searchRepoStub struct {
	repository.KnowledgeRepository

	keywordResults []*repository.KnowledgeSearchResult
	keywordErr     error
	keywordCalls   int
	lastTerms      []string

	vectorResults []*repository.KnowledgeSearchResult
	vectorErr     error
	vectorCalls   int
}

func (s *searchRepoStub) SearchKeyword(_ context.Context, terms []string, _ int) ([]*repository.KnowledgeSearchResult, error) {
	s.keywordCalls++
	s.lastTerms = terms
	if s.keywordErr != nil {
		return nil, s.keywordErr
	}
	return s.keywordResults, nil
}

func (s *searchRepoStub) SearchVector(_ context.Context, _ []float32, _ int) ([]*repository.KnowledgeSearchResult, error) {
	s.vectorCalls++
	if s.vectorErr != nil {
		return nil, s.vectorErr
	}
	return s.vectorResults, nil
}

// searchEmbeddingStub 实现 port.EmbeddingService，用于控制向量检索路径。
type searchEmbeddingStub struct {
	available    bool
	embedErr     error
	embedSingle  []float32
	modelVersion string
}

func (e *searchEmbeddingStub) Embed(_ context.Context, texts []string) ([][]float32, error) {
	if e.embedErr != nil {
		return nil, e.embedErr
	}
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = e.embedSingle
	}
	return out, nil
}

func (e *searchEmbeddingStub) EmbedSingle(_ context.Context, _ string) ([]float32, error) {
	if e.embedErr != nil {
		return nil, e.embedErr
	}
	return e.embedSingle, nil
}

func (e *searchEmbeddingStub) ModelVersion() string { return e.modelVersion }
func (e *searchEmbeddingStub) IsAvailable() bool    { return e.available }

func newSearchService(repo *searchRepoStub, emb *searchEmbeddingStub) *KnowledgeSearchService {
	return NewKnowledgeSearchService(repo, NewKnowledgeTokenizer(), emb, NewKnowledgeReranker(nil), DefaultRetrievalWeights())
}

func TestKnowledgeSearchService_Search_EmptyQueryReturnsNil(t *testing.T) {
	t.Parallel()

	repo := &searchRepoStub{}
	svc := newSearchService(repo, &searchEmbeddingStub{})

	// 空白查询分词后无词项，直接返回，无需触达仓储
	out, err := svc.Search(context.Background(), "   ", 5)
	require.NoError(t, err)
	assert.Nil(t, out)
	assert.Equal(t, 0, repo.keywordCalls)
}

func TestKnowledgeSearchService_Search_KeywordOnlyWhenEmbeddingUnavailable(t *testing.T) {
	t.Parallel()

	repo := &searchRepoStub{
		keywordResults: []*repository.KnowledgeSearchResult{
			{ChunkID: "c1", DocumentID: "d1", Content: "diabetes overview", Score: 0.4},
		},
	}
	// 向量服务不可用 -> 纯关键词路径
	emb := &searchEmbeddingStub{available: false}
	svc := newSearchService(repo, emb)

	out, err := svc.Search(context.Background(), "diabetes", 5)
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, "c1", out[0].ChunkID)
	assert.Equal(t, "keyword", out[0].SourceType)
	assert.Equal(t, 1, repo.keywordCalls)
	assert.Equal(t, 0, repo.vectorCalls) // 不应触发向量检索
}

func TestKnowledgeSearchService_Search_HybridMergesBothPaths(t *testing.T) {
	t.Parallel()

	repo := &searchRepoStub{
		keywordResults: []*repository.KnowledgeSearchResult{
			{ChunkID: "c1", DocumentID: "d1", Content: "hypertension guide", Score: 0.9},
		},
		vectorResults: []*repository.KnowledgeSearchResult{
			{ChunkID: "c2", DocumentID: "d2", Content: "blood pressure notes", Score: 0.8},
		},
	}
	emb := &searchEmbeddingStub{available: true, embedSingle: []float32{0.1, 0.2, 0.3}}
	svc := newSearchService(repo, emb)

	out, err := svc.Search(context.Background(), "hypertension", 5)
	require.NoError(t, err)
	require.Len(t, out, 2)
	assert.Equal(t, 1, repo.keywordCalls)
	assert.Equal(t, 1, repo.vectorCalls)

	ids := map[string]bool{}
	for _, r := range out {
		ids[r.ChunkID] = true
	}
	assert.True(t, ids["c1"], "keyword result must be present")
	assert.True(t, ids["c2"], "vector result must be present")
}

func TestKnowledgeSearchService_Search_VectorFailureFallsBackToKeyword(t *testing.T) {
	t.Parallel()

	repo := &searchRepoStub{
		keywordResults: []*repository.KnowledgeSearchResult{
			{ChunkID: "c1", DocumentID: "d1", Content: "asthma care", Score: 0.5},
		},
		vectorErr: errors.New("vector index unavailable"),
	}
	emb := &searchEmbeddingStub{available: true, embedSingle: []float32{0.1}}
	svc := newSearchService(repo, emb)

	// 向量检索失败不应阻断，回退到关键词候选
	out, err := svc.Search(context.Background(), "asthma", 5)
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, "c1", out[0].ChunkID)
	assert.Equal(t, 1, repo.vectorCalls)
}

func TestKnowledgeSearchService_Search_EmbedSingleErrorSkipsVector(t *testing.T) {
	t.Parallel()

	repo := &searchRepoStub{
		keywordResults: []*repository.KnowledgeSearchResult{
			{ChunkID: "c1", DocumentID: "d1", Content: "flu symptoms", Score: 0.5},
		},
	}
	// 嵌入生成失败 -> 不调用 SearchVector，仍返回关键词结果
	emb := &searchEmbeddingStub{available: true, embedErr: errors.New("embed failed")}
	svc := newSearchService(repo, emb)

	out, err := svc.Search(context.Background(), "flu", 5)
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, 0, repo.vectorCalls)
}

func TestKnowledgeSearchService_Search_KeywordErrorPropagates(t *testing.T) {
	t.Parallel()

	repo := &searchRepoStub{keywordErr: errors.New("db closed")}
	svc := newSearchService(repo, &searchEmbeddingStub{available: false})

	out, err := svc.Search(context.Background(), "cancer", 5)
	require.Error(t, err)
	assert.Nil(t, out)
	assert.Contains(t, err.Error(), "keyword search failed")
}

func TestKnowledgeSearchService_SearchKeyword_Only(t *testing.T) {
	t.Parallel()

	repo := &searchRepoStub{
		keywordResults: []*repository.KnowledgeSearchResult{
			{ChunkID: "c1", DocumentID: "d1", Content: "vaccine info", Score: 0.7},
		},
	}
	svc := newSearchService(repo, &searchEmbeddingStub{available: true, embedSingle: []float32{0.1}})

	out, err := svc.SearchKeyword(context.Background(), "vaccine", 5)
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, "c1", out[0].ChunkID)
	assert.Equal(t, 0, repo.vectorCalls) // 关键词专用方法不触发向量检索
}

func TestKnowledgeSearchService_SearchKeyword_EmptyQuery(t *testing.T) {
	t.Parallel()

	repo := &searchRepoStub{}
	svc := newSearchService(repo, &searchEmbeddingStub{})

	out, err := svc.SearchKeyword(context.Background(), "   ", 5)
	require.NoError(t, err)
	assert.Nil(t, out)
	assert.Equal(t, 0, repo.keywordCalls)
}

func TestKnowledgeSearchService_SearchVector_Only(t *testing.T) {
	t.Parallel()

	repo := &searchRepoStub{
		vectorResults: []*repository.KnowledgeSearchResult{
			{ChunkID: "c2", DocumentID: "d2", Content: "semantic hit", Score: 0.6},
		},
	}
	emb := &searchEmbeddingStub{available: true, embedSingle: []float32{0.1, 0.2}}
	svc := newSearchService(repo, emb)

	out, err := svc.SearchVector(context.Background(), "anything", 5)
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, "c2", out[0].ChunkID)
	assert.Equal(t, 1, repo.vectorCalls)
}

func TestKnowledgeSearchService_SearchVector_UnavailableReturnsNil(t *testing.T) {
	t.Parallel()

	repo := &searchRepoStub{}
	// 嵌入服务不可用时向量检索直接返回 nil
	svc := newSearchService(repo, &searchEmbeddingStub{available: false})

	out, err := svc.SearchVector(context.Background(), "anything", 5)
	require.NoError(t, err)
	assert.Nil(t, out)
	assert.Equal(t, 0, repo.vectorCalls)
}

func TestKnowledgeSearchService_SearchVector_EmbedErrorPropagates(t *testing.T) {
	t.Parallel()

	repo := &searchRepoStub{}
	emb := &searchEmbeddingStub{available: true, embedErr: errors.New("boom")}
	svc := newSearchService(repo, emb)

	out, err := svc.SearchVector(context.Background(), "anything", 5)
	require.Error(t, err)
	assert.Nil(t, out)
	assert.Contains(t, err.Error(), "failed to embed query")
}

// 070.4：BM25 分数与余弦相似度量纲不同，加权相加前必须归一化。
func TestKnowledgeSearchService_Search_FusesNormalizedScores(t *testing.T) {
	// b 在两路都紧随榜首且分数接近榜首；RRF 只看名次，归一化融合看分差。
	hit := func(id string, score float64) *repository.KnowledgeSearchResult {
		return &repository.KnowledgeSearchResult{ChunkID: id, Content: id, Score: score}
	}
	for name, fusion := range map[string]ScoreFusion{"min-max": FusionMinMax, "z-score": FusionZScore} {
		repo := &searchRepoStub{
			keywordResults: []*repository.KnowledgeSearchResult{hit("a", 40), hit("b", 39), hit("c", 1)},
			vectorResults:  []*repository.KnowledgeSearchResult{hit("c", 0.90), hit("b", 0.89), hit("a", 0.10)},
		}
		weights := RetrievalWeights{Keyword: 1, Vector: 1, Fusion: fusion}
		service := NewKnowledgeSearchService(repo, NewKnowledgeTokenizer(), &searchEmbeddingStub{available: true, embedSingle: []float32{1}}, nil, weights)

		results, err := service.Search(context.Background(), "血压", 3)

		require.NoError(t, err, name)
		require.Len(t, results, 3, name)
		assert.Equal(t, "b", results[0].ChunkID, name)
		assert.Equal(t, "hybrid", results[0].SourceType, name)
	}
}

func TestNormalizeScores_EqualScoresStayNeutral(t *testing.T) {
	same := []*repository.KnowledgeSearchResult{{ChunkID: "a", Score: 3}, {ChunkID: "b", Score: 3}}

	assert.Equal(t, []float64{1, 1}, minMaxScores(same))
	assert.Equal(t, []float64{0, 0}, zScores(same))
}

// 默认权重下，关键词的弱匹配不能把向量召回的结果挤出前列。
func TestKnowledgeSearchService_Search_DefaultWeightsPreferVectorMatches(t *testing.T) {
	hits := func(ids ...string) (list []*repository.KnowledgeSearchResult) {
		for _, id := range ids {
			list = append(list, &repository.KnowledgeSearchResult{ChunkID: id, Content: id})
		}
		return list
	}
	repo := &searchRepoStub{keywordResults: hits("k1", "k2", "k3"), vectorResults: hits("v1", "v2", "v3")}
	service := newSearchService(repo, &searchEmbeddingStub{available: true, embedSingle: []float32{1}})

	results, err := service.Search(context.Background(), "血压", 3)

	require.NoError(t, err)
	var ids []string
	for _, r := range results {
		ids = append(ids, r.ChunkID)
	}
	assert.ElementsMatch(t, []string{"v1", "v2", "v3"}, ids)
}

// 071.5：同一片段被两路召回时只返回一次，并排在只被一路召回的片段之前。
func TestKnowledgeSearchService_Search_ReturnsEachChunkOnce(t *testing.T) {
	hit := func(id string, score float64) *repository.KnowledgeSearchResult {
		return &repository.KnowledgeSearchResult{ChunkID: id, Content: id, Score: score}
	}
	for _, fusion := range []ScoreFusion{FusionRRF, FusionMinMax, FusionZScore} {
		repo := &searchRepoStub{
			keywordResults: []*repository.KnowledgeSearchResult{hit("both", 9), hit("word", 1)},
			vectorResults:  []*repository.KnowledgeSearchResult{hit("both", 0.9), hit("meaning", 0.1)},
		}
		service := NewKnowledgeSearchService(repo, NewKnowledgeTokenizer(), &searchEmbeddingStub{available: true, embedSingle: []float32{1}}, nil,
			RetrievalWeights{Keyword: 1, Vector: 1, Fusion: fusion})

		results, err := service.Search(context.Background(), "血压", 5)

		require.NoError(t, err, fusion)
		require.Len(t, results, 3, fusion)
		assert.Equal(t, "both", results[0].ChunkID, fusion)
		assert.Equal(t, "hybrid", results[0].SourceType, fusion)
	}
}

// 药名、检查项目名这类原文匹配，向量模型可能认不出，需要在引用范围内保留一席。
func TestKnowledgeSearchService_Search_KeepsAnExactKeywordMatch(t *testing.T) {
	hit := func(id, content string) *repository.KnowledgeSearchResult {
		return &repository.KnowledgeSearchResult{ChunkID: id, Content: content, Score: 1}
	}
	vectorHits := []*repository.KnowledgeSearchResult{hit("v1", "a"), hit("v2", "b"), hit("v3", "c"), hit("v4", "d"), hit("v5", "e")}
	search := func(t *testing.T, query string, limit int, keyword ...*repository.KnowledgeSearchResult) []string {
		t.Helper()
		repo := &searchRepoStub{keywordResults: keyword, vectorResults: vectorHits[:limit]}
		results, err := newSearchService(repo, &searchEmbeddingStub{available: true, embedSingle: []float32{1}}).
			Search(context.Background(), query, limit)
		require.NoError(t, err)
		ids := []string{}
		for _, r := range results {
			ids = append(ids, r.ChunkID)
		}
		return ids
	}

	assert.Equal(t, []string{"v1", "v2", "k", "v3", "v4"},
		search(t, "阿司匹林能和感冒药一起吃吗", 5, hit("k", "阿司匹林的服用注意事项。")),
		"third place keeps it among the three citations")
	assert.Equal(t, []string{"v1", "k"}, search(t, "糖化血红蛋白", 2, hit("k", "糖化血红蛋白反映近期血糖。")))
	assert.NotContains(t, search(t, "血压要注意什么", 5, hit("k", "血压偏高需要注意饮食。")), "k",
		"two characters and filler phrases are not an exact match")
	assert.NotContains(t, search(t, "阿司匹林", 5, hit("k", "无关内容。")), "k")
}
