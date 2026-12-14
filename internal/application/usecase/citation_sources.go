package usecase

import (
	"context"
	"slices"

	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/pkg/models"
)

const sourceUnavailable = "（来源已删除或不可用）"

// WithoutRecordText 返回用于落库的副本。健康记录只存编号，否则删除记录后旧回答里仍留有原文。
func WithoutRecordText(result *entity.ConfidenceResult) *entity.ConfidenceResult {
	if result == nil {
		return nil
	}
	stored := *result
	stored.Citations = slices.Clone(result.Citations)
	for i := range stored.Citations {
		if stored.Citations[i].SourceType == entity.CitationMemory {
			stored.Citations[i].Snippet = ""
		}
	}
	return &stored
}

// RestoreCitations 按当前数据补回记录原文，并撤下已删除资料的摘录。
func (c *ChatOrchestrator) RestoreCitations(ctx context.Context, citations []entity.KnowledgeCitation) {
	if c == nil {
		return
	}
	for i := range citations {
		if citations[i].SourceType == entity.CitationMemory {
			citations[i].Snippet = c.recordText(ctx, citations[i].ID)
			continue
		}
		if c.citationBuilder == nil {
			continue
		}
		if _, err := c.citationBuilder.repo.FindDocument(ctx, citations[i].ID); err != nil {
			citations[i].Snippet = sourceUnavailable
		}
	}
}

// recordText 回忆出的记录可能来自已审批事实或记忆表；读不到时一律按不可用处理。
func (c *ChatOrchestrator) recordText(ctx context.Context, id string) string {
	if c.factRepo != nil {
		if fact, err := c.factRepo.GetByID(ctx, id); err == nil && fact != nil {
			if fact.Status != entity.FactStatusApproved {
				return sourceUnavailable
			}
			return fact.Subject + " " + fact.Predicate + " " + fact.Object
		}
	}
	if c.memoryRepo != nil {
		if memory, err := c.memoryRepo.GetByID(ctx, models.MemoryID(id)); err == nil && memory != nil {
			return memory.Content
		}
	}
	return sourceUnavailable
}
