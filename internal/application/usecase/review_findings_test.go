package usecase

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/pkg/models"
)

// An identifier that straddles the title input limit must be redacted before the cut.
func TestGenerateTitle_RedactsBeforeTruncating(t *testing.T) {
	client := &mockLLMClient{chatReply: "睡眠咨询"}
	orch := degradingOrchestrator(t, client)
	target, err := resolveTarget(context.Background(), orch.providerStore, orch.llmFactory, "p")
	require.NoError(t, err)
	question := strings.Repeat("问", titleInputRunes-8) + syntheticPhone

	_, err = orch.GenerateTitle(context.Background(), AcceptedTurn{"c", question, target, models.DesensitizationStandard})

	require.NoError(t, err)
	require.Len(t, client.lastMessages, 2)
	assert.NotContains(t, client.lastMessages[1].Content, syntheticPhone[:6])
}

func TestScrubSkippedText_KeepsTheOtherConversationsSkips(t *testing.T) {
	orch := degradingOrchestrator(t, &mockLLMClient{})
	orch.confirmations.put("b", &entity.ExtractedFact{FactID: "w", Predicate: "体重", Object: "65公斤"}, FactSkip)

	orch.ScrubSkippedText("a", "65公斤")

	assert.NotContains(t, orch.ScrubSkippedText("b", "我 65公斤"), "65公斤")
}

// Compression rewrites the history that was approved; the user's resend is still the same request.
func TestApproval_SurvivesHistoryRewrittenBeforeTheFirstSend(t *testing.T) {
	client := &mockLLMClient{chatReply: "好的"}
	orch := degradingOrchestrator(t, client)
	submitted := strictRequest()
	submitted.Submitted = submitted.Messages
	compressed := submitted
	compressed.Messages = append([]models.Message{{Role: models.RoleSystem, Content: "摘要"}}, submitted.Messages...)
	required := pendingApproval(t, orch, compressed)

	resend := submitted
	resend.ApprovalToken = required.Token
	_, err := orch.Execute(context.Background(), resend)

	require.NoError(t, err)
	assert.Equal(t, required.Preview, client.lastMessages)
}
