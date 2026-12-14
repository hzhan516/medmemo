package usecase

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hzhan516/medmemo/internal/application/port"
	"github.com/hzhan516/medmemo/internal/domain/repository"
)

// KnowledgeReranker 提供轻量级重排序：精确短语匹配与标题匹配加分。
type KnowledgeReranker struct {
	phraseBoost float64
	titleBoost  float64
	model       port.CrossEncoder
	// beforeRerank 仅用于测试，记录每次重排的入参与调用次数。
	beforeRerank func(results []*repository.KnowledgeSearchResult, query string)
}

// NewKnowledgeReranker 构造函数。
func NewKnowledgeReranker(model port.CrossEncoder) *KnowledgeReranker {
	return &KnowledgeReranker{phraseBoost: 0.5, titleBoost: 0.3, model: model}
}

// modelRerankLimit 限制模型打分条数：单条约数十毫秒，只精排靠前候选。
const modelRerankLimit = 10

// RerankByModel 用交叉编码器重排靠前候选；模型未启用或出错时保持原顺序。
// 只调整顺序不改分值：下游按原分值判断来源质量。
func (r *KnowledgeReranker) RerankByModel(ctx context.Context, results []*repository.KnowledgeSearchResult, query string) []*repository.KnowledgeSearchResult {
	if r.model == nil || !r.model.RerankerAvailable() {
		return results
	}
	top := results[:min(len(results), modelRerankLimit)]
	scores := make(map[*repository.KnowledgeSearchResult]float32, len(top))
	for _, result := range top {
		score, err := r.model.Score(ctx, query, result.Content)
		if err != nil {
			fmt.Printf("[knowledge] model rerank skipped: %v\n", err)
			return results
		}
		scores[result] = score
	}
	ordered := slices.Clone(results)
	slices.SortStableFunc(ordered[:len(top)], func(a, b *repository.KnowledgeSearchResult) int {
		return cmp.Compare(scores[b], scores[a])
	})
	return ordered
}

// SetBeforeRerankHook 仅用于测试，注入回调以观察 Rerank 调用。
func (r *KnowledgeReranker) SetBeforeRerankHook(hook func(results []*repository.KnowledgeSearchResult, query string)) {
	r.beforeRerank = hook
}

// Rerank 根据查询对结果进行规则重排。
func (r *KnowledgeReranker) Rerank(results []*repository.KnowledgeSearchResult, query string) []*repository.KnowledgeSearchResult {
	if r.beforeRerank != nil {
		r.beforeRerank(results, query)
	}
	lowerQuery := strings.ToLower(query)
	for _, res := range results {
		content := strings.ToLower(res.Content)
		if strings.Contains(content, lowerQuery) {
			res.Score += r.phraseBoost
		}
	}
	sortSearchResults(results)
	return results
}

func sortSearchResults(results []*repository.KnowledgeSearchResult) {
	for i := 0; i < len(results); i++ {
		for j := i + 1; j < len(results); j++ {
			if results[j].Score > results[i].Score {
				results[i], results[j] = results[j], results[i]
			}
		}
	}
}
