package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/hzhan516/medmemo/internal/application"
	"github.com/hzhan516/medmemo/internal/application/usecase"
	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/pkg/models"
)

// ResolveFactRequest 是前端对一条待核实记录的处理。
type ResolveFactRequest struct {
	ConversationID string `json:"conversation_id"`
	FactID         string `json:"fact_id"`
	Choice         string `json:"choice"`
	Value          string `json:"value"`
	// ObservedDate 为 YYYY-MM-DD，仅更新数据时使用。
	ObservedDate string `json:"observed_date"`
}

// ResolveFactConfirmation 记录"仍大致如此 / 更新数据 / 本次不用 / 撤回"。
func (a *WailsApp) ResolveFactConfirmation(req ResolveFactRequest) error {
	defer a.voidApprovals()
	ctx, cancel := context.WithTimeout(a.ctx, 5*time.Second)
	defer cancel()

	resolution := usecase.FactResolution{
		ConversationID: models.ConversationID(req.ConversationID),
		FactID:         req.FactID,
		Choice:         usecase.FactChoice(req.Choice),
		Value:          req.Value,
	}
	if resolution.Choice == usecase.FactUpdate {
		observed, err := measurementTime(req.ObservedDate, time.Now())
		if err != nil {
			return err
		}
		resolution.ObservedAt = observed
	}
	if err := a.chatOrchestrator.ResolveFact(ctx, resolution); err != nil {
		return fmt.Errorf("failed to resolve fact confirmation: %w", err)
	}
	return nil
}

// measurementTime 把日期转为测量时间：当天取当前时刻，其余取当日零点，避免高估新鲜度。
func measurementTime(date string, now time.Time) (time.Time, error) {
	if date == now.Format(time.DateOnly) {
		return now, nil
	}
	parsed, err := time.ParseInLocation(time.DateOnly, date, now.Location())
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid measurement date: %w", err)
	}
	return parsed, nil
}

// factConfirmationBlocksSend 在任何模型调用前核实问题依赖的记录，并移除本次跳过的值。
// 紧急情形不追问，过期记录由上下文组装阶段排除。
func (a *WailsApp) factConfirmationBlocksSend(ctx context.Context, chatReq *usecase.ChatRequest, aiMessageID string) bool {
	if a.chatOrchestrator == nil {
		return false
	}
	chatReq.Messages = a.chatOrchestrator.ScrubSkipped(chatReq.ConversationID, chatReq.Messages)

	query := lastUserContent(chatReq.Messages)
	if query == "" || application.EvaluateEmergency(query).Level != application.LevelNone {
		return false
	}
	pending, err := a.chatOrchestrator.PendingFacts(ctx, chatReq.ConversationID, query)
	if err != nil {
		// 过期记录仍会在组装阶段被排除，因此这里不阻断对话。
		fmt.Printf("[fact-confirm] check failed: %v\n", err)
		return false
	}
	if len(pending) == 0 {
		return false
	}
	a.safeEventsEmit("chat:fact:confirm", map[string]any{
		"conversation_id": string(chatReq.ConversationID),
		"ai_message_id":   aiMessageID,
		"facts":           factPrompts(pending),
	})
	return true
}

func lastUserContent(messages []models.Message) string {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == models.RoleUser {
			return messages[i].Content
		}
	}
	return ""
}

func factPrompts(facts []*entity.ExtractedFact) []map[string]any {
	prompts := make([]map[string]any, 0, len(facts))
	for _, f := range facts {
		observed := ""
		if f.ObservedAt != nil {
			observed = f.ObservedAt.Local().Format(time.DateOnly)
		}
		prompts = append(prompts, map[string]any{
			"fact_id":       f.FactID,
			"label":         strings.TrimSpace(f.Predicate + " " + f.Object),
			"observed_date": observed,
			"recorded_date": f.CreatedAt.Local().Format(time.DateOnly),
		})
	}
	return prompts
}
