package usecase

import (
	"fmt"
	"log/slog"
)

// recoverModule 让出错模块只丢掉自己的结果。后台协程里的 panic 不会经过调用方，会退出整个应用。
// 只记录 panic 的类型：内容里可能带有健康数据。
func recoverModule(module string) {
	if r := recover(); r != nil {
		slog.Error("module panicked", "module", module, "type", fmt.Sprintf("%T", r))
	}
}
