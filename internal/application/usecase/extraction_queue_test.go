package usecase

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/domain/entity"
)

type memoryJobRepo struct {
	jobs map[string]*entity.ExtractionJob
}

func (r *memoryJobRepo) AddExtractionJob(_ context.Context, job entity.ExtractionJob) error {
	if _, ok := r.jobs[job.JobID]; !ok {
		r.jobs[job.JobID] = &job
	}
	return nil
}

func (r *memoryJobRepo) DueExtractionJobs(_ context.Context, now time.Time) ([]entity.ExtractionJob, error) {
	var due []entity.ExtractionJob
	for _, j := range r.jobs {
		if !j.Dead && !j.NextAttemptAt.After(now) {
			due = append(due, *j)
		}
	}
	return due, nil
}

func (r *memoryJobRepo) UpdateExtractionJob(_ context.Context, job entity.ExtractionJob) error {
	r.jobs[job.JobID] = &job
	return nil
}

func (r *memoryJobRepo) DeleteExtractionJob(_ context.Context, jobID string) error {
	delete(r.jobs, jobID)
	return nil
}

func (r *memoryJobRepo) CountExtractionJobs(_ context.Context, dead bool) (int, error) {
	n := 0
	for _, j := range r.jobs {
		if j.Dead == dead {
			n++
		}
	}
	return n, nil
}

func (r *memoryJobRepo) ReviveExtractionJobs(context.Context) error {
	for _, j := range r.jobs {
		if j.Dead {
			j.Dead, j.Attempts, j.NextAttemptAt = false, 0, time.Time{}
		}
	}
	return nil
}

type queueFixture struct {
	queue    *ExtractionQueue
	repo     *memoryJobRepo
	saved    map[string]*entity.ExtractedFact
	calls    int
	failures int // 前 N 次提取失败
	saveErr  error
	now      time.Time
}

func newQueueFixture() *queueFixture {
	f := &queueFixture{
		repo:  &memoryJobRepo{jobs: map[string]*entity.ExtractionJob{}},
		saved: map[string]*entity.ExtractedFact{},
		now:   time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC),
	}
	extract := func(_ context.Context, job entity.ExtractionJob) ([]*entity.ExtractedFact, error) {
		f.calls++
		if f.calls <= f.failures {
			return nil, errors.New("429 rate limited")
		}
		return []*entity.ExtractedFact{
			{FactID: fmt.Sprintf("random-%d", f.calls), Subject: "用户", Predicate: "体重是", Object: "70公斤"},
		}, nil
	}
	save := func(_ context.Context, fact *entity.ExtractedFact) error {
		if f.saveErr != nil {
			return f.saveErr
		}
		f.saved[fact.FactID] = fact
		return nil
	}
	f.queue = NewExtractionQueue(f.repo, extract, save)
	f.queue.now = func() time.Time { return f.now }
	return f
}

func job(id string) entity.ExtractionJob {
	return entity.ExtractionJob{JobID: id, ConversationID: "c1", Content: "我体重70公斤", ProviderID: "p"}
}

func (f *queueFixture) runAfter(t *testing.T, d time.Duration) {
	t.Helper()
	f.now = f.now.Add(d)
	if err := f.queue.RunDue(context.Background()); err != nil {
		t.Log(err) // 失败场景下返回错误属预期，状态由断言检查
	}
}

func TestExtractionQueue_SuccessRemovesJob(t *testing.T) {
	f := newQueueFixture()
	require.NoError(t, f.queue.Submit(context.Background(), job("m1")))
	f.runAfter(t, 0)
	assert.Len(t, f.saved, 1)
	assert.Empty(t, f.repo.jobs)
}

func TestExtractionQueue_RetriesThreeTimesThenDeadLetters(t *testing.T) {
	f := newQueueFixture()
	f.failures = 100
	require.NoError(t, f.queue.Submit(context.Background(), job("m1")))

	f.runAfter(t, 0)
	f.runAfter(t, time.Second)
	assert.Equal(t, 1, f.calls, "a retry must wait for its backoff")
	for range 5 {
		f.runAfter(t, time.Hour)
	}

	assert.Equal(t, 4, f.calls, "one attempt plus three retries")
	require.Contains(t, f.repo.jobs, "m1")
	assert.True(t, f.repo.jobs["m1"].Dead)
	assert.Contains(t, f.repo.jobs["m1"].LastError, "rate limited")
}

func TestExtractionQueue_SaveFailureKeepsJobAndRedeliveryDoesNotDuplicate(t *testing.T) {
	f := newQueueFixture()
	f.saveErr = errors.New("disk full")
	require.NoError(t, f.queue.Submit(context.Background(), job("m1")))
	f.runAfter(t, 0)
	require.Contains(t, f.repo.jobs, "m1")

	f.saveErr = nil
	f.runAfter(t, time.Hour)
	require.NoError(t, f.queue.Submit(context.Background(), job("m1")))
	f.runAfter(t, time.Hour)

	assert.Len(t, f.saved, 1, "same message and triple must map to one fact")
}

func TestExtractionQueue_FullQueueRecordsInsteadOfDropping(t *testing.T) {
	f := newQueueFixture()
	for i := range MaxPendingExtractions + 1 {
		require.NoError(t, f.queue.Submit(context.Background(), job(fmt.Sprintf("m%d", i))))
	}
	assert.Len(t, f.repo.jobs, MaxPendingExtractions+1)
	overflow := f.repo.jobs[fmt.Sprintf("m%d", MaxPendingExtractions)]
	assert.True(t, overflow.Dead)

	require.NoError(t, f.queue.Revive(context.Background()))
	assert.False(t, f.repo.jobs[overflow.JobID].Dead)
}
