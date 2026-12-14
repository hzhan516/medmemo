//go:build benchmark

package benchmark

import (
	"context"
	"fmt"
	legacyrand "math/rand"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hzhan516/medmemo/internal/infrastructure/secret"

	"github.com/stretchr/testify/require"

	"github.com/hzhan516/medmemo/internal/adapters/repository"
	"github.com/hzhan516/medmemo/internal/application/usecase"
	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/internal/infrastructure/database"
)

const (
	knowledgeDocumentCount = 10000
	keywordSearchTarget    = 30 * time.Millisecond
	booleanSearchTarget    = 50 * time.Millisecond // 发布门槛 G03
	indexUpdateTarget      = 5 * time.Second
	knowledgeSearchRounds  = 10
)

type benchmarkKeys map[string][]byte

func (k benchmarkKeys) Get(key string) ([]byte, error) {
	if value, ok := k[key]; ok {
		return value, nil
	}
	return nil, secret.ErrNotFound
}
func (k benchmarkKeys) Set(key string, value []byte) error { k[key] = value; return nil }
func (k benchmarkKeys) Delete(key string) error            { delete(k, key); return nil }

const (
	vocabularySize = 3000
	wordsPerNote   = 120 // 约 300 个汉字
	// 健康词汇从高频段起按固定间隔排布：最常见的词约半数文档含有，靠后的不到百分之几。
	firstHealthRank = 10
	healthRankStep  = 12
)

var healthTerms = []string{
	"血压", "血糖", "血脂", "睡眠", "失眠", "头痛", "发热", "咳嗽", "感冒", "扭伤", "过敏", "皮疹", "腹泻", "便秘", "胃痛", "胸闷",
	"心率", "体重", "饮食", "食盐", "运动", "饮水", "休息", "复查", "测量", "记录", "就医", "症状", "持续", "加重", "缓解", "预防",
	"老人", "儿童", "孕期", "术后", "慢性", "急性", "夜间", "晨起", "餐后", "空腹", "久坐", "视疲劳", "颈椎", "腰背", "中暑", "烫伤",
}

// benchmarkVocabulary 按词频名次排列：用常见汉字组出填充词，再插入健康词汇。
func benchmarkVocabulary(r *rand.Rand) []string {
	const firstHan, hanRange = 0x4E00, 2000
	words := make([]string, vocabularySize)
	for i := range words {
		words[i] = string([]rune{rune(firstHan + r.IntN(hanRange)), rune(firstHan + r.IntN(hanRange))})
	}
	for i, term := range healthTerms {
		words[firstHealthRank+i*healthRankStep] = term
	}
	return words
}

// benchmarkNote 按 Zipf 分布取词，让词频呈现真实语料的长尾形状。
func benchmarkNote(words []string, frequency *legacyrand.Zipf, r *rand.Rand) string {
	var text strings.Builder
	for i := range wordsPerNote {
		text.WriteString(words[frequency.Uint64()])
		if i%(4+r.IntN(4)) == 0 {
			text.WriteString("，")
		}
	}
	return text.String()
}

func seedKnowledge(t *testing.T) *repository.KnowledgeRepoSQLite {
	t.Helper()
	connector, err := database.NewSQLCipherConnector(t.TempDir(), benchmarkKeys{})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, connector.Close()) })
	require.NoError(t, connector.Migrate(context.Background()))
	repo := repository.NewKnowledgeRepoSQLite(connector)

	tokenizer := usecase.NewKnowledgeTokenizer()
	random := rand.New(rand.NewPCG(1, 2))
	words := benchmarkVocabulary(random)
	frequency := legacyrand.NewZipf(legacyrand.New(legacyrand.NewSource(1)), 1.07, 1, vocabularySize-1)
	documents := make([]entity.ArchivedDocument, 0, knowledgeDocumentCount)
	index := make([]entity.ChunkIndexEntry, 0, knowledgeDocumentCount)
	for i := range knowledgeDocumentCount {
		documentID, chunkID := fmt.Sprintf("doc-%d", i), fmt.Sprintf("chunk-%d", i)
		content := benchmarkNote(words, frequency, random)
		documents = append(documents, entity.ArchivedDocument{
			Document: entity.KnowledgeDocument{DocumentID: documentID, Title: documentID, SourceType: "markdown", Language: "zh", Checksum: documentID},
			Chunks:   []entity.ArchivedChunk{{ChunkID: chunkID, Content: content, TokenCount: 150 + random.IntN(100)}},
		})
		index = append(index, entity.ChunkIndexEntry{ChunkID: chunkID, DocumentID: documentID, Terms: tokenizer.Tokenize(content)})
	}
	require.NoError(t, repo.ReplaceArchive(context.Background(), documents, index))
	return repo
}

func percentile95(samples []time.Duration) time.Duration {
	slices.Sort(samples)
	return samples[len(samples)*95/100]
}

// 070.1：1 万篇文档下关键词检索 P95 < 30ms。
func TestKnowledgeKeywordSearchLatency(t *testing.T) {
	repo := seedKnowledge(t)
	search := usecase.NewKnowledgeSearchService(repo, usecase.NewKnowledgeTokenizer(), nil, nil, usecase.DefaultRetrievalWeights())
	queries := []string{"血压", "血糖偏高饮食", "晚上失眠怎么办", "老人夜间胸闷", "儿童发热咳嗽", "术后复查记录", "脚扭伤", "皮疹过敏", "久坐腰背痛", "餐后血糖测量"}

	var keyword, boolean []time.Duration
	for range knowledgeSearchRounds {
		for _, query := range queries {
			start := time.Now()
			found, err := search.SearchKeyword(context.Background(), query, 5)
			keyword = append(keyword, time.Since(start))
			require.NoError(t, err)
			require.NotEmpty(t, found, query)
		}
		for _, query := range []string{"血压 AND 食盐", "失眠 OR 头痛", "血糖 NOT 运动", `"血压血糖"`} {
			start := time.Now()
			_, err := search.SearchExpression(context.Background(), query, 20)
			boolean = append(boolean, time.Since(start))
			require.NoError(t, err)
		}
	}

	t.Logf("keyword P95 %s, boolean P95 %s", percentile95(keyword), percentile95(boolean))
	require.Less(t, percentile95(keyword), keywordSearchTarget, "keyword search")
	require.Less(t, percentile95(boolean), booleanSearchTarget, "boolean search")
}

// 070.5：在 1 万篇的知识库中新增文档后 5 秒内可以搜到。
func TestKnowledgeIndexUpdateLatency(t *testing.T) {
	repo := seedKnowledge(t)
	tokenizer := usecase.NewKnowledgeTokenizer()
	importer := usecase.NewKnowledgeImporter(repo, usecase.NewKnowledgeChunker(512, 128), tokenizer, nil)
	search := usecase.NewKnowledgeSearchService(repo, tokenizer, nil, nil, usecase.DefaultRetrievalWeights())
	note := "# 新增资料\n\n" + strings.Repeat("独特标记词出现在这篇新文档里，血压需要定期测量。", 40)

	start := time.Now()
	_, err := importer.ImportFile(context.Background(), "new.md", []byte(note), false)
	require.NoError(t, err)
	found, err := search.SearchKeyword(context.Background(), "独特标记词", 5)
	elapsed := time.Since(start)

	require.NoError(t, err)
	require.NotEmpty(t, found)
	t.Logf("import to searchable: %s", elapsed)
	require.Less(t, elapsed, indexUpdateTarget)
}
