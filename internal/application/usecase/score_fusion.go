package usecase

import (
	"math"
	"slices"
	"sort"

	"github.com/hzhan516/medmemo/internal/domain/repository"
	"github.com/hzhan516/medmemo/pkg/models"
)

// ScoreFusion 选择两路检索结果的融合方式。
type ScoreFusion string

const (
	// FusionRRF 只用名次，不依赖分数量纲；默认方式。
	FusionRRF ScoreFusion = models.ScoreFusionRRF
	// FusionMinMax 将每路分数线性缩放到 [0,1] 后加权相加。
	FusionMinMax ScoreFusion = models.ScoreFusionMinMax
	// FusionZScore 按每路均值和标准差归一化，再经 logistic 映射到 (0,1) 后加权相加。
	FusionZScore ScoreFusion = models.ScoreFusionZScore
)

func minMaxScores(results []*repository.KnowledgeSearchResult) []float64 {
	scores := rawScores(results)
	if len(scores) == 0 {
		return scores
	}
	low, high := slices.Min(scores), slices.Max(scores)
	for i, score := range scores {
		if high == low {
			scores[i] = 1
			continue
		}
		scores[i] = (score - low) / (high - low)
	}
	return scores
}

func zScores(results []*repository.KnowledgeSearchResult) []float64 {
	scores := rawScores(results)
	if len(scores) == 0 {
		return scores
	}
	var sum, squares float64
	for _, score := range scores {
		sum += score
	}
	mean := sum / float64(len(scores))
	for _, score := range scores {
		squares += (score - mean) * (score - mean)
	}
	deviation := math.Sqrt(squares / float64(len(scores)))
	for i, score := range scores {
		if deviation == 0 {
			scores[i] = 0
			continue
		}
		scores[i] = (score - mean) / deviation
	}
	return scores
}

// logisticZScores 让归一化结果恒为正：未被某一路召回的片段记 0 分，不能反超被召回的。
func logisticZScores(results []*repository.KnowledgeSearchResult) []float64 {
	scores := zScores(results)
	for i, z := range scores {
		scores[i] = 1 / (1 + math.Exp(-z))
	}
	return scores
}

func rawScores(results []*repository.KnowledgeSearchResult) []float64 {
	scores := make([]float64, len(results))
	for i, r := range results {
		scores[i] = r.Score
	}
	return scores
}

// weightedMerge 归一化后按权重相加；同一片段只保留一条。
func weightedMerge(lists [][]*repository.KnowledgeSearchResult, weights []float64,
	normalize func([]*repository.KnowledgeSearchResult) []float64, limit int) []*repository.KnowledgeSearchResult {
	byChunk := map[string]*repository.KnowledgeSearchResult{}
	var merged []*repository.KnowledgeSearchResult
	for listIndex, list := range lists {
		scores := normalize(list)
		for i, item := range list {
			existing, ok := byChunk[item.ChunkID]
			if !ok {
				clone := *item
				clone.Score = 0
				existing = &clone
				byChunk[item.ChunkID] = existing
				merged = append(merged, existing)
			} else {
				existing.SourceType = "hybrid"
			}
			existing.Score += weights[listIndex] * scores[i]
		}
	}
	sort.SliceStable(merged, func(i, j int) bool { return merged[i].Score > merged[j].Score })
	if limit > 0 && limit < len(merged) {
		merged = merged[:limit]
	}
	return merged
}

func (s *KnowledgeSearchService) fuse(lists [][]*repository.KnowledgeSearchResult, weights []float64, limit int) []*repository.KnowledgeSearchResult {
	switch s.weights.Fusion {
	case FusionMinMax:
		return weightedMerge(lists, weights, minMaxScores, limit)
	case FusionZScore:
		return weightedMerge(lists, weights, logisticZScores, limit)
	default:
		return RRFMerge(lists, weights, rrfSmoothing, limit)
	}
}
