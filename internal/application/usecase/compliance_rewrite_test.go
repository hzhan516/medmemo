package usecase

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/application"
	"github.com/hzhan516/medmemo/pkg/models"
)

// 行内改写规则命中后，用户看到的必须是改写后的句子，而不是原文。
func TestChat_ShowsTheRewrittenWording(t *testing.T) {
	rules, err := application.NewComplianceInterceptor("../../../resources/rules/compliance_rules_v1.json")
	require.NoError(t, err)
	compliance := &RuleComplianceChecker{interceptor: rules}
	model := &mockLLMClient{chatReply: "根据描述，你患有高血压。", streamChunks: []string{"根据描述，你患有", "高血压。"}}
	orch := NewChatOrchestrator(ChatOrchestratorDeps{
		LLMFactory:     &mockLLMClientFactory{client: model},
		ProviderStore:  &mockProviderStore{provider: &models.ProviderConfig{ID: "p", Type: models.ProviderOllama, APIHost: "http://127.0.0.1:11434"}},
		Compliance:     compliance,
		DeidPipeline:   phoneMasker{},
		IntentResolver: NewIntentResolver(NewQueryExpansionService()),
		LocalAnswer:    NewLocalAnswerService(NewLocalAnswerConfig()),
	})
	request := ChatRequest{ProviderID: "p", Messages: []models.Message{{Role: models.RoleUser, Content: "血压偏高"}}}

	response, err := orch.Execute(context.Background(), request)
	require.NoError(t, err)
	_, _, streamed, err := orch.StreamExecute(context.Background(), request, func(string) {})
	require.NoError(t, err)

	for _, reply := range []string{response.Reply, streamed} {
		assert.NotContains(t, reply, "你患有")
		assert.Contains(t, reply, "您的情况可能与高血压有关")
	}
}
