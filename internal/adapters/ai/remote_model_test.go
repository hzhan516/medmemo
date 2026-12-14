package ai

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/pkg/models"
)

// An Ollama alias of a cloud model keeps no "cloud" suffix; only Ollama itself knows.
func TestLocalAdapter_ModelIsRemote(t *testing.T) {
	cases := map[string]struct {
		status int
		body   string
		remote bool
		fails  bool
	}{
		"cloud alias": {http.StatusOK, `{"remote_host":"https://ollama.com:443","remote_model":"big"}`, true, false},
		"local model": {http.StatusOK, `{"details":{}}`, false, false},
		"no answer":   {http.StatusNotFound, ``, false, true},
	}
	for name, c := range cases {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "/api/show", r.URL.Path, name)
			w.WriteHeader(c.status)
			_, _ = w.Write([]byte(c.body))
		}))

		remote, err := NewLocalAdapter(server.URL, "alias", 100, time.Second).ModelIsRemote(t.Context())

		server.Close()
		assert.Equal(t, c.remote, remote, name)
		require.Equal(t, c.fails, err != nil, name)
	}
}

// The real factory must hand out a client that can be asked, on every loopback spelling.
func TestCreateClient_LoopbackOllamaCanBeAsked(t *testing.T) {
	for _, host := range []string{"", "http://localhost:11434", "http://127.0.0.1:11434", "http://[::1]:11434", "http://127.0.0.1:9999/v1"} {
		client, err := NewLLMClientFactory().CreateClient(&models.ProviderConfig{Type: models.ProviderOllama, APIHost: host, ModelID: "alias"})
		require.NoError(t, err, host)

		local, ok := client.(*LocalAdapter)
		require.True(t, ok, host)
		assert.NotContains(t, local.Endpoint(), "/v1", host)
	}
}
