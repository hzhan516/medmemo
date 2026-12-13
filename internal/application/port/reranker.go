package port

import "context"

// CrossEncoder 对“问题-文档”对打分；模型为可选下载项，未启用时 RerankerAvailable 为 false。
type CrossEncoder interface {
	RerankerAvailable() bool
	Score(ctx context.Context, query, document string) (float32, error)
}
