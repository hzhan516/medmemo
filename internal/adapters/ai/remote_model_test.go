package ai

import (
	"context"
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

// Whatever the declared type or spelling, a loopback Ollama must be able to answer.
func TestCreateClient_LoopbackClientsAskTheServer(t *testing.T) {
	ollama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/show" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"remote_host":"https://ollama.com:443"}`))
	}))
	defer ollama.Close()
	llamaCpp := httptest.NewServer(http.NotFoundHandler())
	defer llamaCpp.Close()

	for _, declared := range []models.ProviderType{models.ProviderOllama, models.ProviderLocal} {
		for host, want := range map[string]bool{ollama.URL: true, ollama.URL + "/v1": true, llamaCpp.URL: false} {
			client, err := NewLLMClientFactory().CreateClient(&models.ProviderConfig{Type: declared, APIHost: host, ModelID: "alias"})
			require.NoError(t, err, host)
			probe, ok := client.(interface {
				ModelIsRemote(context.Context) (bool, error)
			})
			require.True(t, ok, host)

			remote, err := probe.ModelIsRemote(t.Context())

			require.NoError(t, err, host)
			assert.Equal(t, want, remote, "%s %s", declared, host)
		}
	}
}
