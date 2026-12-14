package usecase

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/internal/domain/repository"
)

const (
	pathLatency     = 200 * time.Millisecond
	latencyOverhead = 20 * time.Millisecond // 台账 071.1 的上限：max(各路)+20ms
)

type slowRepo struct{ repository.KnowledgeRepository }

func (slowRepo) SearchKeyword(context.Context, []string, int) ([]*repository.KnowledgeSearchResult, error) {
	time.Sleep(pathLatency)
	return nil, nil
}

func (slowRepo) SearchVector(context.Context, []float32, int) ([]*repository.KnowledgeSearchResult, error) {
	time.Sleep(pathLatency)
	return nil, nil
}

type slowMemory struct{}

func (slowMemory) RetrieveForContext(context.Context, string, string, int) ([]*entity.HealthMemory, error) {
	time.Sleep(pathLatency)
	return nil, nil
}

func TestRetrieval_TotalLatencyFollowsTheSlowestPath(t *testing.T) {
	emb := &searchEmbeddingStub{available: true, embedSingle: []float32{0.1}}
	orch := NewChatOrchestrator(ChatOrchestratorDeps{
		MemoryRetriever: slowMemory{},
		KnowledgeSearch: NewKnowledgeSearchService(slowRepo{}, NewKnowledgeTokenizer(), emb, nil, DefaultRetrievalWeights()),
		CitationBuilder: NewCitationBuilder(slowRepo{}),
	})

	start := time.Now()
	orch.recall(context.Background(), "c1", "hypertension")

	assert.Less(t, time.Since(start), pathLatency+latencyOverhead)
}
