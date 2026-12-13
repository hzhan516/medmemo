//go:build benchmark

package benchmark

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/adapters/repository"
	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/internal/infrastructure/database"
	"github.com/hzhan516/medmemo/pkg/models"
)

const corpus = 10_000

type mapStore map[string][]byte

func (s mapStore) Get(k string) ([]byte, error) {
	if v, ok := s[k]; ok {
		return v, nil
	}
	return nil, os.ErrNotExist
}
func (s mapStore) Set(k string, v []byte) error { s[k] = v; return nil }
func (s mapStore) Delete(k string) error        { delete(s, k); return nil }

// p95 返回第 95 百分位耗时。
func p95(t *testing.T, runs int, op func(i int)) time.Duration {
	t.Helper()
	samples := make([]time.Duration, runs)
	for i := range samples {
		start := time.Now()
		op(i)
		samples[i] = time.Since(start)
	}
	slices.Sort(samples)
	return samples[runs*95/100]
}

func unitVector(seed int) []float32 {
	v := make([]float32, entity.EmbeddingDimension)
	v[seed%len(v)] = 1
	v[(seed*7+1)%len(v)] = 0.5
	return v
}

// 台账性能项 052.3、056.3、056.5、066.5、067.4 的实测，使用与发布版一致的加密库。
func TestStorageTargets(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	conn, err := database.NewSQLCipherConnector(dir, mapStore{})
	require.NoError(t, err)
	defer func() { require.NoError(t, conn.Close()) }()
	require.NoError(t, conn.Migrate(ctx))

	messages := repository.NewMessageRepoSQLite(conn)
	conversations := repository.NewConversationRepoSQLite(conn)
	facts := repository.NewFactRepoSQLite(conn)
	embeddings := repository.NewEmbeddingRepoSQLite(conn)
	accuracy := repository.NewAccuracyRepoSQLite(conn)
	now := time.Now()

	saveConversation := func(id string) {
		require.NoError(t, conversations.Save(ctx, &entity.Conversation{ID: models.ConversationID(id), Title: id, CreatedAt: now, UpdatedAt: now}))
	}
	saveMessage := func(conv string, i int) error {
		return messages.Save(ctx, models.ConversationID(conv), &entity.Message{
			ID: fmt.Sprintf("%s-%d", conv, i), Role: models.RoleUser, Content: "合成消息内容", Timestamp: time.Now(),
		})
	}

	saveConversation("latency")
	t.Logf("052.3 message write p95: %v (target < 10ms)", p95(t, 1000, func(i int) {
		require.NoError(t, saveMessage("latency", i))
	}))
	t.Logf("052.2 last-50 page p95: %v", p95(t, 200, func(int) {
		page, _, err := messages.ListByConversation(ctx, "latency", "", 50)
		require.NoError(t, err)
		require.Len(t, page, 50)
	}))

	dbPath := filepath.Join(dir, "medmemo.db")
	before, err := os.Stat(dbPath)
	require.NoError(t, err)
	start := time.Now()
	for i := range corpus {
		id := fmt.Sprintf("f%d", i)
		require.NoError(t, facts.Save(ctx, &entity.ExtractedFact{
			FactID: id, Subject: "用户", Predicate: "记录", Object: id, Confidence: 0.9,
			Status: entity.FactStatusApproved, CreatedAt: now,
		}))
		require.NoError(t, embeddings.Save(ctx, entity.NewSemanticEmbedding(id, unitVector(i), models.CurrentEmbeddingVersion)))
	}
	elapsed := time.Since(start)
	after, err := os.Stat(dbPath)
	require.NoError(t, err)
	t.Logf("056.3 fact+vector inserts: %.0f/s (target >= 100/s)", corpus/elapsed.Seconds())
	t.Logf("056.5 growth for %d facts+vectors: %.1f MB (target about 40 MB)", corpus, float64(after.Size()-before.Size())/1e6)
	t.Logf("056.2 top-10 search over %d p95: %v", corpus, p95(t, 100, func(i int) {
		got, err := embeddings.SearchSimilar(ctx, unitVector(i), 10)
		require.NoError(t, err)
		require.Len(t, got, 10)
	}))

	for i := range 500 {
		require.NoError(t, accuracy.RecordFeedback(ctx, fmt.Sprintf("m%d", i), "general", "helpful"))
	}
	t.Logf("066.5 accuracy stats query p95: %v (target < 10ms)", p95(t, 1000, func(int) {
		_, _, err := accuracy.GetAccuracy(ctx, "general")
		require.NoError(t, err)
	}))

	var wg sync.WaitGroup
	failures := make(chan error, 10*50*2)
	for s := range 10 {
		conv := fmt.Sprintf("session%d", s)
		saveConversation(conv)
		wg.Go(func() {
			for i := range 50 {
				if err := saveMessage(conv, i); err != nil {
					failures <- err
				}
				if _, _, err := messages.ListByConversation(ctx, models.ConversationID(conv), "", 20); err != nil {
					failures <- err
				}
			}
		})
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Errorf("067.4 concurrent session error: %v", err)
	}
	t.Log("067.4 10 sessions x 50 write+read finished")
}
