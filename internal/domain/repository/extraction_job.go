package repository

import (
	"context"
	"time"

	"github.com/hzhan516/medmemo/internal/domain/entity"
)

// ExtractionJobRepository 持久化事实提取任务。
type ExtractionJobRepository interface {
	// AddExtractionJob 对相同 JobID 幂等。
	AddExtractionJob(ctx context.Context, job entity.ExtractionJob) error
	DueExtractionJobs(ctx context.Context, now time.Time) ([]entity.ExtractionJob, error)
	UpdateExtractionJob(ctx context.Context, job entity.ExtractionJob) error
	DeleteExtractionJob(ctx context.Context, jobID string) error
	CountExtractionJobs(ctx context.Context, dead bool) (int, error)
	// ReviveExtractionJobs 让全部死信重新排队。
	ReviveExtractionJobs(ctx context.Context) error
}
