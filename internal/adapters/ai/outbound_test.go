package ai

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/application/port"
	"github.com/hzhan516/medmemo/pkg/models"
)

// remoteCapture 优先监听非回环地址（验收沙箱提供 192.0.2.10），这样传输层闸门才会生效
func remoteCapture(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	listener, err := net.Listen("tcp", "192.0.2.10:0")
	if err != nil {
		t.Skip("no non-loopback capture address on this host")
	}
	server := httptest.NewUnstartedServer(handler)
	require.NoError(t, server.Listener.Close())
	server.Listener = listener
	server.Start()
	t.Cleanup(server.Close)
	return server
}

func TestAdapters_RefuseUnclearedRemoteContent(t *testing.T) {
	var requests atomic.Int32
	server := remoteCapture(t, func(http.ResponseWriter, *http.Request) { requests.Add(1) })
	msgs := []models.Message{{Role: models.RoleUser, Content: "synthetic"}}
	clients := map[string]port.LLMClient{
		"openai": NewOpenAIAdapter("", server.URL, "m", 0, 0),
		"ollama": NewLocalAdapter(server.URL, "m", 0, 0),
	}
	for name, client := range clients {
		_, err := client.Chat(context.Background(), msgs)
		assert.ErrorIs(t, err, port.ErrNotCleared, name)
		_, err = client.StreamChat(context.Background(), msgs, func(string) {})
		assert.ErrorIs(t, err, port.ErrNotCleared, name)
	}
	assert.Zero(t, requests.Load())
}

func TestOpenAIAdapter_DoesNotFollowRedirects(t *testing.T) {
	var followed atomic.Int32
	target := remoteCapture(t, func(http.ResponseWriter, *http.Request) { followed.Add(1) })
	var first atomic.Int32
	server := remoteCapture(t, func(w http.ResponseWriter, r *http.Request) {
		first.Add(1)
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	})
	msgs := []models.Message{{Role: models.RoleUser, Content: "synthetic"}}
	ctx := port.WithClearance(context.Background(), port.NewClearance(server.URL, msgs, false, nil))

	_, err := NewOpenAIAdapter("", server.URL, "m", 0, 0).Chat(ctx, msgs)

	assert.Error(t, err)
	assert.Equal(t, int32(1), first.Load(), "the checked request reaches its destination")
	assert.Zero(t, followed.Load())
}

func TestClientFactory_EmptyHostKeepsDeclaredLocalType(t *testing.T) {
	client, err := NewLLMClientFactory().CreateClient(&models.ProviderConfig{Type: models.ProviderOllama})
	require.NoError(t, err)
	local, ok := client.(*LocalAdapter)
	require.True(t, ok, "an Ollama provider without a host must not go to a cloud endpoint")
	assert.Equal(t, "http://localhost:11434", local.Endpoint())
}
