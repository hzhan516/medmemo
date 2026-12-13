package main

import (
	"context"
	"fmt"
	"time"

	"github.com/hzhan516/medmemo/internal/application/usecase"
	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/internal/domain/repository"
)

const (
	extractionTimeout  = 60 * time.Second
	extractionInterval = 30 * time.Second // 到期重试的扫描周期
)

func (a *WailsApp) newExtractionQueue(repo repository.ExtractionJobRepository) *usecase.ExtractionQueue {
	extract := func(ctx context.Context, job entity.ExtractionJob) ([]*entity.ExtractedFact, error) {
		ctx, cancel := context.WithTimeout(ctx, extractionTimeout)
		defer cancel()
		// 脱敏级别取当前设置：排队期间用户调严后，旧任务也按新级别处理
		return a.chatOrchestrator.ExtractFactsFromReply(ctx, job.Content, "", job.ProviderID, a.config.DesensitizationLevel)
	}
	save := func(ctx context.Context, fact *entity.ExtractedFact) error {
		// pending fact 不生成 embedding：只在审批通过后生成，避免污染向量召回
		return a.factRepo.Save(ctx, fact)
	}
	return usecase.NewExtractionQueue(repo, extract, save)
}

// submitExtraction 在回复保存时登记提取任务，不阻塞对话。
func (a *WailsApp) submitExtraction(ctx context.Context, job entity.ExtractionJob) {
	if a.extractionQueue == nil || job.Content == "" || job.ProviderID == "" {
		return
	}
	if err := a.extractionQueue.Submit(ctx, job); err != nil {
		fmt.Printf("[extraction] failed to queue job %s: %v\n", job.JobID, err)
		return
	}
	select {
	case a.extractionKick <- struct{}{}:
	default: // 已有唤醒信号，或后台协程尚未启动
	}
}

// runExtractions 串行消费队列，直到应用上下文结束。
func (a *WailsApp) runExtractions(ctx context.Context) {
	if a.extractionQueue == nil {
		return
	}
	ticker := time.NewTicker(extractionInterval)
	defer ticker.Stop()
	for {
		a.extractDue(ctx)
		select {
		case <-ctx.Done():
			return
		case <-a.extractionKick:
		case <-ticker.C:
		}
	}
}

// extractDue 执行一轮提取。提取解析的是模型输出，出错只影响本轮，任务留待下次。
func (a *WailsApp) extractDue(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Printf("[panic] extraction: %T\n", r)
		}
	}()
	if err := a.extractionQueue.RunDue(ctx); err != nil {
		fmt.Printf("[extraction] %v\n", err)
	}
}

// RetryFailedExtractions 让提取失败的消息重新排队。
func (a *WailsApp) RetryFailedExtractions() error {
	if err := a.requireAuth(); err != nil {
		return fmt.Errorf("requireAuth failed: %w", err)
	}
	if a.extractionQueue == nil {
		return fmt.Errorf("extraction queue not initialized")
	}
	ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
	defer cancel()
	if err := a.extractionQueue.Revive(ctx); err != nil {
		return fmt.Errorf("failed to retry extractions: %w", err)
	}
	select {
	case a.extractionKick <- struct{}{}:
	default:
	}
	return nil
}
