package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// KnowledgeSnapshotDTO 知识库历史版本。
type KnowledgeSnapshotDTO struct {
	ID        string `json:"id"`
	Note      string `json:"note"`
	Documents int    `json:"documents"`
	CreatedAt int64  `json:"created_at"`
}

// 重建要为全部片段重新生成向量，远超普通调用耗时。
const knowledgeMaintenanceTimeout = 30 * time.Minute

// ExportKnowledge 让用户选择位置后导出知识库；取消时返回空路径。
func (a *WailsApp) ExportKnowledge() (string, error) {
	path, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "导出知识库",
		DefaultFilename: "medmemo-knowledge-" + time.Now().Format("20060102") + ".json",
		Filters:         []runtime.FileFilter{{DisplayName: "JSON", Pattern: "*.json"}},
	})
	if err != nil {
		return "", fmt.Errorf("failed to open save dialog: %w", err)
	}
	if path == "" {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(a.ctx, knowledgeMaintenanceTimeout)
	defer cancel()
	if err := a.exportKnowledgeTo(ctx, path); err != nil {
		return "", err
	}
	return path, nil
}

// exportKnowledgeTo 经临时文件写出，失败时不破坏同名旧文件；临时文件权限为 0600。
func (a *WailsApp) exportKnowledgeTo(ctx context.Context, path string) (err error) {
	data, err := a.knowledgeMaintenance.Export(ctx)
	if err != nil {
		return fmt.Errorf("failed to export knowledge base: %w", err)
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".medmemo-export-*")
	if err != nil {
		return fmt.Errorf("failed to create export file: %w", err)
	}
	defer func() {
		if err != nil {
			if removeErr := os.Remove(temp.Name()); removeErr != nil && !os.IsNotExist(removeErr) {
				fmt.Printf("[export] failed to remove partial file: %v\n", removeErr)
			}
		}
	}()
	_, writeErr := temp.Write(data)
	if closeErr := temp.Close(); writeErr != nil || closeErr != nil {
		return fmt.Errorf("failed to write export: write=%v close=%v", writeErr, closeErr)
	}
	if err := os.Rename(temp.Name(), path); err != nil {
		return fmt.Errorf("failed to finish export: %w", err)
	}
	return nil
}

// CreateKnowledgeSnapshot 保存当前知识库为历史版本。
func (a *WailsApp) CreateKnowledgeSnapshot(note string) (KnowledgeSnapshotDTO, error) {
	ctx, cancel := context.WithTimeout(a.ctx, knowledgeMaintenanceTimeout)
	defer cancel()
	s, err := a.knowledgeMaintenance.CreateSnapshot(ctx, note)
	if err != nil {
		return KnowledgeSnapshotDTO{}, fmt.Errorf("failed to create snapshot: %w", err)
	}
	return KnowledgeSnapshotDTO{ID: s.ID, Note: s.Note, Documents: s.Documents, CreatedAt: s.CreatedAt.UnixMilli()}, nil
}

// ListKnowledgeSnapshots 按时间倒序列出历史版本。
func (a *WailsApp) ListKnowledgeSnapshots() ([]KnowledgeSnapshotDTO, error) {
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	snapshots, err := a.knowledgeMaintenance.ListSnapshots(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list snapshots: %w", err)
	}
	result := make([]KnowledgeSnapshotDTO, 0, len(snapshots))
	for _, s := range snapshots {
		result = append(result, KnowledgeSnapshotDTO{ID: s.ID, Note: s.Note, Documents: s.Documents, CreatedAt: s.CreatedAt.UnixMilli()})
	}
	return result, nil
}

// RestoreKnowledgeSnapshot 用历史版本替换当前知识库。
func (a *WailsApp) RestoreKnowledgeSnapshot(id string) error {
	defer a.voidApprovals()
	ctx, cancel := context.WithTimeout(a.ctx, knowledgeMaintenanceTimeout)
	defer cancel()
	if err := a.knowledgeMaintenance.Restore(ctx, id); err != nil {
		return fmt.Errorf("failed to restore snapshot: %w", err)
	}
	// 快照里的向量可能来自旧模型或当时未启用向量。
	if _, err := a.knowledgeImporter.BackfillEmbeddings(ctx); err != nil {
		return fmt.Errorf("restored, but vectors are incomplete: %w", err)
	}
	return nil
}

// DeleteKnowledgeSnapshot 删除历史版本。
func (a *WailsApp) DeleteKnowledgeSnapshot(id string) error {
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	if err := a.knowledgeMaintenance.DeleteSnapshot(ctx, id); err != nil {
		return fmt.Errorf("failed to delete snapshot: %w", err)
	}
	return nil
}

// RebuildKnowledgeIndex 重建关键词和向量索引，返回处理的片段数。
func (a *WailsApp) RebuildKnowledgeIndex() (int, error) {
	ctx, cancel := context.WithTimeout(a.ctx, knowledgeMaintenanceTimeout)
	defer cancel()
	count, err := a.knowledgeMaintenance.RebuildIndex(ctx)
	if err != nil {
		return 0, fmt.Errorf("failed to rebuild knowledge index: %w", err)
	}
	return count, nil
}
