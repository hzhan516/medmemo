package repository

import (
	"context"
	"time"

	"github.com/hzhan516/medmemo/internal/domain/entity"
)

// KnowledgeArchiveRepository 提供整库读取、整体替换和快照存取。
type KnowledgeArchiveRepository interface {
	// ReadArchive 在一个事务内读出全部文档、片段和向量。
	ReadArchive(ctx context.Context) ([]entity.ArchivedDocument, error)
	// ReplaceArchive 原子地用给定内容替换整个知识库。
	ReplaceArchive(ctx context.Context, documents []entity.ArchivedDocument, index []entity.ChunkIndexEntry) error
	// ReplaceIndex 按片段原子地换入新索引；期间已删除的片段被忽略，新增的片段不受影响。
	ReplaceIndex(ctx context.Context, index []entity.ChunkIndexEntry) error
	SaveSnapshot(ctx context.Context, snapshot entity.KnowledgeSnapshot, payload []byte) error
	ListSnapshots(ctx context.Context) ([]entity.KnowledgeSnapshot, error)
	LoadSnapshot(ctx context.Context, id string) ([]byte, error)
	DeleteSnapshot(ctx context.Context, id string) error
	// PurgeSnapshotsBefore 删除早于 cutoff 的历史版本。
	PurgeSnapshotsBefore(ctx context.Context, cutoff time.Time) error
	ListPendingImportJobs(ctx context.Context) ([]*entity.KnowledgeImportJob, error)
}
