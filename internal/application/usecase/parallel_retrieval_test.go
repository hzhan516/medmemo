package usecase

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/internal/domain/repository"
)

const rendezvousTimeout = 2 * time.Second

// rendezvous 只有当所有参与方同时在执行中才放行，串行调用会超时。
type rendezvous struct {
	arrived sync.WaitGroup
}

func newRendezvous(parties int) *rendezvous {
	r := &rendezvous{}
	r.arrived.Add(parties)
	return r
}

func (r *rendezvous) meet() bool {
	r.arrived.Done()
	done := make(chan struct{})
	go func() {
		r.arrived.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(rendezvousTimeout):
		return false
	}
}

type meetingRepo struct {
	repository.KnowledgeRepository
	point                   *rendezvous
	keywordMet, vectorMet   bool
	keywordOnly, vectorOnly []*repository.KnowledgeSearchResult
}

func (r *meetingRepo) SearchKeyword(context.Context, []string, int) ([]*repository.KnowledgeSearchResult, error) {
	r.keywordMet = r.point.meet()
	return r.keywordOnly, nil
}

func (r *meetingRepo) SearchVector(context.Context, []float32, int) ([]*repository.KnowledgeSearchResult, error) {
	if r.point != nil {
		r.vectorMet = r.point.meet()
	}
	return r.vectorOnly, nil
}

type meetingMemory struct {
	point *rendezvous
	met   bool
}

func (m *meetingMemory) RetrieveForContext(context.Context, string, string, int) ([]*entity.HealthMemory, error) {
	m.met = m.point.meet()
	return nil, nil
}

func newMeetingSearch(repo *meetingRepo, weights RetrievalWeights) *KnowledgeSearchService {
	emb := &searchEmbeddingStub{available: true, embedSingle: []float32{0.1}}
	return NewKnowledgeSearchService(repo, NewKnowledgeTokenizer(), emb, nil, weights)
}

func TestRetrieval_MemoryKeywordAndVectorRunConcurrently(t *testing.T) {
	point := newRendezvous(3)
	repo := &meetingRepo{point: point}
	memory := &meetingMemory{point: point}
	orch := NewChatOrchestrator(ChatOrchestratorDeps{
		MemoryRetriever: memory,
		KnowledgeSearch: newMeetingSearch(repo, DefaultRetrievalWeights()),
		CitationBuilder: NewCitationBuilder(repo),
	})

	memories, _ := orch.recall(context.Background(), "c1", "hypertension")

	assert.Empty(t, memories)
	assert.True(t, memory.met && repo.keywordMet && repo.vectorMet, "three paths must overlap")
}

func TestSearch_WeightsDecideWhichPathRanksFirst(t *testing.T) {
	hit := func(id string) []*repository.KnowledgeSearchResult {
		return []*repository.KnowledgeSearchResult{{ChunkID: id, DocumentID: id, Content: "note"}}
	}
	for _, tt := range []struct {
		weights RetrievalWeights
		first   string
		count   int
	}{
		{RetrievalWeights{Keyword: 2, Vector: 1}, "kw", 2},
		{RetrievalWeights{Keyword: 1, Vector: 2}, "vec", 2},
		{RetrievalWeights{Keyword: 1, Vector: 0}, "kw", 1},
		{RetrievalWeights{Keyword: 0, Vector: 1}, "vec", 1},
	} {
		repo := &meetingRepo{keywordOnly: hit("kw"), vectorOnly: hit("vec"), point: newRendezvous(1)}
		if tt.weights.Vector > 0 && tt.weights.Keyword > 0 {
			repo.point = newRendezvous(2)
		}
		out, err := newMeetingSearch(repo, tt.weights).Search(context.Background(), "hypertension", 5)
		require.NoError(t, err)
		require.Len(t, out, tt.count, "%+v", tt.weights)
		assert.Equal(t, tt.first, out[0].ChunkID, "%+v", tt.weights)
	}
}
