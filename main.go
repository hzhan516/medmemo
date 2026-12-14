// Package main 是 MedMemo 应用入口。
// 仅负责依赖组装与生命周期管理，不包含业务逻辑。
package main

import (
	"cmp"
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"syscall"
	"time"

	"github.com/hzhan516/medmemo/internal/adapters/ai"
	"github.com/hzhan516/medmemo/internal/application/pipeline"
	"github.com/hzhan516/medmemo/internal/application/port"
	"github.com/hzhan516/medmemo/internal/application/usecase"
	"github.com/hzhan516/medmemo/internal/infrastructure/config"
	"github.com/hzhan516/medmemo/internal/infrastructure/database"
	"github.com/hzhan516/medmemo/internal/infrastructure/modelstore"
	"github.com/hzhan516/medmemo/internal/infrastructure/onnx"
	"github.com/hzhan516/medmemo/internal/infrastructure/secret"
	"github.com/hzhan516/medmemo/pkg/models"
	"github.com/hzhan516/medmemo/pkg/resourcepath"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
)

//go:embed all:web/dist
var assets embed.FS

//go:embed wails.json
var wailsConfig embed.FS

// version 由构建时通过 -ldflags -X main.version={{.Version}} 注入。
var version = "dev"

func init() {
	if version != "dev" {
		return
	}
	data, err := wailsConfig.ReadFile("wails.json")
	if err != nil {
		return
	}
	var cfg struct {
		Info struct {
			ProductVersion string `json:"productVersion"`
		} `json:"info"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return
	}
	v := strings.TrimSpace(cfg.Info.ProductVersion)
	if v != "" {
		version = "v" + v
	}
}

// buildTime 由构建时通过 -ldflags -X main.buildTime={{.Date}} 注入。
var buildTime = ""

// useAppWindowControls 决定是否启用应用级窗口按钮（frameless 模式）。
// 当前 MVP 仅 Linux 启用，macOS/Windows 使用系统原生窗口控制。
func useAppWindowControls() bool {
	return goruntime.GOOS == "linux"
}

func main() {
	// 监听优雅关闭信号
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-sigCh
		fmt.Println("\nreceived shutdown signal, gracefully stopping...")
		cancel()
	}()

	_ = ctx // 供后续 graceful shutdown 使用，当前由 cleanup 回调处理资源释放

	if err := run(); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "failed to start: %v\n", err)
		os.Exit(1)
	}
}

// run 决定打开正常界面还是离线恢复界面。
func run() error {
	// 离线恢复入口必须早于会打开并迁移数据库的正常初始化
	recovery, release, err := prepareRecovery()
	if err != nil {
		return err
	}
	// release 在启动失败时会换成独占锁
	defer func() { _ = release() }()

	if recovery.pending {
		runWindow(recovery, recovery.startup)
		return nil
	}

	// 初始化应用（通过 Wire 生成的 InitializeApp）
	app, cleanup, err := InitializeApp()
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "failed to initialize app: %v\n", err)
		if release, err = recovery.enterStartupRecovery(release, err); err != nil {
			release = func() error { return nil }
			return fmt.Errorf("failed to open recovery: %w", err)
		}
		runWindow(recovery, recovery.startup)
		return nil
	}
	defer cleanup()

	fmt.Printf("MedMemo %s starting...\n", version)
	runWindow(app.wailsApp, app.wailsApp.Startup)
	return nil
}

// runWindow 启动桌面窗口，bound 是暴露给前端的唯一对象。
func runWindow(bound any, onStartup func(context.Context)) {

	// 平台策略：Linux 启用应用级窗口按钮（frameless）
	appWindowControls := useAppWindowControls()

	// 启动 Wails 桌面应用
	err := wails.Run(&options.App{
		Title:     "MedMemo",
		Width:     1280,
		Height:    800,
		MinWidth:  800,
		MinHeight: 600,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour: &options.RGBA{R: 255, G: 255, B: 255, A: 1},
		Frameless:        appWindowControls,
		CSSDragProperty:  "--wails-draggable",
		CSSDragValue:     "drag",
		OnStartup:        onStartup,
		Bind: []interface{}{
			bound,
		},
	})
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "app run error: %v\n", err)
		return
	}
}

// App 应用顶层封装，供 Wire 注入后返回。
type App struct {
	wailsApp *WailsApp
}

// NewEngineConfig 从 AppConfig 构造 ONNX Engine 配置，供 Wire 注入使用。
// 语义检索与重排模型由用户按需启用，启动后在后台加载。
func NewEngineConfig(cfg *models.AppConfig) onnx.EngineConfig {
	return onnx.EngineConfig{
		ResourceDir: resourcepath.Dir(),
		ModelPath:   resourcepath.Resolve(cfg.ModelDir),
	}
}

// newOptionalModelManager 组装可选模型的下载源与安装目录。
func newOptionalModelManager(cfg *models.AppConfig, engine *onnx.Engine, onReady func(string)) *modelManager {
	store := modelstore.Store{BaseDir: filepath.Join(cfg.DataDir, "models"), BaseURL: cmp.Or(cfg.ModelDownloadBaseURL, modelstore.DefaultBaseURL)}
	return newModelManager(engine, store, map[string]modelstore.Model{
		modelSemantic: modelstore.Embedding(models.EmbeddingModelName),
		modelReranker: modelstore.Reranker(),
	}, onReady)
}

// NewAppConfig 加载并返回应用配置。
// defaultChannel 由构建版本推导，保证配置默认值与 updater 服务一致。
func NewAppConfig(defaultChannel models.UpdateChannel) (*models.AppConfig, error) {
	return config.NewLoader("", defaultChannel).Load()
}

// NewRetrievalWeights 从配置读取知识检索权重。
func NewRetrievalWeights(cfg *models.AppConfig) usecase.RetrievalWeights {
	return usecase.RetrievalWeights{
		Keyword: cfg.KeywordSearchWeight,
		Vector:  cfg.VectorSearchWeight,
		Fusion:  usecase.ScoreFusion(cfg.KnowledgeScoreFusion),
	}
}

// NewSQLCipherConnectorFromConfig 从 AppConfig 获取数据目录创建数据库连接。
func NewSQLCipherConnectorFromConfig(cfg *models.AppConfig, store secret.Store) (*database.SQLCipherConnector, error) {
	return database.NewSQLCipherConnector(cfg.DataDir, store)
}

// NewEmbeddingServiceAdapterWithVersion 创建带固定模型版本的嵌入服务适配器。
func NewEmbeddingServiceAdapterWithVersion(engine ai.EmbeddingEngine) *ai.EmbeddingServiceAdapter {
	return ai.NewEmbeddingServiceAdapter(engine, models.CurrentEmbeddingVersion)
}

// NewApp 构造函数，供 Wire 调用。
// 启动时执行数据库迁移，返回 cleanup 回调用于关闭连接池。
// pipeline 参数当前仅作为 Wire 依赖 consumer，由 TASK-024 端云协同时正式启用。
func NewApp(wa *WailsApp, sqlite *database.SQLCipherConnector, _ *pipeline.DeidentifyPipeline, healthChecker port.HealthChecker, engine *onnx.Engine) (*App, func(), error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	sqlite.AppVersion = version
	if err := sqlite.Migrate(ctx); err != nil {
		return nil, nil, fmt.Errorf("database migration failed: %w", err)
	}

	wa.purgeBackups = sqlite.PurgeBackupsBefore
	wa.models = newOptionalModelManager(wa.config, engine, wa.onModelReady)

	cleanup := func() {
		wa.shutdownCallbackServers()
		if wa.deviceFlowSvc != nil {
			wa.deviceFlowSvc.Shutdown()
		}
		if wa.tokenRefreshSvc != nil {
			wa.tokenRefreshSvc.Shutdown()
		}
		if healthChecker != nil {
			healthChecker.Stop()
		}
		if err := sqlite.Close(); err != nil {
			_, _ = fmt.Fprintf(os.Stderr, "failed to close database: %v\n", err)
		}
	}
	return &App{wailsApp: wa}, cleanup, nil
}
