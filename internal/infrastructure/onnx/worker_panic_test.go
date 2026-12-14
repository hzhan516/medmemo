package onnx

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// 没有模型的推理单元会 panic；调用方应拿到错误，应用不能退出。
func TestNERWorkerLoop_ReturnsAnErrorWhenInferencePanics(t *testing.T) {
	engine := &Engine{taskCh: make(chan nerTask, 1), nerAvailable: true}
	engine.wg.Add(1)
	go engine.workerLoop(&NERWorker{})
	defer func() { close(engine.taskCh); engine.wg.Wait() }()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	for range 2 {
		_, err := engine.Predict(ctx, "虚构文本")
		assert.ErrorContains(t, err, "inference panicked")
	}
}
