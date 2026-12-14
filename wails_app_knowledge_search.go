package main

import (
	"context"
	"fmt"
	"time"

	"github.com/hzhan516/medmemo/internal/application/usecase"
)

// KnowledgeHitDTO 知识库检索命中的片段。
type KnowledgeHitDTO struct {
	DocumentID string `json:"document_id"`
	ChunkID    string `json:"chunk_id"`
	Title      string `json:"title"`
	Snippet    string `json:"snippet"`
}

const (
	knowledgeHitLimit     = 20
	knowledgeSnippetRunes = 160
)

// SearchKnowledge 按布尔/短语检索式查找知识库片段。
func (a *WailsApp) SearchKnowledge(expression string) ([]KnowledgeHitDTO, error) {
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()

	search := usecase.NewKnowledgeSearchService(a.knowledgeRepo, usecase.NewKnowledgeTokenizer(), nil, nil, usecase.DefaultRetrievalWeights())
	found, err := search.SearchExpression(ctx, expression, knowledgeHitLimit)
	if err != nil {
		return nil, fmt.Errorf("failed to search knowledge base: %w", err)
	}
	hits := make([]KnowledgeHitDTO, 0, len(found))
	for _, r := range found {
		doc, err := a.knowledgeRepo.FindDocument(ctx, r.DocumentID)
		if err != nil {
			return nil, fmt.Errorf("failed to read matched document: %w", err)
		}
		snippet := []rune(r.Content)
		if len(snippet) > knowledgeSnippetRunes {
			snippet = append(snippet[:knowledgeSnippetRunes], '…')
		}
		hits = append(hits, KnowledgeHitDTO{DocumentID: r.DocumentID, ChunkID: r.ChunkID, Title: doc.Title, Snippet: string(snippet)})
	}
	return hits, nil
}
