// Package recovery 实现离线的受保护回退：只在数据库没有被应用打开时运行。
package recovery

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/hzhan516/medmemo/internal/infrastructure/database"
	"github.com/hzhan516/medmemo/internal/infrastructure/secret"
)

const (
	dbName         = "medmemo.db"
	requestedFile  = "requested"
	rolledBackFile = "rolled-back.json"
	// DefaultRetentionDays 是回收站期限未设置时保全副本的保留天数。
	DefaultRetentionDays = 30
)

// ErrPlanStale 表示确认凭证无效：已取消、已使用，或确认之后内容发生了变化。
var ErrPlanStale = errors.New("this confirmation is no longer valid; prepare the rollback again")

// Service 在一个数据目录上执行恢复。调用方须持有数据目录锁。
type Service struct {
	DataDir       string
	Store         secret.Store
	Verifier      Verifier
	RetentionDays int
	AppVersion    string
	Now           func() time.Time

	plan *pendingPlan
}

// Snapshot 是一份升级前快照。
type Snapshot struct {
	Name      string    `json:"name"`
	Trusted   bool      `json:"trusted"`
	Schema    int       `json:"schema"`
	CreatedAt time.Time `json:"created_at"`
	CreatedBy string    `json:"created_by"`
	Reader    string    `json:"reader"`
	Problem   string    `json:"problem"`
}

// Status 是恢复界面的初始信息。
type Status struct {
	Snapshots  []Snapshot `json:"snapshots"`
	RolledBack bool       `json:"rolled_back"`
	Notice     string     `json:"notice"`
	Preserved  []string   `json:"preserved"`
}

// Plan 是用户确认前看到的回退影响。
type Plan struct {
	Token             string    `json:"token"`
	Snapshot          string    `json:"snapshot"`
	SnapshotTime      time.Time `json:"snapshot_time"`
	Schema            int       `json:"schema"`
	Reader            string    `json:"reader"`
	LostConversations int       `json:"lost_conversations"`
	LostMessages      int       `json:"lost_messages"`
	LostFacts         int       `json:"lost_facts"`
	PreservedPath     string    `json:"preserved_path"`
	RetainUntil       time.Time `json:"retain_until"`
}

type pendingPlan struct {
	Plan
	key                              []byte
	staged                           string
	currentSHA, stagedSHA, sourceSHA string
}

type rolledBack struct {
	Snapshot string    `json:"snapshot"`
	Staged   string    `json:"staged"`
	At       time.Time `json:"at"`
}

func (s *Service) path(parts ...string) string {
	return filepath.Join(append([]string{s.DataDir}, parts...)...)
}

// Request 记录下次启动进入离线恢复。
func Request(dataDir string) error {
	dir := filepath.Join(dataDir, database.RecoveryDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("failed to create recovery directory: %w", err)
	}
	return database.WriteFileAtomic(filepath.Join(dir, requestedFile), []byte("requested"))
}

// Pending 判断启动时是否必须停在恢复界面：已请求，或刚回退过而用户还没有决定。
func Pending(dataDir string) (bool, error) {
	for _, name := range []string{requestedFile, rolledBackFile} {
		_, err := os.Stat(filepath.Join(dataDir, database.RecoveryDir, name))
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return false, fmt.Errorf("failed to check recovery state: %w", err)
		}
	}
	return false, nil
}

// Status 列出快照，并收拾上次中断留下的状态。只读密钥，从不生成。
func (s *Service) Status(ctx context.Context) (Status, error) {
	var status Status
	notice, performed, err := s.resolveInterrupted()
	if err != nil {
		return status, err
	}
	status.Notice, status.RolledBack = notice, performed
	key, err := database.LoadKey(s.Store)
	if err != nil {
		return status, err
	}
	// 回退状态下应用只开恢复窗口，到期副本要在这里清理
	if err := database.PurgePreserved(s.DataDir, key, s.Now()); err != nil {
		return status, err
	}
	if status.Preserved, err = filepath.Glob(s.path(database.RecoveryDir, "preserved-*.db")); err != nil {
		return status, fmt.Errorf("failed to list preserved copies: %w", err)
	}
	matches, err := filepath.Glob(s.path(dbName + ".v*.bak"))
	if err != nil {
		return status, fmt.Errorf("failed to list snapshots: %w", err)
	}
	for _, path := range matches {
		status.Snapshots = append(status.Snapshots, s.describe(ctx, path, key))
	}
	return status, nil
}

func (s *Service) describe(ctx context.Context, path string, key []byte) Snapshot {
	snapshot := Snapshot{Name: filepath.Base(path)}
	m, err := database.VerifySnapshot(ctx, path, s.DataDir, key)
	if err != nil {
		snapshot.Problem = err.Error()
		return snapshot
	}
	snapshot.Trusted, snapshot.Schema = true, m.SchemaVersion
	snapshot.CreatedAt, snapshot.CreatedBy = m.CreatedAt, m.AppVersion
	if snapshot.Reader, err = s.Verifier.Reader(m.SchemaVersion); err != nil {
		snapshot.Problem = err.Error()
	}
	return snapshot
}

// resolveInterrupted 依据暂存文件是否还在判断切换有没有发生：改名是唯一的切换动作。
func (s *Service) resolveInterrupted() (notice string, performed bool, err error) {
	marker := s.path(database.RecoveryDir, rolledBackFile)
	raw, err := os.ReadFile(marker)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return "", false, fmt.Errorf("failed to read recovery state: %w", err)
	default:
		var state rolledBack
		if err := json.Unmarshal(raw, &state); err != nil {
			return "", false, fmt.Errorf("unreadable recovery state: %w", err)
		}
		if _, err := os.Stat(state.Staged); errors.Is(err, os.ErrNotExist) {
			performed = true
		} else if err != nil {
			return "", false, fmt.Errorf("failed to check staged copy: %w", err)
		} else {
			if err := os.Remove(marker); err != nil {
				return "", false, fmt.Errorf("failed to clear recovery state: %w", err)
			}
			notice = "上次回退在替换前中断，当前数据库没有改动"
		}
	}
	return notice, performed, s.removeStaging()
}

func (s *Service) removeStaging() error {
	matches, err := filepath.Glob(s.path(database.RecoveryDir, "staging-*"))
	if err != nil {
		return fmt.Errorf("failed to list staging copies: %w", err)
	}
	for _, path := range matches {
		if err := os.RemoveAll(path); err != nil {
			return fmt.Errorf("failed to remove staging copy: %w", err)
		}
	}
	return nil
}

// Cancel 作废待确认的回退。
func (s *Service) Cancel() error {
	s.plan = nil
	return s.removeStaging()
}

// Prepare 校验快照，让旧版代码读取暂存副本并逐条比对，返回待确认的影响说明。不改动活动库。
func (s *Service) Prepare(ctx context.Context, name string) (Plan, error) {
	if err := s.Cancel(); err != nil {
		return Plan{}, err
	}
	if name != filepath.Base(name) || !strings.HasPrefix(name, dbName+".v") || !strings.HasSuffix(name, ".bak") {
		return Plan{}, fmt.Errorf("%w: not a snapshot name", database.ErrUntrustedSnapshot)
	}
	key, err := database.LoadKey(s.Store)
	if err != nil {
		return Plan{}, err
	}
	source := s.path(name)
	manifest, err := database.VerifySnapshot(ctx, source, s.DataDir, key)
	if err != nil {
		return Plan{}, err
	}
	reader, err := s.Verifier.Reader(manifest.SchemaVersion)
	if err != nil {
		return Plan{}, err
	}
	plan := &pendingPlan{key: key, sourceSHA: manifest.SHA256}
	plan.Snapshot, plan.SnapshotTime, plan.Schema, plan.Reader = name, manifest.CreatedAt, manifest.SchemaVersion, reader
	if err := s.stageAndReadBack(ctx, plan, source); err != nil {
		return Plan{}, errors.Join(err, s.removeStaging())
	}
	if err := s.assessImpact(ctx, plan); err != nil {
		return Plan{}, errors.Join(err, s.removeStaging())
	}
	s.plan = plan
	return plan.Plan, nil
}

func (s *Service) stageAndReadBack(ctx context.Context, plan *pendingPlan, source string) error {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return fmt.Errorf("failed to create confirmation token: %w", err)
	}
	plan.Token = hex.EncodeToString(raw)
	dir := s.path(database.RecoveryDir, "staging-"+plan.Token, "data")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("failed to create staging directory: %w", err)
	}
	plan.staged = filepath.Join(dir, dbName)
	if err := database.CopyPrivateFile(source, plan.staged); err != nil {
		return fmt.Errorf("failed to stage copy: %w", err)
	}
	expected, err := recordsOf(ctx, plan.staged, plan.key)
	if err != nil {
		return err
	}
	read, err := s.Verifier.Read(ctx, plan.Schema, dir, plan.key)
	if err != nil {
		return err
	}
	if !slices.Equal(expected, read) {
		return fmt.Errorf("the old version did not read back the same records")
	}
	// 待替换的内容必须就是刚读回过的内容
	if plan.stagedSHA, err = database.FileSHA256(plan.staged); err != nil || plan.stagedSHA != plan.sourceSHA {
		return fmt.Errorf("staged copy changed while it was read")
	}
	return nil
}

func (s *Service) assessImpact(ctx context.Context, plan *pendingPlan) error {
	current := s.path(dbName)
	if err := s.quiesce(ctx, current, plan.key); err != nil {
		return err
	}
	now, err := recordsOf(ctx, current, plan.key)
	if err != nil {
		return err
	}
	older, err := recordsOf(ctx, plan.staged, plan.key)
	if err != nil {
		return err
	}
	lost := missingFrom(now, older)
	plan.LostConversations, plan.LostMessages, plan.LostFacts = lost["c"], lost["m"], lost["f"]
	days := s.RetentionDays
	if days <= 0 {
		days = DefaultRetentionDays
	}
	at := s.Now()
	plan.RetainUntil = at.AddDate(0, 0, days)
	plan.PreservedPath = s.path(database.RecoveryDir, fmt.Sprintf("preserved-%d.db", at.UnixNano()))
	plan.currentSHA, err = database.FileSHA256(current)
	return err
}

// quiesce 确认没有别的连接在写库，并让残留日志先完成回滚。
func (s *Service) quiesce(ctx context.Context, path string, key []byte) (err error) {
	db, err := database.OpenEncrypted(path, key)
	if err != nil {
		return err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return errors.Join(fmt.Errorf("failed to open database: %w", err), db.Close())
	}
	_, lockErr := conn.ExecContext(ctx, "BEGIN EXCLUSIVE")
	if lockErr == nil {
		_, lockErr = conn.ExecContext(ctx, "ROLLBACK")
	}
	if err := errors.Join(lockErr, conn.Close(), db.Close()); err != nil {
		return fmt.Errorf("database is in use; close other MedMemo windows: %w", err)
	}
	for _, suffix := range []string{"-journal", "-wal"} {
		if info, err := os.Stat(path + suffix); err == nil && info.Size() > 0 {
			return fmt.Errorf("database has unfinished writes in %s", filepath.Base(path+suffix))
		}
	}
	return nil
}

// Confirm 在用户明确确认后保全当前库并原子替换。任何一步失败时活动库保持原样。
func (s *Service) Confirm(ctx context.Context, token string) error {
	plan := s.plan
	s.plan = nil
	if plan == nil || plan.Token != token {
		return ErrPlanStale
	}
	current := s.path(dbName)
	if err := s.unchanged(ctx, plan, current); err != nil {
		return errors.Join(err, s.removeStaging())
	}
	err := database.WriteSnapshot(ctx, current, plan.PreservedPath, plan.key,
		database.Manifest{Kind: database.KindPreserved, RetainUntil: plan.RetainUntil, AppVersion: s.AppVersion, Completed: true})
	if err != nil {
		return errors.Join(fmt.Errorf("could not preserve the current database, nothing was changed: %w", err), s.removeStaging())
	}
	marker, err := json.Marshal(rolledBack{Snapshot: plan.Snapshot, Staged: plan.staged, At: s.Now()})
	if err != nil {
		return fmt.Errorf("failed to encode recovery state: %w", err)
	}
	if err := database.WriteFileAtomic(s.path(database.RecoveryDir, rolledBackFile), marker); err != nil {
		return fmt.Errorf("could not record the rollback, nothing was changed: %w", err)
	}
	// 保全期间不认锁的旧客户端仍可能写入，切换前最后核对一次
	if got, err := database.FileSHA256(current); err != nil || got != plan.currentSHA {
		_, _, cleanupErr := s.resolveInterrupted()
		return errors.Join(ErrPlanStale, err, cleanupErr)
	}
	if err := os.Rename(plan.staged, current); err != nil {
		_, _, cleanupErr := s.resolveInterrupted()
		return errors.Join(fmt.Errorf("could not replace the database, nothing was changed: %w", err), cleanupErr)
	}
	// 已经替换完成，收尾失败不能再报成“回退失败”；残留的暂存目录下次进入时清理
	if err := errors.Join(database.SyncDir(s.DataDir), s.removeStaging()); err != nil {
		fmt.Printf("[recovery] cleanup after the swap failed: %v\n", err)
	}
	return nil
}

func (s *Service) unchanged(ctx context.Context, plan *pendingPlan, current string) error {
	if err := s.quiesce(ctx, current, plan.key); err != nil {
		return err
	}
	for path, want := range map[string]string{current: plan.currentSHA, plan.staged: plan.stagedSHA, s.path(plan.Snapshot): plan.sourceSHA} {
		if got, err := database.FileSHA256(path); err != nil || got != want {
			return ErrPlanStale
		}
	}
	return nil
}

// ReUpgrade 清除回退标记，下次正常启动会重新升级。
func (s *Service) ReUpgrade() error { return s.remove(rolledBackFile) }

// Leave 放弃本次进入恢复的请求。
func (s *Service) Leave() error { return errors.Join(s.Cancel(), s.remove(requestedFile)) }

func (s *Service) remove(name string) error {
	if err := os.Remove(s.path(database.RecoveryDir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("failed to clear recovery state: %w", err)
	}
	return nil
}
