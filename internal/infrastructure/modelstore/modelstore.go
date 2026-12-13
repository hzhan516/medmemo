// Package modelstore 按需下载可选的本地 ONNX 模型：固定版本、断点续传、SHA-256 校验。
package modelstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
)

// File 是模型的一个文件；Path 相对于下载源根地址。
type File struct {
	Name   string
	Path   string
	SHA256 string
	Size   int64
}

// Model 是一组安装在同一目录下的文件。
type Model struct {
	Name  string
	Files []File
}

// Size 返回模型全部文件的字节数。
func (m Model) Size() int64 {
	var total int64
	for _, f := range m.Files {
		total += f.Size
	}
	return total
}

// Progress 报告整个模型已下载与总字节数。
type Progress func(done, total int64)

// Store 管理 BaseDir 下的模型。BaseURL 可指向镜像站，内容由 SHA-256 保证一致。
type Store struct {
	BaseDir string
	BaseURL string
}

// Dir 返回模型目录。
func (s Store) Dir(m Model) string { return filepath.Join(s.BaseDir, m.Name) }

// Installed 只比对文件大小：完整哈希已在下载落盘前校验过。
func (s Store) Installed(m Model) bool {
	for _, f := range m.Files {
		info, err := os.Stat(filepath.Join(s.Dir(m), f.Name))
		if err != nil || info.Size() != f.Size {
			return false
		}
	}
	return true
}

// Download 补齐缺失文件；中断后再次调用会从已下载的字节继续。
func (s Store) Download(ctx context.Context, m Model, progress Progress) error {
	if err := os.MkdirAll(s.Dir(m), 0o700); err != nil {
		return fmt.Errorf("failed to create model dir: %w", err)
	}
	var finished int64
	for _, f := range m.Files {
		report := func(current int64) {
			if progress != nil {
				progress(finished+current, m.Size())
			}
		}
		if err := s.downloadFile(ctx, f, filepath.Join(s.Dir(m), f.Name), report); err != nil {
			return fmt.Errorf("failed to download %s: %w", f.Name, err)
		}
		finished += f.Size
		report(0)
	}
	return nil
}

func (s Store) downloadFile(ctx context.Context, f File, target string, report func(int64)) error {
	if info, err := os.Stat(target); err == nil && info.Size() == f.Size {
		return nil
	}
	partial := target + ".partial"
	if err := s.fetch(ctx, f, partial, report); err != nil {
		return err
	}
	if err := verify(partial, f.SHA256); err != nil {
		// 内容错误时续传只会继续拼接错误数据，必须丢弃
		return errors.Join(err, os.Remove(partial))
	}
	if err := os.Rename(partial, target); err != nil {
		return fmt.Errorf("failed to install: %w", err)
	}
	return nil
}

// fetch 把剩余字节追加到 partial；服务器忽略 Range 时从头覆盖。
func (s Store) fetch(ctx context.Context, f File, partial string, report func(int64)) (err error) {
	var offset int64
	if info, statErr := os.Stat(partial); statErr == nil {
		offset = info.Size()
	}
	if offset >= f.Size {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.BaseURL+f.Path, nil)
	if err != nil {
		return fmt.Errorf("invalid download url: %w", err)
	}
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer func() { err = errors.Join(err, resp.Body.Close()) }()

	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	switch resp.StatusCode {
	case http.StatusPartialContent:
	case http.StatusOK:
		offset, flags = 0, os.O_CREATE|os.O_WRONLY|os.O_TRUNC
	default:
		return fmt.Errorf("unexpected status %s", resp.Status)
	}
	out, err := os.OpenFile(partial, flags, 0o600)
	if err != nil {
		return fmt.Errorf("failed to open partial file: %w", err)
	}
	defer func() { err = errors.Join(err, out.Close()) }()

	// 多读一个字节即可发现超长响应，避免异常源写满磁盘
	body := &counter{reader: io.LimitReader(resp.Body, f.Size-offset+1), done: offset, report: report}
	if _, err := io.Copy(out, body); err != nil {
		return fmt.Errorf("transfer interrupted: %w", err)
	}
	return nil
}

type counter struct {
	reader io.Reader
	done   int64
	report func(int64)
}

func (c *counter) Read(p []byte) (int, error) {
	n, err := c.reader.Read(p)
	c.done += int64(n)
	c.report(c.done)
	return n, err
}

func verify(path, want string) (err error) {
	in, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("failed to open for verification: %w", err)
	}
	defer func() { err = errors.Join(err, in.Close()) }()
	hash := sha256.New()
	if _, err := io.Copy(hash, in); err != nil {
		return fmt.Errorf("failed to hash: %w", err)
	}
	if got := hex.EncodeToString(hash.Sum(nil)); got != want {
		return fmt.Errorf("checksum mismatch: got %s", got)
	}
	return nil
}
