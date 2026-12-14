package usecase

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/pkg/models"
)

// degradingOrchestrator 带一条无法检查的记忆，严格级只有移除它才能发送
func degradingOrchestrator(t *testing.T, client *mockLLMClient) *ChatOrchestrator {
	t.Helper()
	return NewChatOrchestrator(ChatOrchestratorDeps{
		ProviderStore:   &mockProviderStore{provider: cloudProvider()},
		LLMFactory:      &mockLLMClientFactory{client: client},
		DeidPipeline:    phoneMasker{failOnContext: true},
		Compliance:      newTestComplianceChecker(t, mustEmptyRulesPath(t)),
		IntentResolver:  NewIntentResolver(NewQueryExpansionService()),
		LocalAnswer:     NewLocalAnswerService(NewLocalAnswerConfig()),
		FactRepo:        &mockFactRepository{},
		MemoryRetriever: &mockMemoryQuerier{memories: []*entity.HealthMemory{{Content: "虚构档案 机密"}}},
	})
}

func strictRequest() ChatRequest {
	return ChatRequest{
		ConversationID:       "c",
		Messages:             []models.Message{{Role: models.RoleUser, Content: "电话 " + syntheticPhone}},
		ProviderID:           "p",
		TurnID:               "a1",
		DesensitizationLevel: models.DesensitizationStrict,
	}
}

func pendingApproval(t *testing.T, orch *ChatOrchestrator, req ChatRequest) *ApprovalRequiredError {
	t.Helper()
	_, err := orch.Execute(context.Background(), req)
	var required *ApprovalRequiredError
	require.True(t, errors.As(err, &required), "got %v", err)
	return required
}

func TestStrictDegraded_SendsOnceAndExactlyThePreview(t *testing.T) {
	client := &mockLLMClient{chatReply: "好的"}
	orch := degradingOrchestrator(t, client)
	req := strictRequest()

	required := pendingApproval(t, orch, req)

	assert.Empty(t, client.lastMessages, "nothing is sent before the user confirms")
	assert.Equal(t, []string{removedContext}, required.Removed)
	assert.Equal(t, "https://api.moonshot.cn", required.Destination.Endpoint)
	require.Len(t, required.Preview, 1)
	assert.Equal(t, "电话 {{PHONE_1}}", required.Preview[0].Content)

	req.ApprovalToken = required.Token
	_, err := orch.Execute(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, required.Preview, client.lastMessages)

	client.lastMessages = nil
	_, err = orch.Execute(context.Background(), req)
	require.ErrorIs(t, err, ErrApprovalInvalid, "a second click cannot send again")
	assert.Empty(t, client.lastMessages)
}

func TestStrictDegraded_ApprovalIsVoidedByAnyChange(t *testing.T) {
	changes := map[string]func(*ChatOrchestrator, *ChatRequest){
		"edited content": func(_ *ChatOrchestrator, r *ChatRequest) { r.Messages[0].Content = "别的内容" },
		"other turn":     func(_ *ChatOrchestrator, r *ChatRequest) { r.TurnID = "a2" },
		"other provider": func(_ *ChatOrchestrator, r *ChatRequest) { r.ProviderID = "q" },
		"level changed":  func(_ *ChatOrchestrator, r *ChatRequest) { r.DesensitizationLevel = models.DesensitizationStandard },
		"forged token":   func(_ *ChatOrchestrator, r *ChatRequest) { r.ApprovalToken = strings.Repeat("0", 32) },
		"cancelled":      func(o *ChatOrchestrator, r *ChatRequest) { o.CancelApproval(r.ConversationID) },
		"expired": func(o *ChatOrchestrator, _ *ChatRequest) {
			o.approvals.now = func() time.Time { return time.Now().Add(approvalTTL + time.Second) }
		},
		"other conversation": func(_ *ChatOrchestrator, r *ChatRequest) { r.ConversationID = "d" },
	}
	for name, change := range changes {
		client := &mockLLMClient{}
		orch := degradingOrchestrator(t, client)
		req := strictRequest()
		req.ApprovalToken = pendingApproval(t, orch, req).Token

		change(orch, &req)
		_, err := orch.Execute(context.Background(), req)

		assert.ErrorIs(t, err, ErrApprovalInvalid, name)
		assert.Empty(t, client.lastMessages, name)
	}
}

func TestStrict_BlocksWhenTheQuestionItselfCannotBeChecked(t *testing.T) {
	client := &mockLLMClient{}
	orch := degradingOrchestrator(t, client)
	req := strictRequest()
	req.Messages[0].Content = "虚构档案"

	_, err := orch.Execute(context.Background(), req)

	require.ErrorIs(t, err, ErrRedactionBlocked)
	assert.Empty(t, client.lastMessages)
}

// The level alone decides; where the model runs does not.
func TestDesensitizationLevel_AppliesToEveryModel(t *testing.T) {
	providers := map[string]*models.ProviderConfig{
		"cloud":    cloudProvider(),
		"loopback": {ID: "p", Type: models.ProviderOllama, APIHost: "http://127.0.0.1:11434"},
	}
	for name, provider := range providers {
		for level, sent := range map[models.DesensitizationLevel]string{
			models.DesensitizationOff:      syntheticPhone,
			models.DesensitizationStandard: "{{PHONE_1}}",
		} {
			client := &mockLLMClient{chatReply: "好的"}
			orch := degradingOrchestrator(t, client)
			orch.deidPipeline = phoneMasker{}
			orch.providerStore = &mockProviderStore{provider: provider}
			req := strictRequest()
			req.DesensitizationLevel = level

			_, err := orch.Execute(context.Background(), req)

			require.NoError(t, err, name)
			assert.Contains(t, client.lastMessages[len(client.lastMessages)-1].Content, sent, "%s %s", name, level)
		}
	}
}
