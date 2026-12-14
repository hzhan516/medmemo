//go:build e2e

package e2e

import (
	"context"

	"github.com/hzhan516/medmemo/internal/application/port"
	"github.com/hzhan516/medmemo/internal/application/usecase"
	"github.com/hzhan516/medmemo/pkg/models"
)

// passthroughDeidentifier 供不关心脱敏的用例使用：云端发送缺少脱敏器会被拦截
type passthroughDeidentifier struct{}

func (passthroughDeidentifier) Execute(_ context.Context, raw string, _ models.DesensitizationLevel) (models.DeidentifyResult, error) {
	return models.DeidentifyResult{SafeText: raw}, nil
}

// newTestChatOrchestrator 创建用于 E2E 测试的 ChatOrchestrator，屏蔽 Deps 结构体细节。
func newTestChatOrchestrator(client port.LLMClient, checker usecase.ComplianceChecker, deid usecase.Deidentifier) *usecase.ChatOrchestrator {
	if deid == nil {
		deid = passthroughDeidentifier{}
	}
	return usecase.NewChatOrchestrator(usecase.ChatOrchestratorDeps{
		LLMFactory:           &mockLLMClientFactory{client: client},
		ProviderStore:        newMockProviderStore(),
		MemoryRepo:           &mockMemoryRepository{},
		Detector:             &mockSensitiveDetector{},
		Compliance:           checker,
		DeidPipeline:         deid,
		MemoryRetriever:      &mockMemoryQuerier{},
		ConfidenceAggregator: usecase.NewConfidenceAggregator(),
		FactRepo:             &mockFactRepository{},
		IntentResolver:       usecase.NewIntentResolver(usecase.NewQueryExpansionService()),
		LocalAnswer:          usecase.NewLocalAnswerService(usecase.NewLocalAnswerConfig()),
	})
}
