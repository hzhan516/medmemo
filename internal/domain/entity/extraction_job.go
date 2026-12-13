package entity

import "time"

// ExtractionJob 是一条待做的事实提取。落库后限流、故障和断电都不会让它无声消失。
type ExtractionJob struct {
	JobID          string
	ConversationID string
	Content        string // 用户原文，只存本地加密库
	ProviderID     string
	SourceMsgID    string // 触发提取的原始对话记录，供追溯来源
	Attempts       int
	Dead           bool // 死信：不再自动重试
	LastError      string
	CreatedAt      time.Time
	NextAttemptAt  time.Time
}
