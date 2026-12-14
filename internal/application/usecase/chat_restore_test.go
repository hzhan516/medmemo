package usecase

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/pkg/models"
)

const (
	syntheticName   = "王小明"
	namePlaceholder = "{{per_0a1b2c3d}}"
)

// nameMasker behaves like the NER stage at its worst: it finds the name in a
// self-introduction only, and reports the mapping as irreversible (LocalRestore).
type nameMasker struct{}

func (nameMasker) Execute(_ context.Context, raw string, _ models.DesensitizationLevel) (models.DeidentifyResult, error) {
	if !strings.Contains(raw, "我叫"+syntheticName) {
		return models.DeidentifyResult{SafeText: raw}, nil
	}
	return models.DeidentifyResult{
		SafeText:     strings.ReplaceAll(raw, syntheticName, namePlaceholder),
		LocalRestore: map[string]string{namePlaceholder: syntheticName},
	}, nil
}

type chunkedLLM struct {
	mockLLMClient
	chunks []string
	sent   []models.Message
}

func (c *chunkedLLM) StreamChat(_ context.Context, messages []models.Message, emit func(string)) (*models.TokenUsage, error) {
	c.sent = messages
	for _, chunk := range c.chunks {
		emit(chunk)
	}
	return &models.TokenUsage{}, nil
}

func streamThroughCloud(t *testing.T, level models.DesensitizationLevel, client *chunkedLLM, messages ...models.Message) (string, string) {
	t.Helper()
	orch := NewChatOrchestrator(ChatOrchestratorDeps{
		ProviderStore:  &mockProviderStore{provider: &models.ProviderConfig{ID: "p", Type: models.ProviderOpenAI, APIHost: "https://api.example.invalid"}},
		LLMFactory:     &mockLLMClientFactory{client: client},
		DeidPipeline:   nameMasker{},
		Compliance:     newTestComplianceChecker(t, mustEmptyRulesPath(t)),
		IntentResolver: NewIntentResolver(NewQueryExpansionService()),
	})
	var shown strings.Builder
	_, _, final, err := orch.StreamExecute(context.Background(), ChatRequest{
		Messages: messages, ProviderID: "p", DesensitizationLevel: level,
	}, func(chunk string) { shown.WriteString(chunk) })
	require.NoError(t, err)
	return shown.String(), final
}

func TestStreamExecute_ShowsOriginalsLocallyEvenAcrossChunks(t *testing.T) {
	for _, level := range []models.DesensitizationLevel{models.DesensitizationStandard, models.DesensitizationStrict} {
		client := &chunkedLLM{chunks: []string{"你好，{", "{per_0a1b", "2c3d}", "}。花括号 {保留} {{"}}

		shown, final := streamThroughCloud(t, level, client,
			models.Message{Role: models.RoleUser, Content: "我叫" + syntheticName})

		assert.Equal(t, "你好，王小明。花括号 {保留} {{", shown, level)
		assert.Equal(t, shown, final, level)
	}
}

func TestStreamExecute_RestoredReplyIsRedactedBeforeItIsSentAgain(t *testing.T) {
	for _, level := range []models.DesensitizationLevel{models.DesensitizationStandard, models.DesensitizationStrict} {
		client := &chunkedLLM{chunks: []string{"好的"}}

		streamThroughCloud(t, level, client,
			models.Message{Role: models.RoleUser, Content: "我叫" + syntheticName},
			models.Message{Role: models.RoleAssistant, Content: "好的，王小明。"},
			models.Message{Role: models.RoleUser, Content: "王小明的血压正常吗"})

		require.NotEmpty(t, client.sent)
		for _, m := range client.sent {
			assert.NotContains(t, m.Content, syntheticName, "%s %s", level, m.Role)
		}
	}
}

func TestApplyLLMSelfSummarize_RestoresNamesInTheLocalSummary(t *testing.T) {
	client := &recordingMockLLMClient{chatReply: "摘要：" + namePlaceholder + "咨询血压", available: true}
	svc := newTestCompressionService(t, client, &cloudProviderStore{apiHost: "https://api.example.invalid"}, nameMasker{})

	compressed, fallback, err := svc.applyLLMSelfSummarize(context.Background(), []models.Message{
		{Role: models.RoleUser, Content: "你好"},
		{Role: models.RoleUser, Content: "我叫" + syntheticName},
		{Role: models.RoleAssistant, Content: "收到"},
	}, "cloud", CompressionConfig{Strategy: StrategyLLMSelfSummarize, AnchorCount: 1, RecentCount: 1})

	require.NoError(t, err)
	require.False(t, fallback)
	assert.NotContains(t, client.lastMessages[0].Content, syntheticName)
	assert.Equal(t, "摘要："+syntheticName+"咨询血压", compressed[1].Content)
}
