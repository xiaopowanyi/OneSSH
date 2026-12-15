package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"onessh/internal/config"
	"onessh/internal/cryptox"
	"onessh/internal/events"
	"onessh/internal/hostmanager"
	"onessh/internal/mcpserver"
	"onessh/internal/memoryx"
	"onessh/internal/oauthserver"
	"onessh/internal/sshpool"
	"onessh/internal/store"
	"onessh/internal/webapi"
	"onessh/web"
)

var version = "dev"

// gracefulShutdownTimeout 是留给在途 HTTP 请求、活动事件流和终端收尾的时间。
const gracefulShutdownTimeout = 15 * time.Second

func main() {
	if len(os.Args) == 2 && os.Args[1] == "compact-db" {
		if err := compactDB(); err != nil {
			log.Fatal(err)
		}
		return
	}
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	st, err := store.Open(cfg.DataDir)
	if err != nil {
		log.Fatal(err)
	}
	defer st.Close()
	box, err := cryptox.New(cfg.MasterKey)
	if err != nil {
		log.Fatal(err)
	}
	// oauthService 先建：它会校验并规范化 ONESSH_PUBLIC_URL，MCP 的 serverInfo 图标直接复用该结果
	oauthService, err := oauthserver.New(st, cfg.PublicURL)
	if err != nil {
		log.Fatal(err)
	}
	// 运行配置合并环境变量与控制台保存的值，记忆引擎和监控轮询都以合并后的值启动
	runtimeSettings, err := webapi.LoadRuntimeSettings(st.DB, box, webapi.RuntimeEnv{
		GeoIP:               cfg.GeoIP,
		GeoIPFromEnv:        cfg.GeoIPFromEnv,
		PollInterval:        cfg.PollInterval,
		PollIntervalFromEnv: cfg.PollIntervalFromEnv,
		Embedding:           memoryx.EmbeddingConfig{APIURL: cfg.EmbeddingAPIURL, APIKey: cfg.EmbeddingAPIKey, Model: cfg.EmbeddingModel},
		EmbeddingFromEnv:    cfg.EmbeddingFromEnv,
		Instance: webapi.InstanceConfig{
			PublicURL:      oauthService.PublicURL,
			MCPApps:        cfg.MCPApps,
			SearchHelper:   cfg.SearchHelper,
			DisabledTools:  cfg.DisabledTools.Names(),
			CommandPolicy:  string(cfg.CommandPolicy.Mode),
			CommandDeny:    len(cfg.CommandPolicy.Deny),
			CommandAllow:   len(cfg.CommandPolicy.Allow),
			CommandEnvKeys: cfg.CommandEnvKeys,
			PathPolicy:     string(cfg.PathPolicy.Mode),
			PathDeny:       len(cfg.PathPolicy.Deny),
		},
	})
	if err != nil {
		log.Fatalf("加载运行配置失败: %v", err)
	}
	memEngine := memoryx.New(st, runtimeSettings.Embedding())
	pool := sshpool.New(st, box)
	defer pool.Close()
	hosts := hostmanager.New(st, box, pool)
	bus := events.New()
	mcpService := mcpserver.New(st, pool, bus, hosts, memEngine, mcpserver.Options{
		DataDir:        cfg.DataDir,
		PublicURL:      oauthService.PublicURL,
		PollInterval:   runtimeSettings.PollInterval(),
		AuditRetention: cfg.AuditRetention,
		SearchHelper:   cfg.SearchHelper,
		MCPApps:        cfg.MCPApps,
		DisabledTools:  cfg.DisabledTools,
		CommandPolicy:  cfg.CommandPolicy,
		CommandEnvKeys: cfg.CommandEnvKeys,
		PathPolicy:     cfg.PathPolicy,
	})
	defer mcpService.Close()
	adminAuth := webapi.NewAdminAuth(cfg.AdminPassword, cfg.MasterKey)
	if err := adminAuth.UseStore(st.DB); err != nil {
		log.Fatalf("初始化管理员账户存储失败: %v", err)
	}
	adminAPI := webapi.NewAPI(st, box, pool, hosts, mcpService.Exec, mcpService.Files, mcpService.Jobs, mcpService.Monitor, memEngine, bus)
	adminAPI.Auth = adminAuth
	adminAPI.Runtime = runtimeSettings
	keySource := "环境变量 ONESSH_MASTER_KEY"
	if os.Getenv("ONESSH_MASTER_KEY_FILE") != "" {
		keySource = "文件 " + os.Getenv("ONESSH_MASTER_KEY_FILE")
	}
	adminAPI.System = webapi.SystemInfo{Version: version, StartedAt: time.Now().Unix(), Listen: cfg.Listen, DataDir: cfg.DataDir, MasterKeySource: keySource, PublicURL: oauthService.PublicURL}

	mux := http.NewServeMux()
	mux.Handle("POST /api/v1/login", http.HandlerFunc(adminAuth.Login))
	mux.Handle("POST /api/v1/logout", http.HandlerFunc(adminAuth.Logout))
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", oauthService.ProtectedResourceMetadata)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", oauthService.ProtectedResourceMetadata)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", oauthService.AuthorizationServerMetadata)
	mux.HandleFunc("POST /oauth/register", oauthService.RegisterClient)
	mux.HandleFunc("POST /oauth/token", oauthService.Token)
	mux.Handle("GET /api/v1/oauth/authorization", adminAuth.Require(http.HandlerFunc(oauthService.AuthorizationInfo)))
	mux.Handle("POST /api/v1/oauth/authorization", adminAuth.Require(http.HandlerFunc(oauthService.AuthorizationDecision)))
	mux.Handle("/mcp", mcpserver.Handler(st, mcpService, oauthService.ResourceURLs))
	mux.Handle("/api/v1/", http.StripPrefix("/api/v1", adminAuth.Require(adminAPI.Handler())))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := st.Health(r.Context()); err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "version": version})
	})
	mux.Handle("/", web.Handler())
	// 不设 WriteTimeout：它会掐断 SSE 活动流与 WebSocket 终端这样的长连接。
	server := &http.Server{
		Addr:              cfg.Listen,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       180 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	// 没有信号处理的 ListenAndServe 一旦收到 SIGTERM 就直接终止进程，导致本函数所有
	// defer 都不执行：SQLite 来不及 checkpoint，连接池里的 SSH 连接被粗暴断开。
	shutdownCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-shutdownCtx.Done()
		log.Printf("收到停止信号，开始优雅停机")
		ctx, cancel := context.WithTimeout(context.Background(), gracefulShutdownTimeout)
		defer cancel()
		streamsDone := make(chan error, 1)
		go func() { streamsDone <- adminAPI.ShutdownStreams(ctx) }()
		if err := server.Shutdown(ctx); err != nil {
			// 多为仍有 HTTP 请求未退出，硬性关闭监听以免进程悬挂。
			log.Printf("优雅停机超时，强制关闭监听: %v", err)
			_ = server.Close()
		}
		if err := <-streamsDone; err != nil {
			log.Printf("等待终端和活动事件流退出超时: %v", err)
		}
	}()

	log.Printf("OneSSH %s 监听 %s", version, cfg.Listen)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.New(os.Stderr, "", 0).Fatal(err)
	}
	if shutdownCtx.Err() != nil {
		// ListenAndServe 会在 Shutdown 刚开始时就返回；等停机协程收尾，
		// 才能按顺序关闭 MCP 后台任务、SSH 连接池和 SQLite。
		<-shutdownDone
	}
	// 走到这里监听已经停止，defer 会把 mcpService（后台轮询与文件连接）、连接池和 SQLite
	// 按注册的逆序收掉。
	log.Printf("OneSSH 已停止")
}

// compactDB performs the resumable, lossless metric compression and SQLite
// compaction without requiring the server's encryption or admin credentials.
func compactDB() error {
	dataDir := os.Getenv("ONESSH_DATA_DIR")
	if dataDir == "" {
		dataDir = "/data"
	}
	st, err := store.Open(dataDir)
	if err != nil {
		return err
	}
	defer st.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	return st.CompactMetricStorage(ctx)
}
