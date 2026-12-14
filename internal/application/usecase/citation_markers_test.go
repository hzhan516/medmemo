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

func offeredSources() []entity.KnowledgeCitation {
	return []entity.KnowledgeCitation{
		{Marker: 1, SourceType: entity.CitationMemory, ID: "m"},
		{Marker: 2, SourceType: entity.CitationKnowledge, ID: "d"},
	}
}

func TestResolveCitations(t *testing.T) {
	cases := []struct {
		name, reply, want string
		used              []string
	}{
		{"only marked sources are cited", "注意休息[2]。", "注意休息[2]。", []string{"d"}},
		{"variants are normalised", "注意休息【1，2】。", "注意休息[1][2]。", []string{"m", "d"}},
		{"unknown numbers are removed", "注意休息[7][2,9]。", "注意休息[2]。", []string{"d"}},
		{"nothing marked, nothing cited", "注意休息。", "注意休息。", nil},
		{"links are not markers", "见[1](https://example.com)。", "见[1](https://example.com)。", nil},
	}
	for _, c := range cases {
		reply, used := resolveCitations(c.reply, offeredSources())
		assert.Equal(t, c.want, reply, c.name)
		var ids []string
		for _, u := range used {
			ids = append(ids, u.ID)
		}
		assert.Equal(t, c.used, ids, c.name)
	}
	reply, _ := resolveCitations("数组[3]的下标", nil)
	assert.Equal(t, "数组[3]的下标", reply, "no sources offered, text is left alone")
	assert.Equal(t, "你患有高血压", stripMarkers("你患有[1]高血压"))
}

func TestPreparePrompt_NumbersSourcesAndKeepsLocalText(t *testing.T) {
	for _, level := range []*models.ProviderConfig{cloudProvider(), {ID: "p", Type: models.ProviderOllama, APIHost: "http://127.0.0.1:11434"}} {
		repo := oneDocumentRepo{title: "笔记"}
		orch := NewChatOrchestrator(ChatOrchestratorDeps{
			LLMFactory:      &mockLLMClientFactory{client: &mockLLMClient{}},
			ProviderStore:   &mockProviderStore{provider: level},
			DeidPipeline:    phoneMasker{},
			MemoryRetriever: &mockMemoryQuerier{memories: []*entity.HealthMemory{{ID: "mem_1", Content: "虚构档案 紧急联系人 " + syntheticPhone}}},
			KnowledgeSearch: NewKnowledgeSearchService(repo, NewKnowledgeTokenizer(), nil, nil, DefaultRetrievalWeights()),
			CitationBuilder: NewCitationBuilder(repo),
		})
		prepared := orch.PreparePrompt(context.Background(), ChatRequest{
			Messages: []models.Message{
				{Role: models.RoleUser, Content: "你好"},
				{Role: models.RoleAssistant, Content: "上次的回答[1]。"},
				{Role: models.RoleUser, Content: "联系电话是多少"},
			},
			ProviderID: "p", DesensitizationLevel: models.DesensitizationStandard,
		})
		var all strings.Builder
		for _, m := range prepared.Messages {
			all.WriteString(m.Content + "\n")
		}
		assert.Contains(t, all.String(), "[1] 虚构档案 紧急联系人")
		assert.Contains(t, all.String(), "[2] 虚构档案 联系电话")
		assert.Contains(t, all.String(), "上次的回答。", "old markers would be copied into the new answer")
		require.Len(t, prepared.Citations, 2)
		memory, document := prepared.Citations[0], prepared.Citations[1]
		assert.Equal(t, entity.CitationMemory, memory.SourceType)
		assert.Equal(t, "mem_1", memory.ID)
		assert.Contains(t, memory.Snippet, syntheticPhone, "the snippet is shown on this device")
		assert.Equal(t, entity.CitationKnowledge, document.SourceType)
		assert.Equal(t, "d-0", document.ChunkID)
	}
}

func TestPreparePrompt_DoesNotOfferWhatItCannotSend(t *testing.T) {
	repo := oneDocumentRepo{title: "笔记"}
	orch := NewChatOrchestrator(ChatOrchestratorDeps{
		LLMFactory:      &mockLLMClientFactory{client: &mockLLMClient{}},
		ProviderStore:   &mockProviderStore{provider: cloudProvider()},
		DeidPipeline:    phoneMasker{failOnContext: true},
		KnowledgeSearch: NewKnowledgeSearchService(repo, NewKnowledgeTokenizer(), nil, nil, DefaultRetrievalWeights()),
		CitationBuilder: NewCitationBuilder(repo),
	})
	prepared := orch.PreparePrompt(context.Background(), ChatRequest{
		Messages:   []models.Message{{Role: models.RoleUser, Content: "联系电话是多少"}},
		ProviderID: "p", DesensitizationLevel: models.DesensitizationStandard,
	})
	assert.Empty(t, prepared.Citations)
}

func TestConfidence_MemoriesAreNotKnowledgeSources(t *testing.T) {
	orch := NewChatOrchestrator(ChatOrchestratorDeps{ConfidenceAggregator: NewConfidenceAggregator()})
	memoryOnly := orch.calculateConfidence(context.Background(), "可能与休息有关。", nil, offeredSources()[:1])
	none := orch.calculateConfidence(context.Background(), "可能与休息有关。", nil, nil)
	assert.InDelta(t, none.Breakdown["knowledge_source"], memoryOnly.Breakdown["knowledge_source"], 0.001)
	assert.Len(t, memoryOnly.Citations, 1)
}
