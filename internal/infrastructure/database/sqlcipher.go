// Package database 封装 SQLite / SQLCipher 连接池、迁移与事务管理。
package database

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	sqlite3 "github.com/mutecomm/go-sqlcipher"
	"github.com/viant/sqlite-vec/engine"

	"github.com/hzhan516/medmemo/internal/infrastructure/secret"
)

func init() {
	// 必须在 sql.Open 之前注册，确保所有 SQLite 连接都能使用 vec_cosine / vec_l2
	_ = engine.RegisterVectorFunctions(nil)
}

const dbKeyName = "db_key"

// busyTimeoutMS 是锁冲突时的最长等待。知识库整体恢复必须在单个事务内完成，
// 大库耗时数秒，其他写入方应排队而不是失败。
const busyTimeoutMS = 30000

// SQLCipherConnector SQLCipher 加密数据库连接管理器。
// AES-256-GCM page-level 透明加密，密钥通过 secret.Store 管理。
type SQLCipherConnector struct {
	db   *sql.DB
	path string
	key  []byte
	// AppVersion 写入快照来源记录
	AppVersion string
}

// ResolveDataDir 解析数据目录路径。
// 空值时优先从 MEDMEMO_DATA_DIR 环境变量读取，其次回退到 ~/.medmemo/data。
// 相对路径会自动解析为绝对路径（以用户主目录为基准）。
func ResolveDataDir(dataDir string) string {
	if dataDir == "" {
		if envDir := os.Getenv("MEDMEMO_DATA_DIR"); envDir != "" {
			dataDir = envDir
		} else {
			dataDir = ".medmemo/data"
		}
	}
	if !filepath.IsAbs(dataDir) {
		if home, err := os.UserHomeDir(); err == nil {
			dataDir = filepath.Join(home, dataDir)
		}
	}
	return dataDir
}

// NewSQLCipherConnector 创建 SQLCipher 加密数据库连接。
// 流程：获取主密钥 → 检测明文迁移 → 打开加密库 → 验证密钥 → 配置连接池。
func NewSQLCipherConnector(dataDir string, store secret.Store) (*SQLCipherConnector, error) {
	dataDir = ResolveDataDir(dataDir)
	if err := os.MkdirAll(dataDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create data directory: %w", err)
	}

	dbPath := filepath.Join(dataDir, "medmemo.db")

	// 获取或生成 32 字节主密钥
	key, err := databaseKey(store, dataDir)
	if err != nil {
		return nil, fmt.Errorf("failed to get database key: %w", err)
	}

	if err := refuseEmptyOverBackups(dataDir, dbPath); err != nil {
		return nil, err
	}

	// 检测是否需要明文迁移
	needsMigrate, err := isPlaintextDB(dbPath)
	if err != nil {
		return nil, fmt.Errorf("failed to check database encryption status: %w", err)
	}
	if needsMigrate {
		if err := migrateFromPlaintext(dbPath, key); err != nil {
			return nil, fmt.Errorf("failed to migrate plaintext database: %w", err)
		}
	}

	// 打开加密数据库（DSN 中通过 _pragma_key 传递密钥）
	// 连接级设置必须写在 DSN 里：执行 PRAGMA 只影响连接池中的某一个连接。
	// immediate 事务开始即取写锁，避免读后升级锁时绕过 busy_timeout 直接报错。
	dsn := fmt.Sprintf("%s?_pragma_key=x'%x'&_busy_timeout=%d&_foreign_keys=1&_txlock=immediate", dbPath, key, busyTimeoutMS)
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open sqlcipher database: %w", err)
	}

	// 验证密钥有效性
	if _, err := db.Exec("SELECT count(*) FROM sqlite_master"); err != nil {
		_ = db.Close() // 密钥验证失败后的清理关闭，关闭错误非关键（上方已返回主错误）
		return nil, fmt.Errorf("database key verification failed: %w", err)
	}

	// 连接池配置：桌面端并发场景（流式对话 + 异步事实提取 + UI 查询）需要更大池子
	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(10)

	// DELETE journal 模式，避免 WAL 空主文件导致的密钥验证问题
	if _, err := db.Exec("PRAGMA journal_mode = DELETE"); err != nil {
		_ = db.Close() // journal_mode 设置失败后的清理关闭，关闭错误非关键（上方已返回主错误）
		return nil, fmt.Errorf("failed to set journal mode: %w", err)
	}

	// 加固数据库文件权限，仅允许当前用户读写
	if err := os.Chmod(dbPath, 0600); err != nil {
		fmt.Printf("[SQLCipher] failed to chmod %s to 0600: %v\n", dbPath, err)
	}

	return &SQLCipherConnector{db: db, path: dbPath, key: key}, nil
}

// DB 返回底层 *sql.DB，供 repository 层使用。
func (c *SQLCipherConnector) DB() *sql.DB {
	return c.db
}

// Close 关闭连接。
func (c *SQLCipherConnector) Close() error {
	if c.db != nil {
		return c.db.Close()
	}
	return nil
}

// Migrate 执行版本化数据库迁移，复用 SQLiteConnector 的 schema 逻辑。
// 升级前必须先有一份校验通过的快照，否则不动原库。
func (c *SQLCipherConnector) Migrate(ctx context.Context) error {
	snapshot, err := c.snapshotBeforeUpgrade(ctx)
	if err != nil {
		return fmt.Errorf("failed to back up database before upgrade: %w", err)
	}
	// SQLCipher 的 schema 和 SQLite 完全一致，直接复用现有迁移
	if err := migrateSQLiteSchema(ctx, c.db); err != nil {
		return err
	}
	return c.finishSnapshot(ctx, snapshot)
}

// snapshotBeforeUpgrade 返回本次升级对应快照的路径，无需升级时返回空。
func (c *SQLCipherConnector) snapshotBeforeUpgrade(ctx context.Context) (string, error) {
	var version int
	if err := c.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return "", fmt.Errorf("failed to read schema version: %w", err)
	}
	latest := migrations[len(migrations)-1].version
	if version == 0 {
		return "", nil
	}
	// 上次升级中断时已有的快照更接近原始状态，沿用而不是在半途的库上另做一份
	pending, err := c.unfinishedSnapshot(ctx, version, latest)
	if err != nil || pending != "" || version >= latest {
		return pending, err
	}
	target := fmt.Sprintf("%s.v%d.bak", c.path, version)
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		// 同名文件未经验证不复用，也不覆盖
		target = fmt.Sprintf("%s.v%d-%d.bak", c.path, version, time.Now().UnixNano())
	}
	manifest := Manifest{Kind: KindPreUpgrade, TargetVersion: latest, AppVersion: c.AppVersion}
	err = writeSnapshot(ctx, filepath.Dir(c.path), target, c.key, manifest, func(partial string) error {
		return c.copyWhileWriteLocked(ctx, partial)
	})
	if err != nil {
		return "", err
	}
	return target, nil
}

// 版本没往前走而内容变了，说明之后旧版又写过数据（例如回退后继续使用），旧快照不能顶替。
func (c *SQLCipherConnector) unfinishedSnapshot(ctx context.Context, version, latest int) (string, error) {
	matches, err := filepath.Glob(c.path + ".v*.bak")
	if err != nil {
		return "", fmt.Errorf("failed to list backups: %w", err)
	}
	for _, path := range matches {
		m, err := VerifySnapshot(ctx, path, filepath.Dir(c.path), c.key)
		if err != nil || m.Completed || m.TargetVersion != latest {
			continue
		}
		if version > m.SchemaVersion {
			return path, nil
		}
		sum, err := FileSHA256(c.path)
		if err != nil {
			return "", fmt.Errorf("failed to hash database: %w", err)
		}
		if sum == m.SHA256 {
			return path, nil
		}
	}
	return "", nil
}

// finishSnapshot 在升级完成后标记快照，并只保留这一份：更早的副本会让已删除的健康数据长期滞留。
func (c *SQLCipherConnector) finishSnapshot(ctx context.Context, path string) error {
	if path == "" {
		return nil
	}
	m, err := VerifySnapshot(ctx, path, filepath.Dir(c.path), c.key)
	if err != nil {
		return fmt.Errorf("upgrade snapshot changed during the upgrade: %w", err)
	}
	m.Completed = true
	if err := writeManifest(path, c.key, m); err != nil {
		return fmt.Errorf("failed to record finished upgrade: %w", err)
	}
	return removeOtherBackups(c.path, path)
}

// copyWhileWriteLocked 持写锁复制数据库文件（密文原样复制）。
// 内置 SQLite 版本不支持 VACUUM INTO；DELETE 日志模式下无写事务时主文件即完整快照。
func (c *SQLCipherConnector) copyWhileWriteLocked(ctx context.Context, target string) (err error) {
	conn, err := c.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("failed to reserve a connection: %w", err)
	}
	defer func() { err = errors.Join(err, conn.Close()) }()

	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return fmt.Errorf("failed to lock database: %w", err)
	}
	defer func() {
		_, unlockErr := conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK")
		err = errors.Join(err, unlockErr)
	}()
	return CopyPrivateFile(c.path, target)
}

// CopyPrivateFile 复制为仅本人可读的新文件并落盘，目标已存在时失败。
func CopyPrivateFile(source, target string) (err error) {
	in, err := os.Open(source)
	if err != nil {
		return fmt.Errorf("failed to open source: %w", err)
	}
	defer func() { err = errors.Join(err, in.Close()) }()

	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("failed to create copy: %w", err)
	}
	defer func() { err = errors.Join(err, out.Close()) }()

	if _, err := io.Copy(out, in); err != nil {
		return fmt.Errorf("failed to copy: %w", err)
	}
	if err := out.Sync(); err != nil {
		return fmt.Errorf("failed to sync copy: %w", err)
	}
	return nil
}

func removeOtherBackups(dbPath, keep string) error {
	old, err := filepath.Glob(dbPath + ".v*.bak")
	if err != nil {
		return fmt.Errorf("failed to list old backups: %w", err)
	}
	for _, path := range old {
		if path == keep {
			continue
		}
		if err := removeSnapshot(path); err != nil {
			return fmt.Errorf("failed to remove old backup: %w", err)
		}
	}
	return nil
}

// PurgeBackupsBefore 删除早于 cutoff 的数据库副本：副本里仍保留着用户已删除的健康数据。
// .backup 是明文库加密迁移时留下的原件，同样按期删除。
func (c *SQLCipherConnector) PurgeBackupsBefore(cutoff time.Time) error {
	var expired []string
	for _, pattern := range []string{".v*.bak", ".v*.bak.partial", ".backup"} {
		matches, err := filepath.Glob(c.path + pattern)
		if err != nil {
			return fmt.Errorf("failed to list backups: %w", err)
		}
		expired = append(expired, matches...)
	}
	for _, path := range expired {
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("failed to inspect backup: %w", err)
		}
		if !info.ModTime().Before(cutoff) {
			continue
		}
		if err := removeSnapshot(path); err != nil {
			return fmt.Errorf("failed to remove expired backup: %w", err)
		}
	}
	// 保全副本按回退时承诺的日期清理，不受这里的回收站期限影响
	return PurgePreserved(filepath.Dir(c.path), c.key, time.Now())
}

// ErrKeyUnavailable 表示读不到已有数据的密钥。此时绝不生成替代密钥。
var ErrKeyUnavailable = errors.New("database key unavailable")

// databaseKey 读取数据库密钥；只有确认是全新初始化时才生成。
// 密钥长度非 32 字节视为损坏，直接返回错误。
func databaseKey(store secret.Store, dataDir string) ([]byte, error) {
	key, err := store.Get(dbKeyName)
	if err == nil {
		if len(key) == 32 {
			return key, nil
		}
		return nil, fmt.Errorf("%w: stored key has invalid length %d", ErrKeyUnavailable, len(key))
	}
	if !errors.Is(err, secret.ErrNotFound) {
		return nil, fmt.Errorf("%w: secret storage could not be read: %w", ErrKeyUnavailable, err)
	}
	existing, err := hasEncryptedData(dataDir)
	if err != nil {
		return nil, err
	}
	if existing {
		return nil, fmt.Errorf("%w: data exists but its key is missing", ErrKeyUnavailable)
	}

	// 生成 256 位随机密钥
	key = make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("failed to generate database key: %w", err)
	}
	if err := store.Set(dbKeyName, key); err != nil {
		return nil, fmt.Errorf("failed to store database key: %w", err)
	}
	return key, nil
}

// LoadKey 只读取密钥，供离线恢复使用。
func LoadKey(store secret.Store) ([]byte, error) {
	key, err := store.Get(dbKeyName)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrKeyUnavailable, err)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("%w: stored key has invalid length %d", ErrKeyUnavailable, len(key))
	}
	return key, nil
}

// hasEncryptedData 判断是否存在需要原密钥才能读出的文件。明文旧库首次加密时本就没有密钥。
func hasEncryptedData(dataDir string) (bool, error) {
	for _, pattern := range []string{"medmemo.db", "medmemo.db.*", filepath.Join(RecoveryDir, "*.db")} {
		matches, err := filepath.Glob(filepath.Join(dataDir, pattern))
		if err != nil {
			return false, fmt.Errorf("failed to inspect data directory: %w", err)
		}
		for _, path := range matches {
			header, err := readHeader(path)
			if err != nil {
				return false, fmt.Errorf("failed to inspect existing data: %w", err)
			}
			if len(header) > 0 && string(header) != plaintextHeader {
				return true, nil
			}
		}
	}
	return false, nil
}

const plaintextHeader = "SQLite format 3\x00"

func readHeader(path string) (header []byte, err error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	buffer := make([]byte, len(plaintextHeader))
	n, err := io.ReadFull(file, buffer)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, err
	}
	return buffer[:n], nil
}

// isPlaintextDB 检测数据库是否为明文 SQLite。
func isPlaintextDB(dbPath string) (bool, error) {
	// 文件不存在 = 新建数据库，无需迁移
	if _, err := os.Stat(dbPath); os.IsNotExist(err) {
		return false, nil
	}

	// 获取主文件信息
	info, err := os.Stat(dbPath)
	if err != nil {
		return false, fmt.Errorf("failed to stat database file: %w", err)
	}

	// 主文件为空但存在 WAL：活跃的 WAL 模式数据库，不是明文
	if info.Size() == 0 {
		if _, err := os.Stat(dbPath + "-wal"); err == nil {
			return false, nil
		}
		// 空文件且无 WAL，保守视为无需迁移
		return false, nil
	}

	encrypted, err := sqlite3.IsEncrypted(dbPath)
	if err != nil {
		return false, fmt.Errorf("failed to check encryption status: %w", err)
	}

	// 未加密 = 明文，需要迁移
	return !encrypted, nil
}

// validateAttachPath 验证 ATTACH DATABASE 路径安全性：
// 1. 必须是绝对路径
// 2. 不得包含 .. 目录穿越
// 3. 必须位于数据目录下（防止 attach 到系统敏感文件）
// 4. 单引号已在外层转义，此处额外拒绝含单引号的路径作为纵深防御
// Audit: RR-001 SQLCipher attach path validation
func validateAttachPath(path, dataDir string) error {
	if path == "" {
		return fmt.Errorf("attach path is empty")
	}
	if !filepath.IsAbs(path) {
		return fmt.Errorf("attach path must be absolute: %s", path)
	}
	if strings.Contains(path, "..") {
		return fmt.Errorf("attach path contains directory traversal: %s", path)
	}
	if strings.Contains(path, "'") {
		return fmt.Errorf("attach path contains single quote: %s", path)
	}
	dataDir = filepath.Clean(dataDir)
	cleanPath := filepath.Clean(path)
	if !strings.HasPrefix(cleanPath, dataDir+string(filepath.Separator)) && cleanPath != dataDir {
		return fmt.Errorf("attach path must be under data directory: %s", path)
	}
	return nil
}

// migrateFromPlaintext 将明文 SQLite 迁移为 SQLCipher 加密数据库。
// 使用 sqlcipher_export() 保证 schema、数据、索引完整复制。
// 原始文件保留为 .backup。
// Audit: RR-001 路径白名单验证 + 单引号转义防止 SQL 注入
func migrateFromPlaintext(dbPath string, key []byte) error {
	// 用 SQLCipher 打开明文数据库（不设置密钥即可打开明文 db）
	plainDB, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		return fmt.Errorf("failed to open plaintext database: %w", err)
	}

	// 验证是有效的 SQLite 数据库
	var count int
	if err := plainDB.QueryRow("SELECT count(*) FROM sqlite_master").Scan(&count); err != nil {
		_ = plainDB.Close() // 明文数据库验证失败后的清理关闭，关闭错误非关键（上方已返回主错误）
		return fmt.Errorf("plaintext database verification failed: %w", err)
	}

	// 保留 schema 版本号，避免加密迁移后重复执行历史迁移
	var plaintextUserVersion int
	if err := plainDB.QueryRow("PRAGMA user_version").Scan(&plaintextUserVersion); err != nil {
		_ = plainDB.Close()
		return fmt.Errorf("failed to read plaintext schema version: %w", err)
	}

	// ATTACH 新的加密数据库
	newPath := dbPath + ".new"
	_ = os.Remove(newPath) // 清理可能残留的临时文件

	// 验证 attach 路径安全性（白名单 + 目录穿越防护）
	dataDir := filepath.Dir(dbPath)
	if err := validateAttachPath(newPath, dataDir); err != nil {
		_ = plainDB.Close()
		return fmt.Errorf("attach path validation failed: %w", err)
	}

	// 对路径中的单引号做 SQL 转义，防止注入（纵深防御，validateAttachPath 已拒绝含单引号路径）
	escapedPath := strings.ReplaceAll(newPath, "'", "''")
	attachSQL := fmt.Sprintf("ATTACH DATABASE '%s' AS encrypted KEY \"x'%x'\"", escapedPath, key)
	if _, err := plainDB.Exec(attachSQL); err != nil {
		_ = plainDB.Close()    // attach 失败后的清理关闭，关闭错误非关键（上方已返回主错误）
		_ = os.Remove(newPath) // 清理临时加密文件，Remove 错误不影响主错误返回
		return fmt.Errorf("failed to attach encrypted database: %w", err)
	}

	// 执行 SQLCipher 原生导出
	if _, err := plainDB.Exec("SELECT sqlcipher_export('encrypted')"); err != nil {
		_ = plainDB.Close()    // 导出失败后的清理关闭，关闭错误非关键（上方已返回主错误）
		_ = os.Remove(newPath) // 清理临时加密文件，Remove 错误不影响主错误返回
		return fmt.Errorf("sqlcipher_export failed: %w", err)
	}

	// sqlcipher_export 不复制 user_version，需手动恢复
	pragmaUserVersion := "PRAGMA encrypted.user_version = " + strconv.Itoa(plaintextUserVersion)
	if _, err := plainDB.Exec(pragmaUserVersion); err != nil {
		_ = plainDB.Close()
		_ = os.Remove(newPath)
		return fmt.Errorf("failed to set encrypted schema version: %w", err)
	}

	// DETACH
	if _, err := plainDB.Exec("DETACH DATABASE encrypted"); err != nil {
		_ = plainDB.Close()    // detach 失败后的清理关闭，关闭错误非关键（上方已返回主错误）
		_ = os.Remove(newPath) // 清理临时加密文件，Remove 错误不影响主错误返回
		return fmt.Errorf("failed to detach encrypted database: %w", err)
	}

	// 关闭明文连接
	if err := plainDB.Close(); err != nil {
		_ = os.Remove(newPath) // 明文关闭失败时清理临时加密文件，Remove 错误不影响主错误返回
		return fmt.Errorf("failed to close plaintext database: %w", err)
	}

	// 验证加密文件是否生成
	encrypted, err := sqlite3.IsEncrypted(newPath)
	if err != nil || !encrypted {
		_ = os.Remove(newPath) // 加密验证失败时清理临时文件，Remove 错误不影响主错误返回
		return fmt.Errorf("encrypted database verification failed")
	}

	// 原子替换：明文 → backup，加密 → 主路径
	backupPath := dbPath + ".backup"
	if err := os.Rename(dbPath, backupPath); err != nil {
		_ = os.Remove(newPath) // 备份失败时清理临时加密文件，Remove 错误不影响主错误返回
		return fmt.Errorf("failed to backup plaintext database: %w", err)
	}
	if err := os.Rename(newPath, dbPath); err != nil {
		// 尝试恢复
		_ = os.Rename(backupPath, dbPath) // 恢复回退，Rename 失败无额外补救措施（已返回主错误）
		_ = os.Remove(newPath)            // 清理残留临时文件，Remove 错误不影响主错误返回
		return fmt.Errorf("failed to replace with encrypted database: %w", err)
	}
	now := time.Now()
	if err := os.Chtimes(backupPath, now, now); err != nil {
		// 时间戳写入失败只会让原件提前到期，不影响已完成的迁移
		fmt.Printf("[database] failed to stamp plaintext backup: %v\n", err)
	}

	return nil
}

// schemaMigration 描述一次 schema 升级
type schemaMigration struct {
	version int
	sql     string
}

// SQLite/SQLCipher schema 迁移定义，按 version 升序排列；提取为包级变量供测试构造历史版本 fixture
var migrations = []schemaMigration{
	{
		version: 1,
		sql: `
		CREATE TABLE IF NOT EXISTS conversations (
			id TEXT PRIMARY KEY,
			title TEXT NOT NULL DEFAULT '',
			model TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			archived_at INTEGER,
			deleted_at INTEGER
		);
		CREATE INDEX IF NOT EXISTS idx_conversations_updated ON conversations(updated_at);
		CREATE INDEX IF NOT EXISTS idx_conversations_deleted ON conversations(deleted_at);
		`,
	},
	{
		version: 2,
		sql: `
		CREATE TABLE IF NOT EXISTS messages (
			id TEXT PRIMARY KEY,
			conversation_id TEXT NOT NULL,
			role TEXT NOT NULL,
			content TEXT NOT NULL,
			tokens INTEGER DEFAULT 0,
			created_at INTEGER NOT NULL,
			deleted_at INTEGER,
			FOREIGN KEY (conversation_id) REFERENCES conversations(id) ON DELETE CASCADE
		);
		CREATE INDEX IF NOT EXISTS idx_messages_conv ON messages(conversation_id, created_at);
		CREATE INDEX IF NOT EXISTS idx_messages_deleted ON messages(deleted_at);
		`,
	},
	{
		version: 3,
		sql: `
		CREATE TABLE IF NOT EXISTS memories (
			id TEXT PRIMARY KEY,
			tier INTEGER NOT NULL,
			content TEXT NOT NULL,
			tags TEXT,
			source_conv TEXT,
			confidence REAL DEFAULT 1.0,
			created_at INTEGER NOT NULL,
			accessed_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_memories_tier ON memories(tier);
		CREATE INDEX IF NOT EXISTS idx_memories_accessed ON memories(accessed_at);
		`,
	},
	{
		version: 4,
		sql: `
		CREATE TABLE IF NOT EXISTS disclaimer_acceptance (
			version TEXT PRIMARY KEY,
			accepted_at INTEGER NOT NULL,
			text_hash TEXT
		);
		`,
	},
	{
		version: 5,
		sql: `
		CREATE TABLE IF NOT EXISTS providers (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			api_host TEXT NOT NULL,
			api_key BLOB NOT NULL,
			model_id TEXT NOT NULL,
			temperature REAL DEFAULT 0.7,
			timeout_ms INTEGER DEFAULT 30000,
			max_retries INTEGER DEFAULT 3,
			group_name TEXT DEFAULT '',
			enabled INTEGER DEFAULT 1,
			sort_order INTEGER DEFAULT 0,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_providers_enabled ON providers(enabled);
		CREATE INDEX IF NOT EXISTS idx_providers_group ON providers(group_name, sort_order);
		`,
	},
	{
		version: 6,
		sql: `
		ALTER TABLE providers ADD COLUMN auth_method TEXT DEFAULT 'api_key';
		ALTER TABLE providers ADD COLUMN auth_params TEXT DEFAULT '{}';
		`,
	},
	{
		version: 7,
		sql: `
		CREATE TABLE IF NOT EXISTS raw_dialogues (
			message_id TEXT PRIMARY KEY,
			session_id TEXT NOT NULL,
			role TEXT NOT NULL CHECK(role IN ('user','assistant','system')),
			content TEXT NOT NULL,
			model_name TEXT,
			timestamp INTEGER NOT NULL,
			extraction_status TEXT DEFAULT 'unprocessed' CHECK(extraction_status IN ('unprocessed','processing','processed','failed')),
			created_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_raw_session_time ON raw_dialogues(session_id, timestamp);
		CREATE INDEX IF NOT EXISTS idx_raw_extraction_status ON raw_dialogues(extraction_status);

		CREATE TABLE IF NOT EXISTS extracted_facts (
			fact_id TEXT PRIMARY KEY,
			subject TEXT NOT NULL,
			predicate TEXT NOT NULL,
			object TEXT NOT NULL,
			confidence REAL NOT NULL CHECK(confidence >= 0 AND confidence <= 1),
			source_msg_ids TEXT NOT NULL,
			status TEXT DEFAULT 'pending' CHECK(status IN ('pending','approved','rejected')),
			scored_at INTEGER,
			reviewed_at INTEGER,
			created_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_fact_confidence ON extracted_facts(confidence);
		CREATE INDEX IF NOT EXISTS idx_fact_status ON extracted_facts(status);

		CREATE TABLE IF NOT EXISTS semantic_embeddings (
			embedding_id TEXT PRIMARY KEY,
			fact_id TEXT NOT NULL UNIQUE,
			vector BLOB NOT NULL,
			model_version TEXT NOT NULL DEFAULT 'all-MiniLM-L6-v2',
			created_at INTEGER NOT NULL,
			FOREIGN KEY (fact_id) REFERENCES extracted_facts(fact_id) ON DELETE CASCADE
		);
		CREATE INDEX IF NOT EXISTS idx_embedding_fact ON semantic_embeddings(fact_id);
		`,
	},
	{
		version: 8,
		sql: `
		-- v1.1 DoD A1: 为 extracted_facts 添加敏感信息标记列
		ALTER TABLE extracted_facts ADD COLUMN is_sensitive INTEGER DEFAULT 0;
		`,
	},
	{
		version: 9,
		sql: `
		-- v1.1 DoD A3: 审计日志表
		CREATE TABLE IF NOT EXISTS audit_logs (
			id TEXT PRIMARY KEY,
			action TEXT NOT NULL CHECK(action IN ('CREATE','APPROVE','REJECT','DELETE')),
			target_type TEXT NOT NULL DEFAULT 'fact',
			target_id TEXT NOT NULL,
			old_value TEXT,
			new_value TEXT,
			actor TEXT NOT NULL DEFAULT 'user',
			timestamp INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_audit_target ON audit_logs(target_type, target_id);
		CREATE INDEX IF NOT EXISTS idx_audit_timestamp ON audit_logs(timestamp);
		`,
	},
	{
		version: 10,
		sql: `
		-- v1.1 回答置信度机制: 扩展 messages 表存储 token 拆分与置信度
		ALTER TABLE messages ADD COLUMN prompt_tokens INTEGER DEFAULT 0;
		ALTER TABLE messages ADD COLUMN completion_tokens INTEGER DEFAULT 0;
		ALTER TABLE messages ADD COLUMN confidence_score REAL;
		ALTER TABLE messages ADD COLUMN confidence_level TEXT;
		ALTER TABLE messages ADD COLUMN confidence_json TEXT;
		`,
	},
	{
		version: 11,
		sql: `
		-- v1.1.4: 为 embedding 版本迁移优化查询性能
		CREATE INDEX IF NOT EXISTS idx_embedding_model_version 
		    ON semantic_embeddings(model_version);
		`,
	},
	{
		version: 12,
		sql: `
		-- v1.1.9: 回答准确率反馈持久化
		CREATE TABLE IF NOT EXISTS answer_feedback (
			message_id TEXT NOT NULL,
			answer_type TEXT NOT NULL,
			feedback TEXT NOT NULL CHECK(feedback IN ('helpful','inaccurate')),
			created_at INTEGER NOT NULL,
			PRIMARY KEY (message_id, answer_type)
		);

		CREATE TABLE IF NOT EXISTS answer_accuracy_stats (
			answer_type TEXT PRIMARY KEY,
			correct_count INTEGER NOT NULL DEFAULT 0,
			total_count INTEGER NOT NULL DEFAULT 0,
			updated_at INTEGER NOT NULL
		);
		`,
	},
	{
		version: 13,
		sql: `
		-- v1.1.9: 知识库 RAG 表结构
		CREATE TABLE IF NOT EXISTS knowledge_documents (
			document_id TEXT PRIMARY KEY,
			title TEXT NOT NULL DEFAULT '',
			source_type TEXT NOT NULL,
			citation TEXT NOT NULL DEFAULT '',
			url TEXT NOT NULL DEFAULT '',
			language TEXT NOT NULL DEFAULT '',
			checksum TEXT NOT NULL UNIQUE,
			metadata_json TEXT NOT NULL DEFAULT '{}',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		);

		CREATE TABLE IF NOT EXISTS knowledge_chunks (
			chunk_id TEXT PRIMARY KEY,
			document_id TEXT NOT NULL,
			chunk_index INTEGER NOT NULL,
			content TEXT NOT NULL,
			token_count INTEGER NOT NULL DEFAULT 0,
			metadata_json TEXT NOT NULL DEFAULT '{}',
			created_at INTEGER NOT NULL,
			FOREIGN KEY (document_id) REFERENCES knowledge_documents(document_id) ON DELETE CASCADE,
			UNIQUE(document_id, chunk_index)
		);
		CREATE INDEX IF NOT EXISTS idx_knowledge_chunks_document_id ON knowledge_chunks(document_id);

		CREATE TABLE IF NOT EXISTS knowledge_terms (
			term TEXT NOT NULL,
			chunk_id TEXT NOT NULL,
			tf INTEGER NOT NULL DEFAULT 0,
			document_id TEXT NOT NULL,
			PRIMARY KEY (term, chunk_id),
			FOREIGN KEY (chunk_id) REFERENCES knowledge_chunks(chunk_id) ON DELETE CASCADE
		);
		CREATE INDEX IF NOT EXISTS idx_knowledge_terms_term ON knowledge_terms(term);
		CREATE INDEX IF NOT EXISTS idx_knowledge_terms_chunk_id ON knowledge_terms(chunk_id);
		CREATE INDEX IF NOT EXISTS idx_knowledge_terms_document_id ON knowledge_terms(document_id);

		CREATE TABLE IF NOT EXISTS knowledge_embeddings (
			chunk_id TEXT PRIMARY KEY,
			model_version TEXT NOT NULL,
			dimension INTEGER NOT NULL,
			embedding BLOB NOT NULL,
			created_at INTEGER NOT NULL,
			FOREIGN KEY (chunk_id) REFERENCES knowledge_chunks(chunk_id) ON DELETE CASCADE
		);

		CREATE TABLE IF NOT EXISTS knowledge_import_jobs (
			job_id TEXT PRIMARY KEY,
			status TEXT NOT NULL,
			total INTEGER NOT NULL DEFAULT 0,
			processed INTEGER NOT NULL DEFAULT 0,
			error_message TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		);
		`,
	},
	{
		version: 14,
		sql: `
		-- v1.1.10 M07: 持久化 provider 类型，避免每次运行时靠 api_host 推断本地/云端。
		-- 旧行 provider_type 为空，读取时回退 InferProviderType(api_host) 保持向后兼容。
		ALTER TABLE providers ADD COLUMN provider_type TEXT DEFAULT '';
		`,
	},
	{
		version: 15,
		sql: `
		-- v1.1.10 M02: 持久化 provider 模型列表（含每模型最大上下文长度），
		-- 修复重启后模型配置与 MaxContextLength 丢失、回落默认 8192 的问题。
		ALTER TABLE providers ADD COLUMN models TEXT DEFAULT '[]';
		`,
	},
	{
		version: 16,
		sql: `
		-- v1.1.10: 实际测量时间与录入时间分开记录；历史记录保持 NULL（未知）。
		ALTER TABLE extracted_facts ADD COLUMN observed_at INTEGER;
		`,
	},
	{
		version: 17,
		sql: `
		-- v1.1.10 D6: 事实提取任务落库，重试与死信可追踪。
		CREATE TABLE extraction_jobs (
			job_id TEXT PRIMARY KEY,
			conversation_id TEXT NOT NULL,
			content TEXT NOT NULL,
			provider_id TEXT NOT NULL,
			attempts INTEGER NOT NULL DEFAULT 0,
			dead INTEGER NOT NULL DEFAULT 0,
			last_error TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			next_attempt_at INTEGER NOT NULL
		);
		-- 会话删除（软删或硬删）时，排队中的原文一并清除。
		CREATE TRIGGER extraction_jobs_soft_delete AFTER UPDATE OF deleted_at ON conversations
		WHEN NEW.deleted_at IS NOT NULL
		BEGIN DELETE FROM extraction_jobs WHERE conversation_id = NEW.id; END;
		CREATE TRIGGER extraction_jobs_hard_delete AFTER DELETE ON conversations
		BEGIN DELETE FROM extraction_jobs WHERE conversation_id = OLD.id; END;
		`,
	},
	{
		version: 18,
		sql: `
		-- v1.1.10 M05: 事实类别、编辑历史与来源追溯。
		ALTER TABLE extracted_facts ADD COLUMN fact_type TEXT NOT NULL DEFAULT '';
		ALTER TABLE extraction_jobs ADD COLUMN source_msg_id TEXT NOT NULL DEFAULT '';
		CREATE TABLE fact_versions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			fact_id TEXT NOT NULL,
			subject TEXT NOT NULL,
			predicate TEXT NOT NULL,
			object TEXT NOT NULL,
			confidence REAL NOT NULL,
			fact_type TEXT NOT NULL,
			replaced_at INTEGER NOT NULL
		);
		CREATE INDEX idx_fact_versions_fact ON fact_versions(fact_id);
		-- 审计表的 CHECK 约束不含 UPDATE，SQLite 只能重建表。
		ALTER TABLE audit_logs RENAME TO audit_logs_v9;
		CREATE TABLE audit_logs (
			id TEXT PRIMARY KEY,
			action TEXT NOT NULL CHECK(action IN ('CREATE','APPROVE','REJECT','DELETE','UPDATE')),
			target_type TEXT NOT NULL DEFAULT 'fact',
			target_id TEXT NOT NULL,
			old_value TEXT,
			new_value TEXT,
			actor TEXT NOT NULL DEFAULT 'user',
			timestamp INTEGER NOT NULL
		);
		INSERT INTO audit_logs SELECT * FROM audit_logs_v9;
		DROP TABLE audit_logs_v9;
		CREATE INDEX idx_audit_target ON audit_logs(target_type, target_id);
		CREATE INDEX idx_audit_timestamp ON audit_logs(timestamp);
		-- 删除事实即永久擦除，旧版本不得残留。
		CREATE TRIGGER fact_versions_erase AFTER DELETE ON extracted_facts
		BEGIN DELETE FROM fact_versions WHERE fact_id = OLD.fact_id; END;
		`,
	},
	{
		version: 19,
		sql: `
		-- v1.1.10 M05: 删除的记忆保留 30 天，可恢复；回收站与事实表分开，读取路径无需过滤。
		CREATE TABLE fact_trash (
			fact_id TEXT PRIMARY KEY,
			subject TEXT NOT NULL,
			predicate TEXT NOT NULL,
			object TEXT NOT NULL,
			confidence REAL NOT NULL,
			source_msg_ids TEXT NOT NULL,
			status TEXT,
			is_sensitive INTEGER,
			scored_at INTEGER,
			reviewed_at INTEGER,
			created_at INTEGER NOT NULL,
			observed_at INTEGER,
			fact_type TEXT NOT NULL,
			deleted_at INTEGER NOT NULL
		);
		DROP TRIGGER fact_versions_erase;
		-- 旧版本随记录一起保留，记录彻底消失时才擦除。
		CREATE TRIGGER fact_versions_erase AFTER DELETE ON extracted_facts
		WHEN NOT EXISTS (SELECT 1 FROM fact_trash WHERE fact_id = OLD.fact_id)
		BEGIN DELETE FROM fact_versions WHERE fact_id = OLD.fact_id; END;
		CREATE TRIGGER fact_trash_erase AFTER DELETE ON fact_trash
		WHEN NOT EXISTS (SELECT 1 FROM extracted_facts WHERE fact_id = OLD.fact_id)
		BEGIN DELETE FROM fact_versions WHERE fact_id = OLD.fact_id; END;
		`,
	},
	{
		version: 20,
		sql: `
		-- v1.1.10 M04: 导入任务可续传，需记录来源文件与目标文档。
		ALTER TABLE knowledge_import_jobs ADD COLUMN file_path TEXT NOT NULL DEFAULT '';
		ALTER TABLE knowledge_import_jobs ADD COLUMN checksum TEXT NOT NULL DEFAULT '';
		ALTER TABLE knowledge_import_jobs ADD COLUMN document_id TEXT NOT NULL DEFAULT '';
		-- 旧版本遗留的未完成任务没有来源文件，无法续传。
		UPDATE knowledge_import_jobs SET status = 'error', error_message = '应用升级前中断，请重新导入'
		WHERE status = 'pending';
		`,
	},
	{
		version: 21,
		sql: `
		-- v1.1.10: 知识库历史版本，内容为与导出相同的 JSON，随数据库加密。
		CREATE TABLE IF NOT EXISTS knowledge_snapshots (
			snapshot_id TEXT PRIMARY KEY,
			note TEXT NOT NULL DEFAULT '',
			documents INTEGER NOT NULL DEFAULT 0,
			payload BLOB NOT NULL,
			created_at INTEGER NOT NULL
		);
		`,
	},
	{
		version: 22,
		sql: `
		-- v1.1.10: 覆盖索引让关键词排序不必读取片段正文。
		CREATE INDEX IF NOT EXISTS idx_knowledge_terms_score ON knowledge_terms(term, chunk_id, tf);
		CREATE INDEX IF NOT EXISTS idx_knowledge_chunks_length ON knowledge_chunks(chunk_id, token_count);
		DROP INDEX IF EXISTS idx_knowledge_terms_term;
		`,
	},
	{
		version: 23,
		sql: `
		-- v1.1.10: 自动标题只排一次且不覆盖手动标题（#281）。已有会话一律保留原样。
		ALTER TABLE conversations ADD COLUMN title_state TEXT NOT NULL DEFAULT '';
		UPDATE conversations SET title_state = 'kept';
		`,
	},
}

// applyMigrationsUpTo 将 schema 迁移应用到指定目标版本（含），供测试构造历史版本 fixture
func applyMigrationsUpTo(ctx context.Context, db *sql.DB, target int) error {
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("failed to read schema version: %w", err)
	}

	for _, m := range migrations {
		if m.version > target {
			continue
		}
		if version >= m.version {
			continue
		}
		if err := applyMigration(ctx, db, m); err != nil {
			return err
		}
		version = m.version
	}

	return nil
}

// applyMigration 把单步结构变更和版本号放在同一事务里：
// 中断后不会留下半套结构导致重试时永远失败。
func applyMigration(ctx context.Context, db *sql.DB, m schemaMigration) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin migration v%d: %w", m.version, err)
	}
	defer func() { _ = tx.Rollback() }() // 提交成功后为空操作

	if _, err := tx.ExecContext(ctx, m.sql); err != nil {
		return fmt.Errorf("failed to apply migration v%d: %w", m.version, err)
	}
	// PRAGMA 不支持参数化，使用 strconv 避免 fmt.Sprintf 拼接
	if _, err := tx.ExecContext(ctx, "PRAGMA user_version = "+strconv.Itoa(m.version)); err != nil {
		return fmt.Errorf("failed to update schema version to v%d: %w", m.version, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit migration v%d: %w", m.version, err)
	}
	return nil
}

// migrateSQLiteSchema 执行 SQLite/SQLCipher 共用的 schema 迁移。
func migrateSQLiteSchema(ctx context.Context, db *sql.DB) error {
	return applyMigrationsUpTo(ctx, db, math.MaxInt)
}

// ErrDatabaseMissing 表示数据库文件不见了但备份还在：建一个空库会被当成数据已恢复。
var ErrDatabaseMissing = errors.New("database file is missing while backups of it exist")

func refuseEmptyOverBackups(dataDir, dbPath string) error {
	if _, err := os.Stat(dbPath); !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	for _, pattern := range []string{dbPath + ".v*.bak", filepath.Join(dataDir, RecoveryDir, "preserved-*.db")} {
		found, err := filepath.Glob(pattern)
		if err != nil {
			return fmt.Errorf("failed to look for backups: %w", err)
		}
		if len(found) > 0 {
			return fmt.Errorf("%w: restore %s or move the backups away", ErrDatabaseMissing, filepath.Base(dbPath))
		}
	}
	return nil
}
