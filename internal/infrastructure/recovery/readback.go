package recovery

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"time"

	"github.com/hzhan516/medmemo/internal/infrastructure/database"
)

// ErrNoReader 表示没有可信的旧版读回器，回退必须停在这里。
var ErrNoReader = errors.New("no trusted reader for this database version")

const readTimeout = 2 * time.Minute

// pinnedReaders 固定每个结构版本允许的旧版源码提交。清单里的其他来源一律不信任。
var pinnedReaders = map[int]string{
	10: "ccbc31e197d4b26933b926f584ed2f47947deb08", // v1.1.3
	15: "b1e7a763cdaad2d16271dde627ec8ad75fc8afb2", // v1.1.10-rc.13
}

// Verifier 用旧版代码读取暂存副本。
type Verifier interface {
	// Reader 返回能读该结构版本的旧版本标识。
	Reader(schema int) (string, error)
	// Read 返回旧版代码读出的记录摘要。
	Read(ctx context.Context, schema int, dataDir string, key []byte) ([]string, error)
}

// ReaderEntry 是读回器清单中的一项，由 scripts/build/build-readback.sh 生成。
type ReaderEntry struct {
	Tag    string `json:"tag"`
	Commit string `json:"commit"`
	Schema int    `json:"schema"`
	File   string `json:"file"`
	SHA256 string `json:"sha256"`
}

// HelperVerifier 运行随应用附带、按清单校验过的旧版读回器。从不下载。
type HelperVerifier struct{ Dir string }

func (v HelperVerifier) entry(schema int) (ReaderEntry, string, error) {
	raw, err := os.ReadFile(filepath.Join(v.Dir, "manifest.json"))
	if err != nil {
		return ReaderEntry{}, "", fmt.Errorf("%w: no reader manifest: %w", ErrNoReader, err)
	}
	var entries []ReaderEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		return ReaderEntry{}, "", fmt.Errorf("%w: unreadable reader manifest: %w", ErrNoReader, err)
	}
	for _, e := range entries {
		if e.Schema != schema || e.Commit != pinnedReaders[schema] || e.File != filepath.Base(e.File) {
			continue
		}
		path := filepath.Join(v.Dir, e.File)
		if sum, err := database.FileSHA256(path); err != nil || sum != e.SHA256 {
			return ReaderEntry{}, "", fmt.Errorf("%w: reader %s does not match its manifest", ErrNoReader, e.Tag)
		}
		return e, path, nil
	}
	return ReaderEntry{}, "", fmt.Errorf("%w: schema %d", ErrNoReader, schema)
}

// Reader 实现 Verifier。
func (v HelperVerifier) Reader(schema int) (string, error) {
	e, _, err := v.entry(schema)
	return e.Tag, err
}

// Read 实现 Verifier。密钥经标准输入传递，不出现在参数或环境变量里。
func (v HelperVerifier) Read(ctx context.Context, schema int, dataDir string, key []byte) ([]string, error) {
	_, path, err := v.entry(schema)
	if err != nil {
		return nil, err
	}
	home, err := os.MkdirTemp(filepath.Dir(dataDir), "home-")
	if err != nil {
		return nil, fmt.Errorf("failed to create reader home: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, path, dataDir)
	cmd.Stdin = bytes.NewReader([]byte(hex.EncodeToString(key)))
	cmd.Stdout, cmd.Stderr = &out, io.Discard
	cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "SystemRoot=" + os.Getenv("SystemRoot")}
	if err := errors.Join(cmd.Run(), os.RemoveAll(home)); err != nil {
		return nil, fmt.Errorf("old version could not read the copy: %w", err)
	}
	var result struct {
		Records []string `json:"records"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		return nil, fmt.Errorf("old version returned an unreadable result: %w", err)
	}
	slices.Sort(result.Records)
	return result.Records, nil
}
