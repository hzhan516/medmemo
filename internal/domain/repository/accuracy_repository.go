package repository

import "context"

// AccuracyRepository 定义回答准确率反馈的持久化接口。
type AccuracyRepository interface {
	// GetAccuracy 返回指定回答类型的用户好评率与样本数；样本数为 0 时好评率无意义。
	GetAccuracy(ctx context.Context, answerType string) (rate float64, samples int, err error)
	// RecordFeedback 记录一条反馈；同一 (message_id, answer_type) 重复反馈会覆盖旧值并重新统计准确率。
	RecordFeedback(ctx context.Context, messageID, answerType, feedback string) error
}
