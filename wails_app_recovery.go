package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/hzhan516/medmemo/internal/infrastructure/database"
	"github.com/hzhan516/medmemo/internal/infrastructure/filelock"
	"github.com/hzhan516/medmemo/internal/infrastructure/recovery"
	"github.com/hzhan516/medmemo/internal/infrastructure/secret"
	"github.com/hzhan516/medmemo/pkg/models"
)

const recoveryTimeout = 10 * time.Minute

// RecoveryApp 是离线恢复窗口唯一的绑定对象。它不打开活动数据库，也不启动任何后台任务。
type RecoveryApp struct {
	ctx          context.Context
	service      *recovery.Service
	pending      bool
	startupError string
	// blocked 非空时没有拿到独占锁，一切恢复操作都拒绝
	blocked error
}

// prepareRecovery 解析数据目录并取得独占锁，返回恢复对象与锁的释放函数。
func prepareRecovery() (*RecoveryApp, func() error, error) {
	cfg, err := NewAppConfig(models.ChannelStable)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to load configuration: %w", err)
	}
	dataDir := database.ResolveDataDir(cfg.DataDir)
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, nil, fmt.Errorf("failed to create data directory: %w", err)
	}
	pending, err := recovery.Pending(dataDir)
	if err != nil {
		return nil, nil, err
	}
	release, blocked, err := lockDataDir(dataDir, pending)
	if err != nil {
		return nil, nil, err
	}
	store, err := secret.NewKeyringStore()
	if err != nil {
		return nil, nil, fmt.Errorf("failed to open secret storage: %w", err)
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, nil, fmt.Errorf("failed to locate the application: %w", err)
	}
	return &RecoveryApp{
		ctx: context.Background(), pending: pending, blocked: blocked,
		service: &recovery.Service{
			DataDir: dataDir, Store: store, RetentionDays: cfg.MemoryTrashDays, AppVersion: version, Now: time.Now,
			Verifier: recovery.HelperVerifier{Dir: readerDir(exe, goruntime.GOOS)},
		},
	}, release, nil
}

// readerDir 只在安装目录内找读回器。读回器会拿到数据库密钥，
// 因此不接受环境变量或当前工作目录指定的位置
func readerDir(exe, goos string) string {
	root := filepath.Dir(exe)
	bundled := filepath.Join(root, "..", "Resources", "resources")
	if info, err := os.Stat(bundled); goos != "darwin" || err != nil || !info.IsDir() {
		bundled = filepath.Join(root, "resources")
	}
	return filepath.Join(bundled, "readback", goos)
}

// lockDataDir 恢复需要独占；还有别的实例在运行时仍打开窗口，但只用来说明原因。
func lockDataDir(dataDir string, pending bool) (release func() error, blocked, err error) {
	mode := filelock.Shared
	if pending {
		mode = filelock.Exclusive
	}
	release, err = filelock.Acquire(dataDir, mode)
	if pending && errors.Is(err, filelock.ErrHeld) {
		return func() error { return nil }, err, nil
	}
	return release, nil, err
}

// enterStartupRecovery 在正常启动失败后改持独占锁。
func (r *RecoveryApp) enterStartupRecovery(release func() error, cause error) (func() error, error) {
	if err := release(); err != nil {
		return nil, fmt.Errorf("failed to release the data directory: %w", err)
	}
	r.startupError = cause.Error()
	release, blocked, err := lockDataDir(r.service.DataDir, true)
	r.blocked = blocked
	return release, err
}

func (r *RecoveryApp) startup(ctx context.Context) { r.ctx = ctx }

// RecoveryStatus 是恢复界面的首屏数据。
type RecoveryStatus struct {
	recovery.Status
	StartupError string `json:"startup_error"`
	DataDir      string `json:"data_dir"`
}

// GetRecoveryStatus 返回快照列表和进入恢复的原因。
func (r *RecoveryApp) GetRecoveryStatus() (RecoveryStatus, error) {
	ctx, cancel := context.WithTimeout(r.ctx, recoveryTimeout)
	defer cancel()
	if r.blocked != nil {
		return RecoveryStatus{StartupError: r.startupError}, fmt.Errorf("close the other MedMemo window first: %w", r.blocked)
	}
	status, err := r.service.Status(ctx)
	result := RecoveryStatus{Status: status, StartupError: r.startupError, DataDir: r.service.DataDir}
	if err != nil {
		return result, fmt.Errorf("failed to read recovery state: %w", err)
	}
	return result, nil
}

// PrepareRollback 校验并读回快照，返回确认前要告知用户的内容。
func (r *RecoveryApp) PrepareRollback(snapshot string) (recovery.Plan, error) {
	if r.blocked != nil {
		return recovery.Plan{}, r.blocked
	}
	ctx, cancel := context.WithTimeout(r.ctx, recoveryTimeout)
	defer cancel()
	plan, err := r.service.Prepare(ctx, snapshot)
	if err != nil {
		return recovery.Plan{}, fmt.Errorf("rollback is not possible: %w", err)
	}
	return plan, nil
}

// ConfirmRollback 在用户确认后执行替换。
func (r *RecoveryApp) ConfirmRollback(token string) error {
	if r.blocked != nil {
		return r.blocked
	}
	ctx, cancel := context.WithTimeout(r.ctx, recoveryTimeout)
	defer cancel()
	if err := r.service.Confirm(ctx, token); err != nil {
		return fmt.Errorf("rollback failed: %w", err)
	}
	return nil
}

// CancelRollback 作废待确认的回退。
func (r *RecoveryApp) CancelRollback() error {
	if err := r.service.Cancel(); err != nil {
		return fmt.Errorf("failed to cancel rollback: %w", err)
	}
	return nil
}

// LeaveRecovery 放弃恢复并退出，下次启动正常运行。
func (r *RecoveryApp) LeaveRecovery() error {
	if r.blocked != nil {
		return r.blocked
	}
	if err := r.service.Leave(); err != nil {
		return fmt.Errorf("failed to leave recovery: %w", err)
	}
	runtime.Quit(r.ctx)
	return nil
}

// UpgradeAgain 在回退之后由用户主动选择重新升级。
func (r *RecoveryApp) UpgradeAgain() error {
	if err := r.service.ReUpgrade(); err != nil {
		return fmt.Errorf("failed to allow the upgrade: %w", err)
	}
	return r.LeaveRecovery()
}

// QuitRecovery 仅退出，保持回退后的状态供旧版本使用。
func (r *RecoveryApp) QuitRecovery() { runtime.Quit(r.ctx) }

// EnterRecovery 记录请求并退出；下次启动时在打开数据库之前进入离线恢复。
func (a *WailsApp) EnterRecovery() error {
	if err := recovery.Request(database.ResolveDataDir(a.config.DataDir)); err != nil {
		return fmt.Errorf("failed to request recovery: %w", err)
	}
	a.StopGeneration()
	runtime.Quit(a.ctx)
	return nil
}
