package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/hzhan516/medmemo/internal/application/usecase"
	"github.com/hzhan516/medmemo/internal/domain/entity"
	"github.com/hzhan516/medmemo/internal/domain/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubDisclaimerRepository 用于测试的免责声明 stub
type stubDisclaimerRepository struct {
	acceptance *entity.DisclaimerAcceptance
}

func (s *stubDisclaimerRepository) GetAcceptance(_ context.Context) (*entity.DisclaimerAcceptance, error) {
	return s.acceptance, nil
}
func (s *stubDisclaimerRepository) SaveAcceptance(_ context.Context, _ *entity.DisclaimerAcceptance) error {
	return nil
}

// stubAuditLogRepository 用于测试的审计日志 stub
type stubAuditLogRepository struct {
	logs []*entity.AuditLogEntry
}

func (s *stubAuditLogRepository) Save(_ context.Context, entry *entity.AuditLogEntry) error {
	s.logs = append(s.logs, entry)
	return nil
}
func (s *stubAuditLogRepository) ListByTarget(_ context.Context, targetType, targetID string, _ int) ([]*entity.AuditLogEntry, error) {
	var result []*entity.AuditLogEntry
	for _, log := range s.logs {
		if log.TargetType == targetType && log.TargetID == targetID {
			result = append(result, log)
		}
	}
	return result, nil
}

// stubFactRepository 用于 WailsApp 测试的简单 stub
type wailsStubFactRepo struct {
	facts       map[string]*entity.ExtractedFact
	pendingList []*entity.ExtractedFact
}

func (s *wailsStubFactRepo) Save(_ context.Context, _ *entity.ExtractedFact) error { return nil }
func (s *wailsStubFactRepo) GetByID(_ context.Context, factID string) (*entity.ExtractedFact, error) {
	f, ok := s.facts[factID]
	if !ok {
		return nil, entity.ErrFactNotFound
	}
	return f, nil
}
func (s *wailsStubFactRepo) FindByIDs(_ context.Context, factIDs []string) (map[string]*entity.ExtractedFact, error) {
	result := make(map[string]*entity.ExtractedFact, len(factIDs))
	for _, id := range factIDs {
		if f, ok := s.facts[id]; ok {
			result[id] = f
		}
	}
	return result, nil
}
func (s *wailsStubFactRepo) ListByStatus(_ context.Context, status entity.FactStatus, offset, limit int) ([]*entity.ExtractedFact, error) {
	var result []*entity.ExtractedFact
	for _, f := range s.facts {
		if f.Status == status {
			result = append(result, f)
		}
	}
	if offset >= len(result) {
		return nil, nil
	}
	end := offset + limit
	if end > len(result) {
		end = len(result)
	}
	return result[offset:end], nil
}
func (s *wailsStubFactRepo) ListPending(_ context.Context, offset, limit int) ([]*entity.ExtractedFact, error) {
	if offset >= len(s.pendingList) {
		return nil, nil
	}
	end := offset + limit
	if end > len(s.pendingList) {
		end = len(s.pendingList)
	}
	return s.pendingList[offset:end], nil
}
func (s *wailsStubFactRepo) UpdateStatus(_ context.Context, factID string, status entity.FactStatus) error {
	f, ok := s.facts[factID]
	if !ok {
		return entity.ErrFactNotFound
	}
	f.Status = status
	return nil
}
func (s *wailsStubFactRepo) Delete(_ context.Context, factID string) error {
	delete(s.facts, factID)
	return nil
}
func (s *wailsStubFactRepo) GetStats(_ context.Context) (total, approved, rejected, pending int64, err error) {
	return 0, 0, 0, 0, nil
}
func (s *wailsStubFactRepo) ListAllSubjects(_ context.Context) ([]string, error) {
	return nil, nil
}
func (s *wailsStubFactRepo) FindBySubject(_ context.Context, _ string) ([]*entity.ExtractedFact, error) {
	return nil, nil
}
func (s *wailsStubFactRepo) FindBySession(_ context.Context, _ string) ([]*entity.ExtractedFact, error) {
	return nil, nil
}
func (s *wailsStubFactRepo) SearchApproved(_ context.Context, query string, limit int) ([]*entity.ExtractedFact, error) {
	if limit <= 0 {
		limit = 20
	}
	query = strings.ToLower(strings.TrimSpace(query))
	var result []*entity.ExtractedFact
	for _, f := range s.facts {
		if f.Status != entity.FactStatusApproved {
			continue
		}
		if query == "" ||
			strings.Contains(strings.ToLower(f.Subject), query) ||
			strings.Contains(strings.ToLower(f.Predicate), query) ||
			strings.Contains(strings.ToLower(f.Object), query) {
			result = append(result, f)
		}
	}
	if limit > len(result) {
		limit = len(result)
	}
	return result[:limit], nil
}
func (s *wailsStubFactRepo) CountApprovedFactsNeedingEmbedding(_ context.Context, _ string) (int64, error) {
	var count int64
	for _, f := range s.facts {
		if f.Status == entity.FactStatusApproved {
			count++
		}
	}
	return count, nil
}
func (s *wailsStubFactRepo) ListApprovedFactsNeedingEmbedding(_ context.Context, _ string, _ time.Time, lastFactID string, limit int) ([]*entity.ExtractedFact, error) {
	var result []*entity.ExtractedFact
	var started bool
	if lastFactID == "" {
		started = true
	}
	for _, f := range s.facts {
		if !started {
			if f.FactID == lastFactID {
				started = true
			}
			continue
		}
		if f.Status == entity.FactStatusApproved {
			result = append(result, f)
			if len(result) >= limit {
				break
			}
		}
	}
	return result, nil
}
func (s *wailsStubFactRepo) FindApprovedByPredicates(_ context.Context, _ string, _ []string, _ int) ([]*entity.ExtractedFact, error) {
	return nil, nil
}
func (s *wailsStubFactRepo) FindLatestApprovedByPredicates(_ context.Context, subject string, predicates []string) (*entity.ExtractedFact, error) {
	var latest *entity.ExtractedFact
	for _, f := range s.facts {
		if f.Subject != subject || f.Status != entity.FactStatusApproved {
			continue
		}
		for _, p := range predicates {
			if f.Predicate == p {
				if latest == nil || f.CreatedAt.After(latest.CreatedAt) {
					latest = f
				}
				break
			}
		}
	}
	if latest == nil {
		return nil, entity.ErrFactNotFound
	}
	return latest, nil
}

var _ repository.FactRepository = (*wailsStubFactRepo)(nil)

func setupMemoryWailsApp() *WailsApp {
	now := time.Now().UTC()
	facts := map[string]*entity.ExtractedFact{
		"fact_1": {
			FactID: "fact_1", Subject: "用户", Predicate: "患有", Object: "高血压",
			Confidence: 0.9, Status: entity.FactStatusApproved, CreatedAt: now,
		},
		"fact_2": {
			FactID: "fact_2", Subject: "用户", Predicate: "服用", Object: "降压药",
			Confidence: 0.85, Status: entity.FactStatusApproved, CreatedAt: now,
		},
		"fact_3": {
			FactID: "fact_3", Subject: "用户", Predicate: "感觉", Object: "头晕",
			Confidence: 0.7, Status: entity.FactStatusPending, CreatedAt: now,
		},
	}
	pending := []*entity.ExtractedFact{facts["fact_3"]}

	app := &WailsApp{
		factRepo:       &wailsStubFactRepo{facts: facts, pendingList: pending},
		disclaimerRepo: &stubDisclaimerRepository{acceptance: &entity.DisclaimerAcceptance{Version: "1.0"}},
		auditLogRepo:   &stubAuditLogRepository{},
	}
	app.ctx = context.Background()
	return app
}

func TestWailsApp_RequireAuth_Authorized(t *testing.T) {
	app := setupMemoryWailsApp()
	err := app.requireAuth()
	require.NoError(t, err)
}

func TestWailsApp_RequireAuth_Unauthorized(t *testing.T) {
	app := &WailsApp{
		ctx:            context.Background(),
		disclaimerRepo: &stubDisclaimerRepository{acceptance: nil},
	}
	err := app.requireAuth()
	assert.ErrorIs(t, err, entity.ErrUnauthorized)
}

func TestWailsApp_RequireAuth_NilRepo(t *testing.T) {
	app := &WailsApp{
		ctx:            context.Background(),
		disclaimerRepo: nil,
	}
	err := app.requireAuth()
	assert.ErrorIs(t, err, entity.ErrUnauthorized)
}

func TestWailsApp_GetMemories_Unauthorized(t *testing.T) {
	app := &WailsApp{
		ctx:            context.Background(),
		factRepo:       &wailsStubFactRepo{},
		disclaimerRepo: &stubDisclaimerRepository{acceptance: nil},
	}
	_, err := app.GetMemories(10, 0)
	assert.ErrorIs(t, err, entity.ErrUnauthorized)
}

func TestWailsApp_GetMemories(t *testing.T) {
	app := setupMemoryWailsApp()
	memories, err := app.GetMemories(10, 0)
	require.NoError(t, err)
	require.Len(t, memories, 3, "the all tab must include pending records")
	assert.Equal(t, "用户", memories[0].Subject)
}

func TestWailsApp_GetMemories_Pagination(t *testing.T) {
	app := setupMemoryWailsApp()
	memories, err := app.GetMemories(1, 0)
	require.NoError(t, err)
	require.Len(t, memories, 1)

	memories, err = app.GetMemories(1, 1)
	require.NoError(t, err)
	require.Len(t, memories, 1)

	memories, err = app.GetMemories(2, 2)
	require.NoError(t, err)
	require.Len(t, memories, 1)

	memories, err = app.GetMemories(1, 3)
	require.NoError(t, err)
	require.Len(t, memories, 0)
}

func TestWailsApp_GetMemoryByID(t *testing.T) {
	app := setupMemoryWailsApp()
	mem, err := app.GetMemoryByID("fact_1")
	require.NoError(t, err)
	assert.Equal(t, "用户", mem.Subject)
	assert.Equal(t, "患有", mem.Predicate)
	assert.Equal(t, "高血压", mem.Object)

	_, err = app.GetMemoryByID("nonexistent")
	assert.Error(t, err)
}

func TestWailsApp_DeleteMemory(t *testing.T) {
	app := setupMemoryWailsApp()
	err := app.DeleteMemory("fact_1")
	require.NoError(t, err)

	_, err = app.GetMemoryByID("fact_1")
	assert.Error(t, err)
}

func TestWailsApp_SearchMemories(t *testing.T) {
	app := setupMemoryWailsApp()
	results, err := app.SearchMemories("高血压")
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, "高血压", results[0].Object)

	results, err = app.SearchMemories("用药")
	require.NoError(t, err)
	assert.Len(t, results, 0)
}

func TestWailsApp_GetPendingReviews(t *testing.T) {
	app := setupMemoryWailsApp()
	pending, err := app.GetPendingReviews(10, 0)
	require.NoError(t, err)
	require.Len(t, pending, 1)
	assert.Equal(t, "头晕", pending[0].Object)
}

func TestWailsApp_ApproveFact(t *testing.T) {
	app := setupMemoryWailsApp()
	err := app.ApproveFact("fact_3")
	require.NoError(t, err)

	mem, err := app.GetMemoryByID("fact_3")
	require.NoError(t, err)
	assert.Equal(t, string(entity.FactStatusApproved), mem.Status)
}

func TestWailsApp_RejectFact(t *testing.T) {
	app := setupMemoryWailsApp()
	err := app.RejectFact("fact_3")
	require.NoError(t, err)

	mem, err := app.GetMemoryByID("fact_3")
	require.NoError(t, err)
	assert.Equal(t, string(entity.FactStatusRejected), mem.Status)
}

func TestWailsApp_ApproveFact_NotFound(t *testing.T) {
	app := setupMemoryWailsApp()
	err := app.ApproveFact("nonexistent")
	assert.Error(t, err)
}

func TestMaskSensitiveText_Long(t *testing.T) {
	assert.Equal(t, "138****8000", maskSensitiveText("13800138000"))
}

func TestMaskSensitiveText_Short(t *testing.T) {
	assert.Equal(t, "****", maskSensitiveText("高血压"))
}

func TestFactToMemoryItem_SensitiveMasksDisplay(t *testing.T) {
	f := &entity.ExtractedFact{
		FactID:      "fact_sensitive",
		Subject:     "用户",
		Predicate:   "电话是",
		Object:      "13800138000",
		Confidence:  0.9,
		Status:      entity.FactStatusApproved,
		IsSensitive: true,
		CreatedAt:   time.Now().UTC(),
	}
	item := factToMemoryItem(f)
	assert.Equal(t, "****", item.Subject)
	assert.Equal(t, "****", item.Predicate)
	assert.Equal(t, "138****8000", item.Object)
	assert.True(t, item.IsSensitive)
}

func TestFactToMemoryItem_NonSensitiveUnchanged(t *testing.T) {
	f := &entity.ExtractedFact{
		FactID:      "fact_normal",
		Subject:     "用户",
		Predicate:   "患有",
		Object:      "偏头痛",
		Confidence:  0.9,
		Status:      entity.FactStatusApproved,
		IsSensitive: false,
		CreatedAt:   time.Now().UTC(),
	}
	item := factToMemoryItem(f)
	assert.Equal(t, "用户", item.Subject)
	assert.Equal(t, "患有", item.Predicate)
	assert.Equal(t, "偏头痛", item.Object)
	assert.False(t, item.IsSensitive)
}

// ========== Capture stubs for embedding verification ==========

type captureEmbeddingService struct {
	lastText string
}

func (s *captureEmbeddingService) Embed(_ context.Context, texts []string) ([][]float32, error) {
	if len(texts) > 0 {
		s.lastText = texts[0]
	}
	return [][]float32{make([]float32, entity.EmbeddingDimension)}, nil
}

func (s *captureEmbeddingService) EmbedSingle(_ context.Context, text string) ([]float32, error) {
	s.lastText = text
	return make([]float32, entity.EmbeddingDimension), nil
}
func (s *captureEmbeddingService) ModelVersion() string { return "test-version" }
func (s *captureEmbeddingService) IsAvailable() bool    { return true }

type captureEmbeddingRepository struct {
	existing map[string]*entity.SemanticEmbedding
}

func (s *captureEmbeddingRepository) Save(_ context.Context, _ *entity.SemanticEmbedding) error {
	return nil
}
func (s *captureEmbeddingRepository) GetByFactID(_ context.Context, factID string) (*entity.SemanticEmbedding, error) {
	if e, ok := s.existing[factID]; ok {
		return e, nil
	}
	return nil, entity.ErrFactNotFound
}
func (s *captureEmbeddingRepository) DeleteByFactID(_ context.Context, _ string) error {
	return nil
}
func (s *captureEmbeddingRepository) SearchSimilar(_ context.Context, _ []float32, _ int) ([]*entity.ScoredEmbedding, error) {
	return nil, nil
}
func (s *captureEmbeddingRepository) SearchSimilarFiltered(_ context.Context, _ []float32, _ int, _ string) ([]*entity.ScoredEmbedding, error) {
	return nil, nil
}
func (s *captureEmbeddingRepository) CountByVersionNot(_ context.Context, _ string) (int64, error) {
	return 0, nil
}
func (s *captureEmbeddingRepository) UpdateEmbedding(_ context.Context, _ *entity.SemanticEmbedding) error {
	return nil
}

var _ repository.EmbeddingRepository = (*captureEmbeddingRepository)(nil)

// ========== Embedding input capture tests ==========

func TestWailsApp_ApproveFact_EmbedsEnhancedRetrievalText(t *testing.T) {
	now := time.Now().UTC()
	facts := map[string]*entity.ExtractedFact{
		"fact_weight": {
			FactID: "fact_weight", Subject: "用户", Predicate: "体重是", Object: "110公斤",
			Confidence: 0.9, Status: entity.FactStatusPending, CreatedAt: now,
		},
	}

	embSvc := &captureEmbeddingService{}
	app := &WailsApp{
		factRepo:       &wailsStubFactRepo{facts: facts},
		embeddingSvc:   embSvc,
		embeddingRepo:  &captureEmbeddingRepository{},
		disclaimerRepo: &stubDisclaimerRepository{acceptance: &entity.DisclaimerAcceptance{Version: "1.0"}},
		auditLogRepo:   &stubAuditLogRepository{},
	}
	app.ctx = context.Background()

	err := app.ApproveFact("fact_weight")
	require.NoError(t, err)
	assert.Contains(t, embSvc.lastText, "相关问法")
	assert.Contains(t, embSvc.lastText, "多少斤")
	assert.Contains(t, embSvc.lastText, "多重")
}

func TestWailsApp_RunMigration_UsesEnhancedRetrievalTextForMissing(t *testing.T) {
	now := time.Now().UTC()
	facts := map[string]*entity.ExtractedFact{
		"fact_weight": {
			FactID: "fact_weight", Subject: "用户", Predicate: "体重是", Object: "110公斤",
			Confidence: 0.9, Status: entity.FactStatusApproved, CreatedAt: now,
		},
	}

	embSvc := &captureEmbeddingService{}
	embedRepo := &captureEmbeddingRepository{}
	state := usecase.NewMigrationState()
	migrator := usecase.NewEmbeddingMigrator(
		&wailsStubFactRepo{facts: facts},
		embedRepo,
		embSvc,
		state,
	)

	app := &WailsApp{
		factRepo:       &wailsStubFactRepo{facts: facts},
		embeddingSvc:   embSvc,
		embeddingRepo:  embedRepo,
		migrator:       migrator,
		migrationState: state,
		onnxReady:      make(chan struct{}),
		disclaimerRepo: &stubDisclaimerRepository{acceptance: &entity.DisclaimerAcceptance{Version: "1.0"}},
	}
	app.ctx = context.Background()
	close(app.onnxReady)

	app.runEmbeddingMigration()
	assert.Contains(t, embSvc.lastText, "相关问法")
	assert.Contains(t, embSvc.lastText, "多少斤")
	assert.Contains(t, embSvc.lastText, "多重")
	assert.True(t, state.IsComplete())
}

// TestWailsApp_RunMigration_SkipsExistingEmbedding 已在 embedding_migration_test.go 中覆盖。
// WailsApp 层仅验证事件发射与 ONNX ready 协调，无需重复测试 migrator 内部跳过逻辑。
