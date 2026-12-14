package usecase

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/internal/domain/repository"
	"github.com/hzhan516/medmemo/pkg/models"
)

const syntheticPhone = "13800138000"

// phoneMasker stands in for the de-identification pipeline.
type phoneMasker struct{ failOnContext bool }

func (m phoneMasker) Execute(_ context.Context, raw string, _ models.DesensitizationLevel) (models.DeidentifyResult, error) {
	if m.failOnContext && strings.Contains(raw, "虚构档案") {
		return models.DeidentifyResult{}, errors.New("ner unavailable")
	}
	const placeholder = "{{PHONE_1}}"
	return models.DeidentifyResult{
		SafeText:    strings.ReplaceAll(raw, syntheticPhone, placeholder),
		Placeholder: map[string]string{placeholder: syntheticPhone},
	}, nil
}

type oneDocumentRepo struct {
	repository.KnowledgeRepository
	title string
}

func (r oneDocumentRepo) SearchKeyword(context.Context, []string, int) ([]*repository.KnowledgeSearchResult, error) {
	return []*repository.KnowledgeSearchResult{{ChunkID: "d-0", DocumentID: "d", Content: "虚构档案 联系电话 " + syntheticPhone}}, nil
}

func (r oneDocumentRepo) FindDocument(context.Context, string) (*entity.KnowledgeDocument, error) {
	return &entity.KnowledgeDocument{DocumentID: "d", Title: r.title, Citation: r.title + ".md"}, nil
}

func preparedWithContext(t *testing.T, provider *models.ProviderConfig, deid Deidentifier) string {
	t.Helper()
	repo := oneDocumentRepo{title: "笔记"}
	orch := NewChatOrchestrator(ChatOrchestratorDeps{
		ProviderStore: &mockProviderStore{provider: provider},
		LLMFactory:    &mockLLMClientFactory{client: &mockLLMClient{}},
		DeidPipeline:  deid,
		MemoryRetriever: &mockMemoryQuerier{memories: []*entity.HealthMemory{
			{Content: "虚构档案 紧急联系人 " + syntheticPhone},
		}},
		KnowledgeSearch: NewKnowledgeSearchService(repo, NewKnowledgeTokenizer(), nil, nil, DefaultRetrievalWeights()),
		CitationBuilder: NewCitationBuilder(repo),
	})
	prepared := orch.PreparePrompt(context.Background(), ChatRequest{
		Messages:             []models.Message{{Role: models.RoleUser, Content: "联系电话是多少"}},
		ProviderID:           "p",
		DesensitizationLevel: models.DesensitizationStandard,
	})
	var all strings.Builder
	for _, m := range prepared.Messages {
		all.WriteString(m.Content + "\n")
	}
	return all.String()
}

func cloudProvider() *models.ProviderConfig {
	return &models.ProviderConfig{ID: "p", Type: models.ProviderKimi, APIHost: "https://api.moonshot.cn"}
}

func TestPreparePrompt_DeidentifiesInjectedContextForCloud(t *testing.T) {
	outbound := preparedWithContext(t, cloudProvider(), phoneMasker{})

	assert.NotContains(t, outbound, syntheticPhone)
	assert.NotContains(t, outbound, "{{PHONE_1}}", "context placeholders would collide with the user's own")
	assert.Equal(t, 2, strings.Count(outbound, "虚构档案"), "memory and knowledge stay usable")
}

func TestPreparePrompt_StandardBlocksWhenInjectedContextCannotBeChecked(t *testing.T) {
	orch := NewChatOrchestrator(ChatOrchestratorDeps{
		ProviderStore:   &mockProviderStore{provider: cloudProvider()},
		LLMFactory:      &mockLLMClientFactory{client: &mockLLMClient{}},
		DeidPipeline:    phoneMasker{failOnContext: true},
		MemoryRetriever: &mockMemoryQuerier{memories: []*entity.HealthMemory{{Content: "虚构档案"}}},
	})

	prepared := orch.PreparePrompt(context.Background(), ChatRequest{
		Messages:             []models.Message{{Role: models.RoleUser, Content: "联系电话是多少"}},
		ProviderID:           "p",
		DesensitizationLevel: models.DesensitizationStandard,
	})

	require.ErrorIs(t, prepared.Err, ErrRedactionBlocked)
	assert.Empty(t, prepared.Messages)
}

func TestPreparePrompt_KeepsContextVerbatimForLocalModels(t *testing.T) {
	outbound := preparedWithContext(t, &models.ProviderConfig{ID: "p", Type: models.ProviderOllama, APIHost: "http://127.0.0.1:11434"}, phoneMasker{})

	assert.Contains(t, outbound, syntheticPhone)
}

func TestConfidence_RenamingAUserDocumentDoesNotRaiseSourceTrust(t *testing.T) {
	orch := NewChatOrchestrator(ChatOrchestratorDeps{ConfidenceAggregator: NewConfidenceAggregator()})
	for _, title := range []string{"我的笔记", "高血压诊疗指南", "expert consensus"} {
		result := orch.calculateConfidence(context.Background(), "可能与休息有关。", nil,
			[]entity.KnowledgeCitation{{ID: "d", Title: title}})
		assert.InDelta(t, 70.0, result.Breakdown["knowledge_source"], 0.001, title)
	}
}

func TestPreparePrompt_DeidentifiesEarlierTurnsForCloud(t *testing.T) {
	orch := NewChatOrchestrator(ChatOrchestratorDeps{
		ProviderStore: &mockProviderStore{provider: cloudProvider()},
		LLMFactory:    &mockLLMClientFactory{client: &mockLLMClient{}},
		DeidPipeline:  phoneMasker{},
	})

	prepared := orch.PreparePrompt(context.Background(), ChatRequest{
		Messages: []models.Message{
			{Role: models.RoleUser, Content: "我的电话是 " + syntheticPhone},
			{Role: models.RoleAssistant, Content: "已记录 " + syntheticPhone},
			{Role: models.RoleUser, Content: "再发一次 " + syntheticPhone},
		},
		ProviderID:           "p",
		DesensitizationLevel: models.DesensitizationStandard,
	})

	require.Len(t, prepared.Messages, 3)
	assert.Equal(t, "我的电话是 [已脱敏]", prepared.Messages[0].Content)
	assert.Equal(t, "已记录 [已脱敏]", prepared.Messages[1].Content)
	assert.Equal(t, "再发一次 {{PHONE_1}}", prepared.Messages[2].Content, "the current question stays restorable")
}
