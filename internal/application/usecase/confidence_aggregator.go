package usecase

import (
	"fmt"
	"math"
	"strings"

	"github.com/hzhan516/medmemo/internal/domain/entity"
)

// 各维度的相对权重。历史准确率（原占 0.15）已移出：现有数据只是用户的“有帮助”反馈，
// 不能当作医学正确率；有独立核验的数据后再加回。总分按在用权重之和折算。
const (
	sourceWeight      = 0.30
	reasoningWeight   = 0.25
	contextWeight     = 0.20
	uncertaintyWeight = 0.10
	totalWeight       = sourceWeight + reasoningWeight + contextWeight + uncertaintyWeight
)

// ConfidenceAggregator 置信度聚合计算器，四维度加权输出最终置信度（TASK-064）。
type ConfidenceAggregator struct {
	tagger    *KnowledgeSourceTagger
	evaluator *ReasoningChainEvaluator
}

// NewConfidenceAggregator 创建新的置信度聚合计算器。
func NewConfidenceAggregator() *ConfidenceAggregator {
	return &ConfidenceAggregator{
		tagger:    NewKnowledgeSourceTagger(),
		evaluator: NewReasoningChainEvaluator(),
	}
}

// Calculate 聚合四维度分数，计算最终置信度结果。
func (ca *ConfidenceAggregator) Calculate(
	sources []entity.KnowledgeSource,
	reasoning entity.ReasoningChain,
	contextScore float64,
	uncertainty float64,
) *entity.ConfidenceResult {
	sourceScore := ca.tagger.CalculateSourceScore(sources) * 100
	reasoningScore := ca.evaluator.Evaluate(reasoning)

	weighted := sourceScore*sourceWeight + reasoningScore*reasoningWeight +
		contextScore*contextWeight + uncertainty*uncertaintyWeight
	total := math.Round(clampScore(weighted / totalWeight)) // 界面按整数百分比展示，等级与展示值一致

	missing := reasoning.MissingInfoList
	level := entity.ScoreToLevel(total)

	return &entity.ConfidenceResult{
		OverallScore: total,
		Level:        level,
		Breakdown: map[string]float64{
			"knowledge_source": sourceScore,
			"reasoning":        reasoningScore,
			"context":          contextScore,
			"uncertainty":      uncertainty,
		},
		Explanation: generateExplanation(total, missing),
		Suggestion:  level.Suggestion(),
		MissingInfo: missing,
	}
}

// CalculateEmergency 紧急症状兜底：固定返回 A 级（高度确信）。
func (ca *ConfidenceAggregator) CalculateEmergency(
	sources []entity.KnowledgeSource,
	reasoning entity.ReasoningChain,
	contextScore float64,
	uncertainty float64,
) *entity.ConfidenceResult {
	_ = sources
	_ = reasoning
	_ = contextScore
	_ = uncertainty
	return &entity.ConfidenceResult{
		OverallScore: 100.0,
		Level:        entity.ConfidenceLevelA,
		Breakdown: map[string]float64{
			"knowledge_source": 100.0,
			"reasoning":        100.0,
			"context":          100.0,
			"uncertainty":      100.0,
		},
		Explanation: "该判断基于明确医学指南，属于紧急症状强制提醒，置信度为最高等级。",
		Suggestion:  entity.ConfidenceLevelA.Suggestion(),
		MissingInfo: []string{},
	}
}

// CalculateWithRawScore 直接根据原始总分和缺失信息生成结果。
func (ca *ConfidenceAggregator) CalculateWithRawScore(score float64, missing []string) *entity.ConfidenceResult {
	score = clampScore(score)
	level := entity.ScoreToLevel(score)
	return &entity.ConfidenceResult{
		OverallScore: score,
		Level:        level,
		Breakdown:    map[string]float64{},
		Explanation:  generateExplanation(score, missing),
		Suggestion:   level.Suggestion(),
		MissingInfo:  missing,
	}
}

// clampScore 将分数限制在 0-100 范围内。
func clampScore(s float64) float64 {
	if s < 0 {
		return 0
	}
	if s > 100 {
		return 100
	}
	return s
}

// generateExplanation 根据分数和缺失信息生成解释文本。
func generateExplanation(score float64, missing []string) string {
	if score >= 90 {
		return "该回答基于可靠的医学知识来源，逻辑完整，可作为参考。"
	}
	if score >= 70 {
		return "该回答基于合理推断，存在少量不确定性，建议与医生讨论。"
	}
	if len(missing) > 0 {
		items := strings.Join(missing, "、")
		if score >= 50 {
			return fmt.Sprintf("您未提供%s，补充这些信息可以提高判断准确性。", items)
		}
		return fmt.Sprintf("信息不足：缺少%s，建议补充后再次咨询，或向医生咨询。", items)
	}
	if score >= 30 {
		return "信息不足或情况复杂，建议向医生咨询，不要自行判断。"
	}
	return "现有信息无法评估，请向医生咨询。"
}
