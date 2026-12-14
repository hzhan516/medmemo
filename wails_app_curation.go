package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/hzhan516/medmemo/internal/application/usecase"
	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/internal/domain/repository"
	"github.com/hzhan516/medmemo/internal/infrastructure/config"
	"github.com/hzhan516/medmemo/pkg/models"
)

const (
	memoryPageDefault    = 20
	memoryPageMax        = 1000
	sourceLookbackMinute = 60 // 提取紧随回复发生，一小时足够找到触发它的用户原话
	trashSweepInterval   = time.Hour
)

// MemoryQuery 是记忆列表的过滤与排序条件；空字段表示不限。
type MemoryQuery struct {
	Status   string `json:"status"`
	FactType string `json:"fact_type"`
	SortBy   string `json:"sort_by"` // "" 按时间，"confidence" 按可信度
	Limit    int    `json:"limit"`
	Offset   int    `json:"offset"`
}

// MemoryEdit 是用户对一条记忆的修改。
type MemoryEdit struct {
	Subject    string  `json:"subject"`
	Predicate  string  `json:"predicate"`
	Object     string  `json:"object"`
	Confidence float64 `json:"confidence"`
	FactType   string  `json:"fact_type"`
}

// MemoryVersion 是一条记忆被修改前的内容。
type MemoryVersion struct {
	Subject    string  `json:"subject"`
	Predicate  string  `json:"predicate"`
	Object     string  `json:"object"`
	Confidence float64 `json:"confidence"`
	FactType   string  `json:"fact_type"`
	ReplacedAt int64   `json:"replaced_at"`
}

// MemorySource 是提取出记忆的用户原话。
type MemorySource struct {
	ConversationID string `json:"conversation_id"`
	Content        string `json:"content"`
	SaidAt         int64  `json:"said_at"`
}

func (a *WailsApp) curationContext() (context.Context, context.CancelFunc, error) {
	if err := a.requireAuth(); err != nil {
		return nil, nil, fmt.Errorf("requireAuth failed: %w", err)
	}
	if a.factRepo == nil || a.factCurator == nil {
		return nil, nil, fmt.Errorf("fact repository not initialized")
	}
	ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
	return ctx, cancel, nil
}

// QueryMemories 按状态、类别过滤并排序记忆。
func (a *WailsApp) QueryMemories(q MemoryQuery) ([]MemoryItem, error) {
	ctx, cancel, err := a.curationContext()
	if err != nil {
		return nil, err
	}
	defer cancel()

	if q.Limit <= 0 || q.Limit > memoryPageMax {
		q.Limit = memoryPageDefault
	}
	facts, err := a.factCurator.ListFacts(ctx, repository.FactQuery{
		Status: entity.FactStatus(q.Status), FactType: entity.FactType(q.FactType),
		SortBy: repository.FactSort(q.SortBy), Limit: q.Limit, Offset: max(q.Offset, 0),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to query memories: %w", err)
	}
	items := make([]MemoryItem, 0, len(facts))
	for _, f := range facts {
		items = append(items, factToMemoryItem(f))
	}
	return items, nil
}

// editedText 校验一个字段；界面回传的打码值表示用户没有改它。
func editedText(name, input, stored string, sensitive bool) (string, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", fmt.Errorf("%s must not be empty", name)
	}
	if sensitive && input == maskSensitiveText(stored) {
		return stored, nil
	}
	return input, nil
}

func applyMemoryEdit(f *entity.ExtractedFact, edit MemoryEdit) error {
	if edit.Confidence < 0 || edit.Confidence > 1 {
		return fmt.Errorf("confidence must be between 0 and 1")
	}
	fields := []struct {
		name   string
		input  string
		target *string
	}{{"subject", edit.Subject, &f.Subject}, {"predicate", edit.Predicate, &f.Predicate}, {"object", edit.Object, &f.Object}}
	for _, field := range fields {
		value, err := editedText(field.name, field.input, *field.target, f.IsSensitive)
		if err != nil {
			return err
		}
		*field.target = value
	}
	f.Confidence = edit.Confidence
	f.FactType = entity.ParseFactType(edit.FactType)
	f.IsSensitive = f.IsSensitive || usecase.NewSensitiveDetector().Detect(f)
	return nil
}

// UpdateMemory 修改记忆内容并保留旧版本。
func (a *WailsApp) UpdateMemory(factID string, edit MemoryEdit) (MemoryItem, error) {
	defer a.voidApprovals()
	ctx, cancel, err := a.curationContext()
	if err != nil {
		return MemoryItem{}, err
	}
	defer cancel()

	fact, err := a.factRepo.GetByID(ctx, factID)
	if err != nil {
		return MemoryItem{}, fmt.Errorf("failed to get memory: %w", err)
	}
	if err := applyMemoryEdit(fact, edit); err != nil {
		return MemoryItem{}, err
	}
	if err := a.factCurator.Revise(ctx, fact); err != nil {
		return MemoryItem{}, fmt.Errorf("failed to update memory: %w", err)
	}
	a.reindexRevised(ctx, fact)
	if a.auditLogRepo != nil {
		_ = a.auditLogRepo.Save(ctx, entity.NewAuditLogEntry(entity.AuditActionUpdate, "fact", factID, "user"))
	}
	return factToMemoryItem(fact), nil
}

// reindexRevised 丢弃旧内容的向量；已审批事实立即按新内容重建。
func (a *WailsApp) reindexRevised(ctx context.Context, fact *entity.ExtractedFact) {
	if a.embeddingRepo == nil {
		return
	}
	if err := a.embeddingRepo.DeleteByFactID(ctx, fact.FactID); err != nil {
		fmt.Printf("[UpdateMemory] failed to drop stale embedding %s: %v\n", fact.FactID, err)
		return
	}
	if fact.Status != entity.FactStatusApproved || a.embeddingSvc == nil {
		return
	}
	// 失败只影响向量召回，迁移器下次启动会补建缺失的向量。
	vector, err := a.embeddingSvc.EmbedSingle(ctx, usecase.BuildFactRetrievalText(fact))
	if err != nil {
		fmt.Printf("[UpdateMemory] failed to embed %s: %v\n", fact.FactID, err)
		return
	}
	if err := a.embeddingRepo.Save(ctx, entity.NewSemanticEmbedding(fact.FactID, vector, models.CurrentEmbeddingVersion)); err != nil {
		fmt.Printf("[UpdateMemory] failed to save embedding %s: %v\n", fact.FactID, err)
	}
}

// GetMemoryHistory 返回记忆的修改记录，敏感记录按同样规则打码。
func (a *WailsApp) GetMemoryHistory(factID string) ([]MemoryVersion, error) {
	ctx, cancel, err := a.curationContext()
	if err != nil {
		return nil, err
	}
	defer cancel()

	fact, err := a.factRepo.GetByID(ctx, factID)
	if err != nil {
		return nil, fmt.Errorf("failed to get memory: %w", err)
	}
	versions, err := a.factCurator.Versions(ctx, factID)
	if err != nil {
		return nil, fmt.Errorf("failed to get memory history: %w", err)
	}
	history := make([]MemoryVersion, 0, len(versions))
	for _, v := range versions {
		item := factToMemoryItem(&entity.ExtractedFact{
			Subject: v.Subject, Predicate: v.Predicate, Object: v.Object, IsSensitive: fact.IsSensitive,
		})
		history = append(history, MemoryVersion{
			Subject: item.Subject, Predicate: item.Predicate, Object: item.Object,
			Confidence: v.Confidence, FactType: string(v.FactType), ReplacedAt: v.ReplacedAt.UnixMilli(),
		})
	}
	return history, nil
}

// GetMemorySources 返回产生该记忆的用户原话；敏感记录只给出所在对话。
func (a *WailsApp) GetMemorySources(factID string) ([]MemorySource, error) {
	ctx, cancel, err := a.curationContext()
	if err != nil {
		return nil, err
	}
	defer cancel()

	fact, err := a.factRepo.GetByID(ctx, factID)
	if err != nil {
		return nil, fmt.Errorf("failed to get memory: %w", err)
	}
	sources, err := a.factCurator.Sources(ctx, factID)
	if err != nil {
		return nil, fmt.Errorf("failed to get memory sources: %w", err)
	}
	items := make([]MemorySource, 0, len(sources))
	for _, s := range sources {
		content := s.Content
		if fact.IsSensitive {
			content = maskSensitiveText(content)
		}
		items = append(items, MemorySource{ConversationID: s.ConversationID, Content: content, SaidAt: s.SaidAt.UnixMilli()})
	}
	return items, nil
}

// sourceMessageID 找到正在被提取的那条用户原话，找不到时返回空串。
func (a *WailsApp) sourceMessageID(ctx context.Context, convID, content string) string {
	if a.dialogueRepo == nil || content == "" {
		return ""
	}
	recent, err := a.dialogueRepo.GetRecent(ctx, convID, sourceLookbackMinute)
	if err != nil {
		fmt.Printf("[extraction] failed to look up source message: %v\n", err)
		return ""
	}
	for _, d := range recent {
		if d.Role == entity.RoleUser && d.Content == content {
			return d.MessageID
		}
	}
	return ""
}

// discardFact 优先走回收站；没有回收站能力时退回直接删除。
func (a *WailsApp) discardFact(ctx context.Context, factID string) error {
	if a.factCurator == nil {
		return a.factRepo.Delete(ctx, factID)
	}
	return a.factCurator.Trash(ctx, factID, time.Now())
}

// GetDeletedMemories 返回仍可恢复的记忆，并顺带擦除过期项。
func (a *WailsApp) GetDeletedMemories() ([]MemoryItem, error) {
	ctx, cancel, err := a.curationContext()
	if err != nil {
		return nil, err
	}
	defer cancel()

	if err := a.factCurator.PurgeTrashBefore(ctx, a.trashCutoff()); err != nil {
		return nil, fmt.Errorf("failed to expire deleted memories: %w", err)
	}
	facts, err := a.factCurator.ListTrash(ctx, memoryPageMax)
	if err != nil {
		return nil, fmt.Errorf("failed to list deleted memories: %w", err)
	}
	items := make([]MemoryItem, 0, len(facts))
	for _, f := range facts {
		items = append(items, factToMemoryItem(f))
	}
	return items, nil
}

// RestoreMemory 从回收站恢复记忆。
func (a *WailsApp) RestoreMemory(factID string) error {
	defer a.voidApprovals()
	ctx, cancel, err := a.curationContext()
	if err != nil {
		return err
	}
	defer cancel()

	if err := a.factCurator.Restore(ctx, factID); err != nil {
		return fmt.Errorf("failed to restore memory: %w", err)
	}
	fact, err := a.factRepo.GetByID(ctx, factID)
	if err != nil {
		return fmt.Errorf("failed to read restored memory: %w", err)
	}
	a.reindexRevised(ctx, fact)
	return nil
}

// PurgeMemory 永久擦除回收站中的记忆。
func (a *WailsApp) PurgeMemory(factID string) error {
	defer a.voidApprovals()
	ctx, cancel, err := a.curationContext()
	if err != nil {
		return err
	}
	defer cancel()

	if err := a.factCurator.PurgeTrash(ctx, factID); err != nil {
		return fmt.Errorf("failed to erase memory: %w", err)
	}
	return nil
}

// expireDeletedMemories 启动时及运行中定期擦除过期项，即使用户从不打开回收站。
func (a *WailsApp) expireDeletedMemories(ctx context.Context) {
	ticker := time.NewTicker(trashSweepInterval)
	defer ticker.Stop()
	for {
		a.sweepExpiredData(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// sweepExpiredData 回收站、知识库快照与数据库副本共用一个保留期，避免副本让已删除内容长期滞留。
func (a *WailsApp) sweepExpiredData(ctx context.Context) {
	cutoff := a.trashCutoff()
	if a.factCurator != nil {
		if err := a.factCurator.PurgeTrashBefore(ctx, cutoff); err != nil {
			fmt.Printf("[memory] failed to expire deleted memories: %v\n", err)
		}
	}
	if a.knowledgeMaintenance != nil {
		if err := a.knowledgeMaintenance.PurgeSnapshotsBefore(ctx, cutoff); err != nil {
			fmt.Printf("[knowledge] failed to expire snapshots: %v\n", err)
		}
	}
	if a.purgeBackups != nil {
		if err := a.purgeBackups(cutoff); err != nil {
			fmt.Printf("[database] failed to expire backups: %v\n", err)
		}
	}
}

func (a *WailsApp) trashCutoff() time.Time {
	return time.Now().AddDate(0, 0, -a.GetMemoryTrashDays())
}

// GetMemoryTrashDays 返回已删除记忆的保留天数。
func (a *WailsApp) GetMemoryTrashDays() int {
	if days := int(a.trashDays.Load()); days > 0 {
		return days
	}
	if a.config != nil && a.config.MemoryTrashDays > 0 {
		return a.config.MemoryTrashDays
	}
	return models.DefaultMemoryTrashDays
}

// SetMemoryTrashDays 修改保留天数；超过新期限的记录会在下次清理时永久删除。
func (a *WailsApp) SetMemoryTrashDays(days int) error {
	if err := a.requireAuth(); err != nil {
		return fmt.Errorf("requireAuth failed: %w", err)
	}
	if days < 1 || days > models.MaxMemoryTrashDays {
		return fmt.Errorf("memory trash days must be between 1 and %d", models.MaxMemoryTrashDays)
	}
	if err := config.SaveMemoryTrashDays(days); err != nil {
		return fmt.Errorf("failed to save memory trash days: %w", err)
	}
	a.trashDays.Store(int32(days)) // 后台清理协程并发读取
	return nil
}
