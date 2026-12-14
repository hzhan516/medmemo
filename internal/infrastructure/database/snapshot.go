package database

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// RecoveryDir 是数据目录下保全副本与回退状态的子目录。
// 旧客户端只清理 medmemo.db.v*.bak 和 .backup，放在子目录里不会被它们删掉。
const RecoveryDir = "recovery"

const (
	// KindPreUpgrade 是结构升级前的快照
	KindPreUpgrade = "pre-upgrade"
	// KindPreserved 是回退前保全的当前库
	KindPreserved = "preserved"

	manifestSuffix = ".json"
	partialSuffix  = ".partial"
)

// ErrUntrustedSnapshot 表示副本缺少可信来源或与记录不符，不能用于回退。
var ErrUntrustedSnapshot = errors.New("snapshot cannot be trusted")

// Manifest 是副本的来源记录。MAC 用数据库密钥计算，没有密钥无法伪造。
type Manifest struct {
	Kind          string    `json:"kind"`
	Profile       string    `json:"profile"`
	SchemaVersion int       `json:"schema_version"`
	TargetVersion int       `json:"target_version,omitempty"`
	Completed     bool      `json:"completed"`
	AppVersion    string    `json:"app_version"`
	CreatedAt     time.Time `json:"created_at"`
	RetainUntil   time.Time `json:"retain_until,omitzero"`
	SHA256        string    `json:"sha256"`
	MAC           string    `json:"mac"`
}

// WriteSnapshot 把已关闭写入的数据库复制为带来源记录的加密副本，读回校验通过才算数。
func WriteSnapshot(ctx context.Context, source, target string, key []byte, m Manifest) error {
	return writeSnapshot(ctx, filepath.Dir(source), target, key, m, func(partial string) error {
		return CopyPrivateFile(source, partial)
	})
}

func writeSnapshot(ctx context.Context, dataDir, target string, key []byte, m Manifest, copyTo func(string) error) (err error) {
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("snapshot target already exists or cannot be checked: %s", filepath.Base(target))
	}
	partial := target + partialSuffix
	if err := os.Remove(partial); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("failed to remove partial snapshot: %w", err)
	}
	// 失败时不留下半成品：磁盘写满时反复重试会越积越多
	defer func() {
		if err != nil {
			err = errors.Join(err, removeIfPresent(partial), removeIfPresent(target+manifestSuffix))
		}
	}()
	if err := copyTo(partial); err != nil {
		return fmt.Errorf("failed to copy database: %w", err)
	}
	version, err := InspectDatabase(ctx, partial, key)
	if err != nil {
		return fmt.Errorf("snapshot failed verification: %w", err)
	}
	m.Profile, m.SchemaVersion, m.CreatedAt = profileID(dataDir), version, time.Now().UTC()
	if m.SHA256, err = FileSHA256(partial); err != nil {
		return fmt.Errorf("failed to hash snapshot: %w", err)
	}
	// 先写来源记录再改名：任何时刻都不会出现没有记录、永远清理不掉的副本
	if err := writeManifest(target, key, m); err != nil {
		return err
	}
	if err := os.Rename(partial, target); err != nil {
		return fmt.Errorf("failed to finalize snapshot: %w", err)
	}
	return nil
}

func removeIfPresent(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("failed to remove %s: %w", filepath.Base(path), err)
	}
	return nil
}

// VerifySnapshot 确认副本属于本资料、来源记录未被改动、内容与记录一致且可完整读出。
func VerifySnapshot(ctx context.Context, path, dataDir string, key []byte) (Manifest, error) {
	m, err := readManifest(path, key)
	if err != nil {
		return Manifest{}, err
	}
	if m.Profile != profileID(dataDir) {
		return Manifest{}, fmt.Errorf("%w: it belongs to another data directory", ErrUntrustedSnapshot)
	}
	sum, err := FileSHA256(path)
	if err != nil || sum != m.SHA256 {
		return Manifest{}, fmt.Errorf("%w: content does not match its record", ErrUntrustedSnapshot)
	}
	version, err := InspectDatabase(ctx, path, key)
	if err != nil || version != m.SchemaVersion {
		return Manifest{}, fmt.Errorf("%w: database check failed: %w", ErrUntrustedSnapshot, err)
	}
	return m, nil
}

// InspectDatabase 用给定密钥读完整个库，返回结构版本。
func InspectDatabase(ctx context.Context, path string, key []byte) (version int, err error) {
	db, err := OpenEncrypted(path, key)
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	var result string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&result); err != nil {
		return 0, fmt.Errorf("failed to check integrity: %w", err)
	}
	if result != "ok" {
		return 0, fmt.Errorf("integrity check reported damage")
	}
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return 0, fmt.Errorf("failed to read schema version: %w", err)
	}
	return version, nil
}

// OpenEncrypted 打开已存在的加密库，不建库、不迁移。
func OpenEncrypted(path string, key []byte) (*sql.DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("database not found: %w", err)
	}
	db, err := sql.Open("sqlite3", fmt.Sprintf("%s?_pragma_key=x'%x'", path, key))
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}
	if _, err := db.Exec("SELECT count(*) FROM sqlite_master"); err != nil {
		return nil, errors.Join(fmt.Errorf("database key verification failed: %w", err), db.Close())
	}
	return db, nil
}

// PurgePreserved 删除承诺期限已到的保全副本。来源记录读不出的副本保留不动。
// 应用未运行期间到期的副本在下次启动的定期清理中处理。
func PurgePreserved(dataDir string, key []byte, now time.Time) error {
	// 崩溃或断电留下的半成品是完整的健康数据副本，且永远不会被记录
	partials, err := filepath.Glob(filepath.Join(dataDir, RecoveryDir, "preserved-*.db"+partialSuffix))
	if err != nil {
		return fmt.Errorf("failed to list partial copies: %w", err)
	}
	for _, path := range partials {
		if err := removeIfPresent(path); err != nil {
			return err
		}
	}
	matches, err := filepath.Glob(filepath.Join(dataDir, RecoveryDir, "preserved-*.db"))
	if err != nil {
		return fmt.Errorf("failed to list preserved copies: %w", err)
	}
	for _, path := range matches {
		m, err := readManifest(path, key)
		if err != nil || m.RetainUntil.IsZero() || now.Before(m.RetainUntil) {
			continue
		}
		if err := removeSnapshot(path); err != nil {
			return err
		}
	}
	return nil
}

func removeSnapshot(path string) error {
	for _, file := range []string{path, path + manifestSuffix} {
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("failed to remove snapshot: %w", err)
		}
	}
	return nil
}

func profileID(dataDir string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(dataDir)))
	return hex.EncodeToString(sum[:])
}

// FileSHA256 返回文件内容摘要。
func FileSHA256(path string) (sum string, err error) {
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("failed to open file: %w", err)
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", fmt.Errorf("failed to read file: %w", err)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func manifestMAC(key []byte, m Manifest) (string, error) {
	m.MAC = ""
	raw, err := json.Marshal(m)
	if err != nil {
		return "", fmt.Errorf("failed to encode manifest: %w", err)
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(raw)
	return hex.EncodeToString(mac.Sum(nil)), nil
}

func writeManifest(snapshot string, key []byte, m Manifest) error {
	mac, err := manifestMAC(key, m)
	if err != nil {
		return err
	}
	m.MAC = mac
	raw, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("failed to encode manifest: %w", err)
	}
	return WriteFileAtomic(snapshot+manifestSuffix, raw)
}

func readManifest(snapshot string, key []byte) (Manifest, error) {
	raw, err := os.ReadFile(snapshot + manifestSuffix)
	if err != nil {
		return Manifest{}, fmt.Errorf("%w: no source record: %w", ErrUntrustedSnapshot, err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Manifest{}, fmt.Errorf("%w: unreadable source record: %w", ErrUntrustedSnapshot, err)
	}
	mac, err := manifestMAC(key, m)
	if err != nil || !hmac.Equal([]byte(mac), []byte(m.MAC)) {
		return Manifest{}, fmt.Errorf("%w: source record was not written with this key", ErrUntrustedSnapshot)
	}
	return m, nil
}

// WriteFileAtomic 先写临时文件并落盘再改名，中断后不会留下半份内容。
func WriteFileAtomic(path string, data []byte) (err error) {
	temp := path + partialSuffix
	file, err := os.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("failed to create file: %w", err)
	}
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return fmt.Errorf("failed to write file: %w", err)
	}
	if err := os.Rename(temp, path); err != nil {
		return fmt.Errorf("failed to replace file: %w", err)
	}
	return SyncDir(filepath.Dir(path))
}

// SyncDir 使改名在掉电后仍然有效。Windows 不支持对目录落盘。
func SyncDir(dir string) (err error) {
	if runtime.GOOS == "windows" {
		return nil
	}
	handle, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("failed to open directory: %w", err)
	}
	defer func() { err = errors.Join(err, handle.Close()) }()
	if err := handle.Sync(); err != nil {
		return fmt.Errorf("failed to sync directory: %w", err)
	}
	return nil
}
