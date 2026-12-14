package modelstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func server(t *testing.T, content []byte, seenRange *string) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if seenRange != nil {
			*seenRange = r.Header.Get("Range")
		}
		http.ServeContent(w, r, "file", time.Time{}, bytes.NewReader(content))
	}))
	t.Cleanup(s.Close)
	return s
}

func model(content []byte) Model {
	sum := sha256.Sum256(content)
	return Model{Name: "demo", Files: []File{{Name: "model.onnx", Path: "/m", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(content))}}}
}

func TestDownload_InstallsVerifiedFilesAndReportsProgress(t *testing.T) {
	content := []byte("0123456789")
	dir, m := t.TempDir(), model(content)
	var done, total int64

	err := Store{BaseDir: dir, BaseURL: server(t, content, nil).URL}.Download(context.Background(), m,
		func(d, all int64) { done, total = d, all })
	if err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(filepath.Join(dir, "demo", "model.onnx"))
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("installed file = %q, %v", got, err)
	}
	if done != 10 || total != 10 {
		t.Fatalf("progress = %d/%d", done, total)
	}
	if !(Store{BaseDir: dir}).Installed(m) {
		t.Fatal("expected model to be installed")
	}
}

func TestDownload_ResumesAPartialFile(t *testing.T) {
	content := []byte("0123456789")
	dir, m := t.TempDir(), model(content)
	if err := os.MkdirAll(filepath.Join(dir, "demo"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "demo", "model.onnx.partial"), content[:4], 0o600); err != nil {
		t.Fatal(err)
	}
	var seenRange string

	err := Store{BaseDir: dir, BaseURL: server(t, content, &seenRange).URL}.Download(context.Background(), m, nil)
	if err != nil {
		t.Fatal(err)
	}

	if seenRange != "bytes=4-" {
		t.Fatalf("Range = %q", seenRange)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "demo", "model.onnx"))
	if !bytes.Equal(got, content) {
		t.Fatalf("installed file = %q", got)
	}
}

func TestDownload_RejectsContentThatFailsTheChecksum(t *testing.T) {
	dir, m := t.TempDir(), model([]byte("0123456789"))

	err := Store{BaseDir: dir, BaseURL: server(t, []byte("tampered!!"), nil).URL}.Download(context.Background(), m, nil)

	if err == nil {
		t.Fatal("expected a checksum error")
	}
	for _, name := range []string{"model.onnx", "model.onnx.partial"} {
		if _, statErr := os.Stat(filepath.Join(dir, "demo", name)); !os.IsNotExist(statErr) {
			t.Fatalf("%s must not remain: %v", name, statErr)
		}
	}
}
