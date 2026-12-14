package usecase

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/internal/domain/repository"
)

// MaxPendingExtractions 是待处理任务上限；超出的直接记为死信，不丢弃。
const MaxPendingExtractions = 100

// extractionBackoff 是首次失败后的三次重试间隔。
var extractionBackoff = []time.Duration{30 * time.Second, 2 * time.Minute, 10 * time.Minute}

const (
	queueFullReason = "queue full"
	maxReasonRunes  = 200
)

// ExtractionQueue 串行执行落库的提取任务，至少执行一次，结果按内容去重。
type ExtractionQueue struct {
	repo    repository.ExtractionJobRepository
	extract func(context.Context, entity.ExtractionJob) ([]*entity.ExtractedFact, error)
	save    func(context.Context, *entity.ExtractedFact) error
	now     func() time.Time
	running sync.Mutex
}

// NewExtractionQueue 组装队列。
func NewExtractionQueue(
	repo repository.ExtractionJobRepository,
	extract func(context.Context, entity.ExtractionJob) ([]*entity.ExtractedFact, error),
	save func(context.Context, *entity.ExtractedFact) error,
) *ExtractionQueue {
	return &ExtractionQueue{repo: repo, extract: extract, save: save, now: time.Now}
}

// Submit 登记任务，不在调用方的请求里执行。
func (q *ExtractionQueue) Submit(ctx context.Context, job entity.ExtractionJob) error {
	pending, err := q.repo.CountExtractionJobs(ctx, false)
	if err != nil {
		return fmt.Errorf("failed to count extraction jobs: %w", err)
	}
	job.CreatedAt = q.now()
	job.NextAttemptAt = job.CreatedAt
	if pending >= MaxPendingExtractions {
		job.Dead, job.LastError = true, queueFullReason
	}
	if err := q.repo.AddExtractionJob(ctx, job); err != nil {
		return fmt.Errorf("failed to add extraction job: %w", err)
	}
	return nil
}

// RunDue 执行所有到期任务；单个任务失败不影响其余任务。
func (q *ExtractionQueue) RunDue(ctx context.Context) error {
	q.running.Lock()
	defer q.running.Unlock()

	jobs, err := q.repo.DueExtractionJobs(ctx, q.now())
	if err != nil {
		return fmt.Errorf("failed to list extraction jobs: %w", err)
	}
	var failures []error
	for _, job := range jobs {
		if ctx.Err() != nil {
			break
		}
		if err := q.run(ctx, job); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// Revive 让死信重新排队。
func (q *ExtractionQueue) Revive(ctx context.Context) error {
	if err := q.repo.ReviveExtractionJobs(ctx); err != nil {
		return fmt.Errorf("failed to revive extraction jobs: %w", err)
	}
	return nil
}

func (q *ExtractionQueue) run(ctx context.Context, job entity.ExtractionJob) error {
	cause := q.attempt(ctx, job)
	if cause == nil {
		if err := q.repo.DeleteExtractionJob(ctx, job.JobID); err != nil {
			return fmt.Errorf("failed to remove finished extraction job: %w", err)
		}
		return nil
	}

	job.Attempts++
	job.LastError = truncateRunes(cause.Error(), maxReasonRunes, "")
	if job.Attempts > len(extractionBackoff) {
		job.Dead = true
	} else {
		job.NextAttemptAt = q.now().Add(extractionBackoff[job.Attempts-1])
	}
	if err := q.repo.UpdateExtractionJob(ctx, job); err != nil {
		return fmt.Errorf("failed to record extraction failure: %w", err)
	}
	return fmt.Errorf("extraction attempt %d failed: %w", job.Attempts, cause)
}

func (q *ExtractionQueue) attempt(ctx context.Context, job entity.ExtractionJob) error {
	facts, err := q.extract(ctx, job)
	if err != nil {
		return err
	}
	for _, f := range facts {
		f.FactID = extractionFactID(job.JobID, f)
		if job.SourceMsgID != "" {
			f.SourceMsgIDs = []string{job.SourceMsgID}
		}
		if err := q.save(ctx, f); err != nil {
			return fmt.Errorf("failed to save extracted fact: %w", err)
		}
	}
	return nil
}

// extractionFactID 让同一消息的同一三元组始终得到同一 ID，重复投递被主键挡掉。
func extractionFactID(jobID string, f *entity.ExtractedFact) string {
	sum := sha256.Sum256([]byte(jobID + "\x00" + f.Subject + "\x00" + f.Predicate + "\x00" + f.Object))
	return "fact_" + hex.EncodeToString(sum[:12])
}
