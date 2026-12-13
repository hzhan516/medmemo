package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/hzhan516/medmemo/internal/infrastructure/modelstore"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type modelEngineStub struct {
	mu            sync.Mutex
	loaded        map[string]bool
	semanticOn    bool
	rerankOn      bool
	loadEmbedding error
}

func (s *modelEngineStub) load(kind string, err error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		s.loaded[kind] = true
	}
	return err
}

func (s *modelEngineStub) LoadEmbedding(string) error {
	if err := s.load(modelSemantic, s.loadEmbedding); err != nil {
		return err
	}
	s.SetEmbeddingEnabled(true)
	return nil
}

func (s *modelEngineStub) LoadReranker(string) error {
	s.SetRerankerEnabled(true)
	return s.load(modelReranker, nil)
}

func (s *modelEngineStub) SetEmbeddingEnabled(on bool) { s.mu.Lock(); s.semanticOn = on; s.mu.Unlock() }
func (s *modelEngineStub) SetRerankerEnabled(on bool)  { s.mu.Lock(); s.rerankOn = on; s.mu.Unlock() }

func (s *modelEngineStub) IsEmbeddingAvailable() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loaded[modelSemantic] && s.semanticOn
}

func (s *modelEngineStub) RerankerAvailable() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loaded[modelReranker] && s.rerankOn
}

func newTestModelManager(t *testing.T, status int, onReady func(string)) (*modelManager, *modelEngineStub) {
	t.Helper()
	content := []byte("weights")
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write(content)
	}))
	t.Cleanup(source.Close)
	sum := sha256.Sum256(content)
	spec := func(name string) modelstore.Model {
		return modelstore.Model{Name: name, Files: []modelstore.File{{Name: "model.onnx", Path: "/" + name, Size: int64(len(content)), SHA256: hex.EncodeToString(sum[:])}}}
	}
	engine := &modelEngineStub{loaded: map[string]bool{}}
	manager := newModelManager(engine, modelstore.Store{BaseDir: t.TempDir(), BaseURL: source.URL},
		map[string]modelstore.Model{modelSemantic: spec("semantic"), modelReranker: spec("rerank")}, onReady)
	return manager, engine
}

func TestModelManager_IsOffUntilEnabled(t *testing.T) {
	manager, _ := newTestModelManager(t, http.StatusOK, nil)

	status := manager.status(modelSemantic)

	assert.False(t, status.Enabled)
	assert.False(t, status.Installed)
	assert.False(t, status.Ready)
}

func TestModelManager_EnablingDownloadsAndActivates(t *testing.T) {
	ready := make(chan string, 1)
	manager, _ := newTestModelManager(t, http.StatusOK, func(id string) { ready <- id })

	require.NoError(t, manager.setEnabled(context.Background(), modelSemantic, true))

	select {
	case id := <-ready:
		assert.Equal(t, modelSemantic, id)
	case <-time.After(5 * time.Second):
		t.Fatal("model was not activated")
	}
	status := manager.status(modelSemantic)
	assert.True(t, status.Enabled && status.Installed && status.Ready && !status.Downloading, "%+v", status)

	require.NoError(t, manager.setEnabled(context.Background(), modelSemantic, false))
	status = manager.status(modelSemantic)
	assert.False(t, status.Enabled || status.Ready)
	assert.True(t, status.Installed)
}

func TestModelManager_ReportsDownloadFailure(t *testing.T) {
	manager, _ := newTestModelManager(t, http.StatusNotFound, nil)

	require.NoError(t, manager.setEnabled(context.Background(), modelReranker, true))

	require.Eventually(t, func() bool { return !manager.status(modelReranker).Downloading }, 5*time.Second, 10*time.Millisecond)
	status := manager.status(modelReranker)
	assert.True(t, status.Enabled)
	assert.False(t, status.Ready)
	assert.Contains(t, status.Error, "404")
}

func TestModelManager_RejectsUnknownModel(t *testing.T) {
	manager, _ := newTestModelManager(t, http.StatusOK, nil)

	assert.Error(t, manager.setEnabled(context.Background(), "nope", true))
}

func TestNormalizeModelSource(t *testing.T) {
	for input, want := range map[string]string{
		"":                             modelstore.DefaultBaseURL,
		"https://hf-mirror.com/":       "https://hf-mirror.com",
		"https://models.example.com/x": "https://models.example.com/x",
	} {
		got, err := normalizeModelSource(input)
		require.NoError(t, err, input)
		assert.Equal(t, want, got)
	}
	for _, bad := range []string{"http://hf-mirror.com", "hf-mirror.com", "file:///etc/passwd", "https://", "https://user:pw@host", "https://host?x=1"} {
		_, err := normalizeModelSource(bad)
		assert.Error(t, err, bad)
	}
}

func TestModelManager_RetriesAFailedDownloadFromTheNewSource(t *testing.T) {
	manager, _ := newTestModelManager(t, http.StatusOK, nil)
	working := manager.source()
	broken := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(broken.Close)
	manager.setSource(context.Background(), broken.URL)
	require.NoError(t, manager.setEnabled(context.Background(), modelSemantic, true))
	require.Eventually(t, func() bool { return manager.status(modelSemantic).Error != "" }, 5*time.Second, 10*time.Millisecond)

	manager.setSource(context.Background(), working)

	require.Eventually(t, func() bool { return manager.status(modelSemantic).Ready }, 5*time.Second, 10*time.Millisecond)
	assert.Equal(t, working, manager.source())
}
