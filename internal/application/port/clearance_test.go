package port

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hzhan516/medmemo/pkg/models"
)

func TestVerifyClearance(t *testing.T) {
	const remote = "https://api.example.com"
	msgs := []models.Message{{Role: models.RoleUser, Content: "screened"}}
	tampered := []models.Message{{Role: models.RoleUser, Content: "raw"}}
	cleared := WithClearance(context.Background(), NewClearance(remote, msgs, false, nil))

	assert.NoError(t, VerifyClearance(cleared, remote, msgs, 0))
	assert.NoError(t, VerifyClearance(cleared, remote, msgs, 2), "retries are allowed for checked content")
	assert.ErrorIs(t, VerifyClearance(context.Background(), remote, msgs, 0), ErrNotCleared)
	assert.ErrorIs(t, VerifyClearance(cleared, remote, tampered, 0), ErrNotCleared)
	assert.ErrorIs(t, VerifyClearance(cleared, "https://other.example.com", msgs, 0), ErrNotCleared)

	once := WithClearance(context.Background(), NewClearance(remote, msgs, true, nil))
	assert.ErrorIs(t, VerifyClearance(once, remote, msgs, 1), ErrNotCleared, "an approval covers one request")

	stale := errors.New("provider changed")
	rechecked := WithClearance(context.Background(), NewClearance(remote, msgs, false,
		func(context.Context) error { return stale }))
	assert.ErrorIs(t, VerifyClearance(rechecked, remote, msgs, 0), stale)

	assert.NoError(t, VerifyClearance(context.Background(), "http://127.0.0.1:11434", msgs, 0))
}

func TestIsLoopbackEndpoint(t *testing.T) {
	for _, local := range []string{"http://localhost:11434", "http://127.0.0.1", "http://127.0.0.2:8080/v1", "http://[::1]:1"} {
		assert.True(t, IsLoopbackEndpoint(local), local)
	}
	for _, remote := range []string{"", "localhost", "https://localhost.example.com", "http://192.168.1.4:11434", "http://127.0.0.1.nip.io", "http://0.0.0.0:11434"} {
		assert.False(t, IsLoopbackEndpoint(remote), remote)
	}
}

// A forwarding proxy or a cloud model may sit on loopback: a clearance is still binding.
func TestVerifyClearance_HoldsOnLoopbackToo(t *testing.T) {
	const local = "http://127.0.0.1:4000"
	sent := []models.Message{{Role: models.RoleUser, Content: "a"}}
	held := WithClearance(context.Background(), NewClearance(local, sent, true, nil))

	assert.NoError(t, VerifyClearance(held, local, sent, 0))
	assert.ErrorIs(t, VerifyClearance(held, local, sent, 1), ErrNotCleared)
	assert.ErrorIs(t, VerifyClearance(held, local, []models.Message{{Role: models.RoleUser, Content: "b"}}, 0), ErrNotCleared)
}
