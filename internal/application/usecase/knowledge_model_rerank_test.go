package usecase

import (
	"context"
	"errors"
	"testing"

	"github.com/hzhan516/medmemo/internal/domain/repository"
	"github.com/stretchr/testify/assert"
)

type crossEncoderStub struct {
	scores map[string]float32
	err    error
	calls  int
}

func (c *crossEncoderStub) RerankerAvailable() bool { return c.scores != nil || c.err != nil }

func (c *crossEncoderStub) Score(_ context.Context, _ string, document string) (float32, error) {
	c.calls++
	return c.scores[document], c.err
}

func candidates(contents ...string) []*repository.KnowledgeSearchResult {
	out := make([]*repository.KnowledgeSearchResult, len(contents))
	for i, content := range contents {
		out[i] = &repository.KnowledgeSearchResult{Content: content}
	}
	return out
}

func contentsOf(results []*repository.KnowledgeSearchResult) []string {
	out := make([]string, len(results))
	for i, r := range results {
		out[i] = r.Content
	}
	return out
}

func TestRerankByModel_OrdersByModelScore(t *testing.T) {
	model := &crossEncoderStub{scores: map[string]float32{"a": -3, "b": 2, "c": 0}}

	out := NewKnowledgeReranker(model).RerankByModel(context.Background(), candidates("a", "b", "c"), "q")

	assert.Equal(t, []string{"b", "c", "a"}, contentsOf(out))
}

func TestRerankByModel_ScoresOnlyTheTopCandidates(t *testing.T) {
	model := &crossEncoderStub{scores: map[string]float32{"11": 100}}
	in := candidates("0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11")

	out := NewKnowledgeReranker(model).RerankByModel(context.Background(), in, "q")

	assert.Equal(t, modelRerankLimit, model.calls)
	assert.Equal(t, "11", out[11].Content)
}

func TestRerankByModel_KeepsOrderWhenModelIsOffOrFails(t *testing.T) {
	for name, model := range map[string]*crossEncoderStub{"off": {}, "fails": {err: errors.New("boom")}} {
		out := NewKnowledgeReranker(model).RerankByModel(context.Background(), candidates("a", "b"), "q")
		assert.Equal(t, []string{"a", "b"}, contentsOf(out), name)
	}
}
