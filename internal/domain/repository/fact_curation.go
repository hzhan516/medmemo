package repository

import (
	"context"
	"time"

	"github.com/hzhan516/medmemo/internal/domain/entity"
)

// TrashRetention 是删除后仍可恢复的期限。
const TrashRetention = 30 * 24 * time.Hour

// FactSort 是记忆列表的排序方式。
type FactSort string

// 支持的排序方式；零值按时间倒序。
const (
	SortByNewest     FactSort = ""
	SortByConfidence FactSort = "confidence"
)

// FactQuery 过滤记忆列表；空字段表示不限。
type FactQuery struct {
	Status   entity.FactStatus
	FactType entity.FactType
	SortBy   FactSort
	Limit    int
	Offset   int
}

// FactCurator 是记忆控制台查看与修改事实所需的持久化接口。
type FactCurator interface {
	ListFacts(ctx context.Context, q FactQuery) ([]*entity.ExtractedFact, error)
	// Revise 用新内容覆盖事实并保留旧版本。
	Revise(ctx context.Context, fact *entity.ExtractedFact) error
	Versions(ctx context.Context, factID string) ([]entity.FactVersion, error)
	// Sources 只返回仍然存在的对话里的原话。
	Sources(ctx context.Context, factID string) ([]entity.FactSource, error)
	// Trash 让事实立即退出所有读取路径，但在保留期内可恢复。
	Trash(ctx context.Context, factID string, deletedAt time.Time) error
	ListTrash(ctx context.Context, limit int) ([]*entity.ExtractedFact, error)
	Restore(ctx context.Context, factID string) error
	// PurgeTrash 永久擦除回收站中的一条记录。
	PurgeTrash(ctx context.Context, factID string) error
	PurgeTrashBefore(ctx context.Context, cutoff time.Time) error
}
