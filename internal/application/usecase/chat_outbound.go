package usecase

import (
	"context"
	"strings"

	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/pkg/models"
)

// redactedMarker 不可还原：上下文里的占位符若复用同名编号，会把用户本轮的值填错位置。
const redactedMarker = "[已脱敏]"

type redactFunc func(string) (string, bool)

// redactForCloud 返回可出网的文本；脱敏失败时返回 false，由调用方丢弃或降级。
func (c *ChatOrchestrator) redactForCloud(ctx context.Context, text string, level models.DesensitizationLevel, originals map[string]string) (string, bool) {
	result, err := c.deidPipeline.Execute(ctx, text, level)
	if err != nil {
		return "", false
	}
	collectOriginals(originals, result)
	safe := result.SafeText
	for placeholder := range result.Placeholder {
		safe = strings.ReplaceAll(safe, placeholder, redactedMarker)
	}
	return safe, true
}

// redactEarlierTurns 处理尚未脱敏的历史消息。当前问题保持原处理结果以便还原；
// 严格级的用户消息已在 deidentifyAllUserMessages 中处理。
func redactEarlierTurns(messages []models.Message, level models.DesensitizationLevel, redact redactFunc) []models.Message {
	current := findLastUserMessage(messages)
	out := make([]models.Message, len(messages))
	copy(out, messages)
	for i := range out {
		strictDone := level == models.DesensitizationStrict && out[i].Role == models.RoleUser
		if i == current || strictDone {
			continue
		}
		safe, ok := redact(out[i].Content)
		if !ok {
			safe = degradeUserContent(out[i].Content)
		}
		out[i].Content = safe
	}
	return out
}

func redactAll(texts []string, redact redactFunc) []string {
	var out []string
	for _, text := range texts {
		if safe, ok := redact(text); ok {
			out = append(out, safe)
		}
	}
	return out
}

func redactMemories(memories []*entity.HealthMemory, redact redactFunc) []*entity.HealthMemory {
	var out []*entity.HealthMemory
	for _, memory := range memories {
		if safe, ok := redact(memory.Content); ok {
			redacted := *memory
			redacted.Content = safe
			out = append(out, &redacted)
		}
	}
	return out
}
