package usecase

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hzhan516/medmemo/internal/domain/entity"
)

// 未经独立核验的反馈不进评分：总分只由四项决定，权重按原比例折算到 100。
func TestCalculate_ScoresFourDimensionsWithoutFeedbackHistory(t *testing.T) {
	agg := NewConfidenceAggregator()
	sources := []entity.KnowledgeSource{{Type: entity.SourceEvidenceDB, Confidence: 0.85}}
	reasoning := entity.ReasoningChain{HasSymptomAnalysis: true, HasRecommendation: true, HasUncertaintyAck: true}

	result := agg.Calculate(sources, reasoning, 60, 50)

	// (85*0.30 + 推理分*0.25 + 60*0.20 + 50*0.10) / 0.85
	want := (85*0.30 + result.Breakdown["reasoning"]*0.25 + 60*0.20 + 50*0.10) / 0.85
	assert.InDelta(t, want, result.OverallScore, 0.5)
	assert.NotContains(t, result.Breakdown, "history")
	assert.Len(t, result.Breakdown, 4)
}

func TestCalculate_PerfectInputsStillReachTheTop(t *testing.T) {
	agg := NewConfidenceAggregator()
	reasoning := entity.ReasoningChain{
		HasSymptomAnalysis: true, HasDifferentialDx: true, HasRecommendation: true,
		HasUncertaintyAck: true, HasEmergencyCheck: true,
	}
	result := agg.Calculate([]entity.KnowledgeSource{{Confidence: 1}}, reasoning, 100, 100)
	assert.InDelta(t, 100, result.OverallScore, 0.01)
}

func TestConfidenceAggregator_ScoreIsAWholePercentage(t *testing.T) {
	result := NewConfidenceAggregator().Calculate(nil, entity.ReasoningChain{}, 50, 50)

	assert.Equal(t, math.Trunc(result.OverallScore), result.OverallScore)
}
