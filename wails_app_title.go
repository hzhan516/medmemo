package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hzhan516/medmemo/internal/application/usecase"
	"github.com/hzhan516/medmemo/pkg/models"
)

const maxTitleRunes = 64

// titleTask 用指针区分同一会话先后登记的任务。
type titleTask struct{ cancel context.CancelFunc }

// scheduleTitle 只为会话首个获准且模型成功应答的轮次安排一次标题任务。
// 认领写入数据库，重启后和并发重放都不会重复。
func (a *WailsApp) scheduleTitle(turn usecase.AcceptedTurn) {
	if a.convRepo == nil || a.chatOrchestrator == nil {
		return
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		fmt.Printf("[title] failed to create claim: %v\n", err)
		return
	}
	claim := "claim:" + hex.EncodeToString(raw)
	ctx, cancel := context.WithCancel(a.ctx)
	claimed, err := a.convRepo.ClaimAutoTitle(ctx, turn.ConversationID, claim)
	if err != nil || !claimed {
		cancel()
		if err != nil {
			fmt.Printf("[title] failed to claim conversation: %v\n", err)
		}
		return
	}
	task := &titleTask{cancel}
	a.titleMu.Lock()
	if a.titleTasks == nil {
		a.titleTasks = map[models.ConversationID]*titleTask{}
	}
	a.titleTasks[turn.ConversationID] = task
	a.titleMu.Unlock()
	a.titleWork.Add(1)
	go a.runTitle(ctx, turn, claim, task)
}

func (a *WailsApp) runTitle(ctx context.Context, turn usecase.AcceptedTurn, claim string, task *titleTask) {
	defer a.titleWork.Done()
	defer func() {
		task.cancel()
		a.titleMu.Lock()
		defer a.titleMu.Unlock()
		if a.titleTasks[turn.ConversationID] == task {
			delete(a.titleTasks, turn.ConversationID)
		}
	}()
	title, err := a.chatOrchestrator.GenerateTitle(ctx, turn)
	if err != nil {
		// 失败保留默认标题，不重试、不退回到截取原文。
		fmt.Printf("[title] kept default title: %T\n", err)
		return
	}
	applied, err := a.convRepo.ApplyAutoTitle(ctx, turn.ConversationID, claim, title)
	if err != nil {
		fmt.Printf("[title] failed to save title: %v\n", err)
		return
	}
	if applied {
		a.safeEventsEmit("chat:title:generated", map[string]string{"conv_id": string(turn.ConversationID), "title": title})
	}
}

func (a *WailsApp) cancelTitle(id models.ConversationID) {
	a.titleMu.Lock()
	defer a.titleMu.Unlock()
	if task := a.titleTasks[id]; task != nil {
		task.cancel()
	}
}

func (a *WailsApp) cancelTitles() {
	a.titleMu.Lock()
	defer a.titleMu.Unlock()
	for _, task := range a.titleTasks {
		task.cancel()
	}
}

// RenameConversation 持久化手动标题；之后任何自动标题都不会覆盖它。
func (a *WailsApp) RenameConversation(convID, title string) error {
	title = strings.TrimSpace(title)
	if title == "" || utf8.RuneCountInString(title) > maxTitleRunes {
		return fmt.Errorf("conversation title must be 1 to %d characters", maxTitleRunes)
	}
	if a.convRepo == nil {
		return fmt.Errorf("conversation repository not initialized")
	}
	ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
	defer cancel()
	id := models.ConversationID(convID)
	a.cancelTitle(id)
	if err := a.convRepo.RenameTitle(ctx, id, title); err != nil {
		return fmt.Errorf("failed to rename conversation %s: %w", convID, err)
	}
	return nil
}
