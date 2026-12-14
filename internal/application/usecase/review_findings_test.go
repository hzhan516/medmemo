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

type probedClient struct {
	mockLLMClient
	remote bool
	err    error
}

func (p *probedClient) ModelIsRemote(context.Context) (bool, error) { return p.remote, p.err }

func TestResolveTarget_OllamaLocalityNeedsTheServersAnswer(t *testing.T) {
	provider := &mockProviderStore{provider: &models.ProviderConfig{ID: "p", Type: models.ProviderOllama, APIHost: "http://127.0.0.1:11434", ModelID: "alias"}}
	for name, c := range map[string]struct {
		client *probedClient
		local  bool
	}{
		"runs here":   {&probedClient{}, true},
		"cloud alias": {&probedClient{remote: true}, false},
		"unknown":     {&probedClient{err: context.DeadlineExceeded}, false},
	} {
		target, err := resolveTarget(context.Background(), provider, &mockLLMClientFactory{client: c.client}, "p")

		require.NoError(t, err, name)
		assert.Equal(t, c.local, target.local, name)
	}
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

// A provider declared "local" may still point at Ollama; what answers decides.
func TestResolveTarget_AsksWheneverTheClientCanAnswer(t *testing.T) {
	provider := &mockProviderStore{provider: &models.ProviderConfig{ID: "p", Type: models.ProviderLocal, APIHost: "http://localhost:11434", ModelID: "alias"}}

	target, err := resolveTarget(context.Background(), provider, &mockLLMClientFactory{client: &probedClient{remote: true}}, "p")

	require.NoError(t, err)
	assert.False(t, target.local)
}
