package ai

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
