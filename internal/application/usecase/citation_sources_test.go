package usecase

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/internal/domain/repository"
)

type citedFacts struct {
	repository.FactRepository
	facts map[string]*entity.ExtractedFact
}

func (r citedFacts) GetByID(_ context.Context, id string) (*entity.ExtractedFact, error) {
	if f, ok := r.facts[id]; ok {
		return f, nil
	}
	return nil, errors.New("not found")
}

type citedDocuments struct{ repository.KnowledgeRepository }

func (citedDocuments) FindDocument(_ context.Context, id string) (*entity.KnowledgeDocument, error) {
	if id == "kept" {
		return &entity.KnowledgeDocument{DocumentID: id}, nil
	}
	return nil, errors.New("not found")
}

func TestStoredCitations_FollowTheSourceInsteadOfKeepingRecordText(t *testing.T) {
	live := &entity.ConfidenceResult{Citations: []entity.KnowledgeCitation{
		{SourceType: entity.CitationMemory, ID: "f1", Snippet: "虚构记录"},
		{SourceType: entity.CitationMemory, ID: "gone", Snippet: "虚构记录"},
		{SourceType: entity.CitationKnowledge, ID: "kept", Snippet: "资料原文"},
		{ID: "removed", Snippet: "资料原文"},
	}}

	stored := WithoutRecordText(live)

	assert.Empty(t, stored.Citations[0].Snippet, "a copy would survive erasing the record")
	assert.Equal(t, "资料原文", stored.Citations[2].Snippet)
	assert.Equal(t, "虚构记录", live.Citations[0].Snippet, "the answer on screen keeps its text")

	orch := NewChatOrchestrator(ChatOrchestratorDeps{
		FactRepo: citedFacts{facts: map[string]*entity.ExtractedFact{
			"f1": {FactID: "f1", Subject: "用户", Predicate: "体重是", Object: "60公斤", Status: entity.FactStatusApproved},
		}},
		CitationBuilder: NewCitationBuilder(citedDocuments{}),
	})
	orch.RestoreCitations(context.Background(), stored.Citations)

	assert.Equal(t, "用户 体重是 60公斤", stored.Citations[0].Snippet)
	assert.Equal(t, sourceUnavailable, stored.Citations[1].Snippet)
	assert.Equal(t, "资料原文", stored.Citations[2].Snippet)
	assert.Equal(t, sourceUnavailable, stored.Citations[3].Snippet, "citations saved before source types are documents")
	assert.Nil(t, WithoutRecordText(nil))
}
