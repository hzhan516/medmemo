package usecase

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"

	"github.com/hzhan516/medmemo/internal/domain/entity"
)

// FileReader 读取待导入文件；大小限制由实现方负责。
type FileReader func(path string) ([]byte, error)

// KnowledgeImportQueue 按登记顺序逐个执行导入，任务持久化因而可续传。
type KnowledgeImportQueue struct {
	importer *KnowledgeImporter
	read     FileReader
	kick     chan struct{}

	mu         sync.Mutex
	current    string
	stop       context.CancelFunc
	cancelled  bool
	onProgress func(entity.KnowledgeImportJob)
}

// NewKnowledgeImportQueue 构造导入队列。
func NewKnowledgeImportQueue(importer *KnowledgeImporter, read FileReader) *KnowledgeImportQueue {
	return &KnowledgeImportQueue{importer: importer, read: read, kick: make(chan struct{}, 1)}
}

// OnProgress 注册每批写入后的回调。
func (q *KnowledgeImportQueue) OnProgress(fn func(entity.KnowledgeImportJob)) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.onProgress = fn
}

// Add 登记一个文件。
func (q *KnowledgeImportQueue) Add(ctx context.Context, path string) (*entity.KnowledgeImportJob, error) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".markdown", ".jsonl":
	default:
		return nil, fmt.Errorf("unsupported knowledge file format: %s", filepath.Base(path))
	}
	content, err := q.read(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read knowledge file: %w", err)
	}
	job, err := q.importer.Enqueue(ctx, path, content, false)
	if err != nil {
		return nil, fmt.Errorf("failed to queue knowledge file: %w", err)
	}
	select {
	case q.kick <- struct{}{}:
	default: // 已有唤醒信号
	}
	return job, nil
}

// Serve 处理队列直到 ctx 结束；启动时先续跑上次遗留的任务。
func (q *KnowledgeImportQueue) Serve(ctx context.Context) {
	for {
		q.RunPending(ctx)
		select {
		case <-ctx.Done():
			return
		case <-q.kick:
		}
	}
}

// RunPending 依次执行当前所有待处理任务。
func (q *KnowledgeImportQueue) RunPending(ctx context.Context) {
	jobs, err := q.importer.repo.ListPendingImportJobs(ctx)
	if err != nil {
		slog.Warn("failed to list pending imports", "error", err)
		return
	}
	for _, job := range jobs {
		if ctx.Err() != nil {
			return
		}
		q.run(ctx, job.JobID)
	}
}

// claim 在锁内重读任务并占用执行位，避免与 Cancel 交错。
func (q *KnowledgeImportQueue) claim(ctx context.Context, jobID string) (*entity.KnowledgeImportJob, context.Context) {
	q.mu.Lock()
	defer q.mu.Unlock()
	job, err := q.importer.repo.GetImportJob(ctx, jobID)
	if err != nil || job.Status != entity.KnowledgeImportPending {
		return nil, nil
	}
	runCtx, stop := context.WithCancel(ctx)
	q.current, q.stop, q.cancelled = jobID, stop, false
	return job, runCtx
}

func (q *KnowledgeImportQueue) run(ctx context.Context, jobID string) {
	job, runCtx := q.claim(ctx, jobID)
	if job == nil {
		return
	}
	defer q.release(ctx, job)
	if err := q.execute(ctx, runCtx, job); err != nil && runCtx.Err() == nil {
		slog.Warn("knowledge import failed", "job", job.JobID, "error", err)
	}
}

// execute 把解析文件时的 panic 记为该任务失败，否则它会在每次启动时重新触发。
func (q *KnowledgeImportQueue) execute(ctx, runCtx context.Context, job *entity.KnowledgeImportJob) (err error) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("module panicked", "module", "knowledge import", "type", fmt.Sprintf("%T", r))
			err = q.importer.abandon(ctx, job, entity.KnowledgeImportError, "处理文件时发生内部错误")
		}
	}()
	content, err := q.read(job.FilePath)
	if err != nil {
		return q.importer.abandon(ctx, job, entity.KnowledgeImportError, "无法读取文件: "+err.Error())
	}
	q.mu.Lock()
	progress := q.onProgress
	q.mu.Unlock()
	return q.importer.Run(runCtx, job, content, progress)
}

// release 释放执行位；用户取消过的任务在此清除。
func (q *KnowledgeImportQueue) release(ctx context.Context, job *entity.KnowledgeImportJob) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.stop()
	if q.cancelled {
		if err := q.importer.Discard(context.WithoutCancel(ctx), job); err != nil {
			slog.Warn("failed to discard cancelled import", "job", job.JobID, "error", err)
		}
	}
	q.current, q.stop, q.cancelled = "", nil, false
}

// Cancel 取消排队中或执行中的任务。
func (q *KnowledgeImportQueue) Cancel(ctx context.Context, jobID string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.current == jobID {
		q.cancelled = true
		q.stop()
		return nil
	}
	job, err := q.importer.repo.GetImportJob(ctx, jobID)
	if err != nil {
		return fmt.Errorf("failed to find import job: %w", err)
	}
	if job.Status != entity.KnowledgeImportPending {
		return nil
	}
	if err := q.importer.Discard(ctx, job); err != nil {
		return fmt.Errorf("failed to cancel import: %w", err)
	}
	return nil
}
