package usecase

import (
	"context"
	"fmt"
	"sync"

	"github.com/hzhan516/medmemo/internal/application/port"
	"github.com/hzhan516/medmemo/internal/domain/repository"
)

// rrfSmoothing 是倒数排名融合的常用平滑常数。
const rrfSmoothing = 60

// RetrievalWeights 是两路知识检索在融合排序中的权重；0 表示关闭该路。
type RetrievalWeights struct {
	Keyword float64
	Vector  float64
	// Fusion 为空时使用 RRF。
	Fusion ScoreFusion
}

// DefaultRetrievalWeights 向量路优先：两路等权时，关键词的字面弱匹配会挤掉语义相关的结果。
// 向量模型未启用时只有关键词一路，权重不起作用。
func DefaultRetrievalWeights() RetrievalWeights {
	return RetrievalWeights{Keyword: 1, Vector: 2}
}

// KnowledgeSearchService 提供知识库检索能力。
type KnowledgeSearchService struct {
	repo         repository.KnowledgeRepository
	tokenizer    *KnowledgeTokenizer
	embeddingSvc port.EmbeddingService
	reranker     *KnowledgeReranker
	weights      RetrievalWeights
}

// NewKnowledgeSearchService 构造函数。
func NewKnowledgeSearchService(repo repository.KnowledgeRepository, tokenizer *KnowledgeTokenizer, embeddingSvc port.EmbeddingService, reranker *KnowledgeReranker, weights RetrievalWeights) *KnowledgeSearchService {
	return &KnowledgeSearchService{repo: repo, tokenizer: tokenizer, embeddingSvc: embeddingSvc, reranker: reranker, weights: weights}
}

// Search 执行混合检索；若向量服务不可用则自动回退到纯关键词检索。
// 无论召回路径如何，最终候选都会经过 reranker 重排后再返回。
func (s *KnowledgeSearchService) Search(ctx context.Context, query string, limit int) ([]*repository.KnowledgeSearchResult, error) {
	terms := s.tokenizer.QueryTerms(query)
	if len(terms) == 0 {
		return nil, nil
	}

	// 两路互不依赖，并行执行使总耗时取决于较慢的一路
	var vectorResults []*repository.KnowledgeSearchResult
	var vectorDone sync.WaitGroup
	if s.weights.Vector > 0 {
		vectorDone.Go(func() { vectorResults = s.vectorCandidates(ctx, query, limit) })
	}
	keywordResults, err := s.keywordCandidates(ctx, terms, limit)
	vectorDone.Wait()
	if err != nil {
		return nil, err
	}
	candidates := s.merge(keywordResults, vectorResults, limit)

	if s.reranker != nil && len(candidates) > 0 {
		candidates = s.reranker.Rerank(candidates, query)
		candidates = s.reranker.RerankByModel(ctx, candidates, query)
	}
	return candidates, nil
}

func (s *KnowledgeSearchService) keywordCandidates(ctx context.Context, terms []string, limit int) ([]*repository.KnowledgeSearchResult, error) {
	if s.weights.Keyword <= 0 {
		return nil, nil
	}
	results, err := s.repo.SearchKeyword(ctx, terms, limit)
	if err != nil {
		return nil, fmt.Errorf("keyword search failed: %w", err)
	}
	for _, r := range results {
		r.SourceType = "keyword"
	}
	return results, nil
}

// vectorCandidates 失败时返回空：向量检索是增强项，不阻断关键词结果。
func (s *KnowledgeSearchService) vectorCandidates(ctx context.Context, query string, limit int) []*repository.KnowledgeSearchResult {
	results, err := s.SearchVector(ctx, query, limit)
	if err != nil {
		fmt.Printf("[knowledge] vector search skipped: %v\n", err)
		return nil
	}
	for _, r := range results {
		r.SourceType = "vector"
	}
	return results
}

func (s *KnowledgeSearchService) merge(keyword, vector []*repository.KnowledgeSearchResult, limit int) []*repository.KnowledgeSearchResult {
	if len(vector) == 0 {
		return keyword
	}
	if len(keyword) == 0 {
		return vector
	}
	merged := s.fuse([][]*repository.KnowledgeSearchResult{keyword, vector},
		[]float64{s.weights.Keyword, s.weights.Vector}, limit)
	for _, r := range merged {
		if r.SourceType != "keyword" && r.SourceType != "vector" {
			r.SourceType = "hybrid"
		}
	}
	return merged
}

// SearchKeyword 仅执行关键词检索。
func (s *KnowledgeSearchService) SearchKeyword(ctx context.Context, query string, limit int) ([]*repository.KnowledgeSearchResult, error) {
	terms := s.tokenizer.QueryTerms(query)
	if len(terms) == 0 {
		return nil, nil
	}
	return s.repo.SearchKeyword(ctx, terms, limit)
}

// SearchVector 仅执行向量检索。
func (s *KnowledgeSearchService) SearchVector(ctx context.Context, query string, limit int) ([]*repository.KnowledgeSearchResult, error) {
	if s.embeddingSvc == nil || !s.embeddingSvc.IsAvailable() {
		return nil, nil
	}
	embedding, err := s.embeddingSvc.EmbedSingle(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("failed to embed query: %w", err)
	}
	return s.repo.SearchVector(ctx, embedding, limit)
}

func tokenizeToSlice(tokenizer *KnowledgeTokenizer, s string) []string {
	freq := tokenizer.Tokenize(s)
	terms := make([]string, 0, len(freq))
	for term := range freq {
		terms = append(terms, term)
	}
	return terms
}
