package usecase

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/pkg/models"
)

// 后台协程里的 panic 不经过调用方的 recover，会直接退出整个应用。
type panickingMemories struct{}

func (panickingMemories) RetrieveForContext(context.Context, string, string, int) ([]*entity.HealthMemory, error) {
	panic("memory module broke")
}

type panickingEmbedder struct{ searchEmbeddingStub }

func (*panickingEmbedder) IsAvailable() bool { return true }
func (*panickingEmbedder) EmbedSingle(context.Context, string) ([]float32, error) {
	panic("embedding module broke")
}

type listingFacts struct{ *stubFactRepository }

func (r listingFacts) ListByStatus(context.Context, entity.FactStatus, int, int) ([]*entity.ExtractedFact, error) {
	return []*entity.ExtractedFact{r.facts["f1"]}, nil
}

func TestPreparePrompt_SurvivesPanickingRecallModules(t *testing.T) {
	repo := oneDocumentRepo{title: "笔记"}
	orch := NewChatOrchestrator(ChatOrchestratorDeps{
		LLMFactory:      &mockLLMClientFactory{client: &mockLLMClient{}},
		ProviderStore:   &mockProviderStore{provider: cloudProvider()},
		DeidPipeline:    phoneMasker{},
		MemoryRetriever: panickingMemories{},
		KnowledgeSearch: NewKnowledgeSearchService(repo, NewKnowledgeTokenizer(), &panickingEmbedder{}, nil, DefaultRetrievalWeights()),
		CitationBuilder: NewCitationBuilder(repo),
	})

	prepared := orch.PreparePrompt(context.Background(), ChatRequest{
		Messages: []models.Message{{Role: models.RoleUser, Content: "联系电话是多少"}}, ProviderID: "p",
	})

	require.Len(t, prepared.Citations, 1, "keyword results survive the failed vector path")
	assert.Equal(t, entity.CitationKnowledge, prepared.Citations[0].SourceType)
}

func TestMemoryRetriever_SurvivesAPanickingPath(t *testing.T) {
	facts := map[string]*entity.ExtractedFact{"f1": {
		FactID: "f1", Subject: "用户", Predicate: "体重是", Object: "60公斤",
		Confidence: 0.9, Status: entity.FactStatusApproved, CreatedAt: time.Now(),
	}}
	retriever := NewMemoryRetriever(&panickingEmbedder{}, &stubEmbeddingRepository{}, listingFacts{&stubFactRepository{facts: facts}},
		nil, NewDecayScorer(), nil, nil, nil)

	memories, err := retriever.RetrieveForContext(context.Background(), "体重", "session", 3)

	require.NoError(t, err)
	assert.NotEmpty(t, memories, "the other recall paths still answer")
}
