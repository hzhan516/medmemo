package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/hzhan516/medmemo/internal/domain/entity"
)

// KnowledgeDocumentDTO 知识库文档列表项。
type KnowledgeDocumentDTO struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Source    string `json:"source"`
	Citation  string `json:"citation"`
	URL       string `json:"url"`
	Language  string `json:"language"`
	Checksum  string `json:"checksum"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

// ImportKnowledgeResponse 知识导入响应。
type ImportKnowledgeResponse struct {
	JobID     string `json:"job_id"`
	FileName  string `json:"file_name"`
	Status    string `json:"status"`
	Total     int    `json:"total"`
	Processed int    `json:"processed"`
	Error     string `json:"error,omitempty"`
}

const (
	maxKnowledgeFileBytes = 100 << 20
	recentImportLimit     = 50
)

// readKnowledgeFile 读取待导入文件，超过上限时拒绝整体载入内存。
func readKnowledgeFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect file: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() > maxKnowledgeFileBytes {
		return nil, fmt.Errorf("file must be a regular file no larger than 100 MB")
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read file: %w", err)
	}
	return content, nil
}

func importResponse(job *entity.KnowledgeImportJob) ImportKnowledgeResponse {
	return ImportKnowledgeResponse{
		JobID: job.JobID, FileName: filepath.Base(job.FilePath), Status: string(job.Status),
		Total: job.Total, Processed: job.Processed, Error: job.ErrorMessage,
	}
}

// SelectKnowledgeFiles 打开系统多选对话框；用户取消时返回空列表。
func (a *WailsApp) SelectKnowledgeFiles() ([]string, error) {
	selection, err := runtime.OpenMultipleFilesDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "选择知识库文件",
		Filters: []runtime.FileFilter{
			{DisplayName: "Markdown / JSON Lines", Pattern: "*.md;*.markdown;*.jsonl"},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to open file dialog: %w", err)
	}
	return selection, nil
}

// QueueKnowledgeImports 把文件逐个排队；单个文件失败不影响其余。
func (a *WailsApp) QueueKnowledgeImports(paths []string) []ImportKnowledgeResponse {
	results := make([]ImportKnowledgeResponse, 0, len(paths))
	for _, path := range paths {
		ctx, cancel := context.WithTimeout(a.ctx, time.Minute)
		job, err := a.knowledgeQueue.Add(ctx, path)
		cancel()
		if err != nil {
			results = append(results, ImportKnowledgeResponse{
				FileName: filepath.Base(path), Status: string(entity.KnowledgeImportError), Error: err.Error(),
			})
			continue
		}
		result := importResponse(job)
		result.FileName = filepath.Base(path)
		results = append(results, result)
	}
	return results
}

// ListKnowledgeImports 返回最近的导入任务及进度。
func (a *WailsApp) ListKnowledgeImports() ([]ImportKnowledgeResponse, error) {
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()

	jobs, err := a.knowledgeRepo.ListImportJobs(ctx, recentImportLimit)
	if err != nil {
		return nil, fmt.Errorf("failed to list imports: %w", err)
	}
	result := make([]ImportKnowledgeResponse, 0, len(jobs))
	for _, job := range jobs {
		result = append(result, importResponse(job))
	}
	return result, nil
}

// CancelKnowledgeImport 取消导入并删除已写入的部分。
func (a *WailsApp) CancelKnowledgeImport(jobID string) error {
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()

	if err := a.knowledgeQueue.Cancel(ctx, jobID); err != nil {
		return fmt.Errorf("failed to cancel import: %w", err)
	}
	return nil
}

// ListKnowledgeDocuments 列出所有已导入的知识库文档。
func (a *WailsApp) ListKnowledgeDocuments() ([]KnowledgeDocumentDTO, error) {
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()

	docs, err := a.knowledgeRepo.ListDocuments(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list knowledge documents: %w", err)
	}

	result := make([]KnowledgeDocumentDTO, 0, len(docs))
	for _, d := range docs {
		result = append(result, KnowledgeDocumentDTO{
			ID:        d.DocumentID,
			Title:     d.Title,
			Source:    string(d.SourceType),
			Citation:  d.Citation,
			URL:       d.URL,
			Language:  d.Language,
			Checksum:  d.Checksum,
			CreatedAt: d.CreatedAt.UnixMilli(),
			UpdatedAt: d.UpdatedAt.UnixMilli(),
		})
	}
	return result, nil
}

// DeleteKnowledgeDocument 删除指定知识库文档及其索引。
func (a *WailsApp) DeleteKnowledgeDocument(id string) error {
	defer a.voidApprovals()
	if id == "" {
		return fmt.Errorf("document id is required")
	}
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()

	if err := a.knowledgeRepo.DeleteDocument(ctx, id); err != nil {
		return fmt.Errorf("failed to delete knowledge document: %w", err)
	}
	return nil
}
