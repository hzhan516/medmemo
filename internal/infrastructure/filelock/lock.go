// Package filelock 让离线恢复与正常运行的应用互斥。正常实例之间不互斥。
package filelock

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrHeld 表示另一个进程正持有锁。
var ErrHeld = errors.New("another MedMemo instance is using this data directory")

// Mode 是锁的类型。
type Mode bool

const (
	// Shared 供正常运行的实例使用。
	Shared Mode = false
	// Exclusive 供离线恢复使用。
	Exclusive Mode = true
)

// Acquire 取得数据目录的锁，返回释放函数。进程退出时系统自动释放。
func Acquire(dataDir string, mode Mode) (func() error, error) {
	file, err := os.OpenFile(filepath.Join(dataDir, "medmemo.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("failed to open lock file: %w", err)
	}
	if err := lock(file, mode); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file.Close, nil
}
