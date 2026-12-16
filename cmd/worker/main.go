package main

import (
	"flag"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"github.com/hibiken/asynq"
	"github.com/zhu327/tfengine/internal/config"
	"github.com/zhu327/tfengine/internal/db"
	"github.com/zhu327/tfengine/internal/executor"
	"github.com/zhu327/tfengine/internal/provider"
	"github.com/zhu327/tfengine/internal/task"
	"github.com/zhu327/tfengine/pkg/utils"
)

func main() {
	// Parse command line flags
	configPath := flag.String("config", "config.yaml", "Path to configuration file")
	flag.Parse()

	// Set Terraform automation environment variables at the process level.
	// Note: terraform-exec also forces TF_IN_AUTOMATION=1 and -input=false
	// per command, and forbids setting these via SetEnv.
	for _, kv := range [][2]string{{"TF_IN_AUTOMATION", "true"}, {"TF_INPUT", "0"}} {
		if err := os.Setenv(kv[0], kv[1]); err != nil {
			utils.Error("Failed to set environment variable", "error", err, "key", kv[0])
			os.Exit(1)
		}
	}

	utils.Info("Starting TFEngine worker...")

	// Load configuration
	cfg, err := config.LoadConfig(*configPath)
	if err != nil {
		utils.Error("Failed to load configuration", "error", err)
		os.Exit(1)
	}

	// Initialize logger with configuration
	utils.InitLogger(cfg.Logging.Level, cfg.Logging.AddSource, cfg.Logging.Format)
	utils.Info("Logger initialized", "level", cfg.Logging.Level, "format", cfg.Logging.Format)

	// Initialize database
	repo, err := db.NewRepository(cfg.Database.GetDSN())
	if err != nil {
		utils.Error("Failed to initialize database", "error", err)
		os.Exit(1)
	}
	defer func() {
		if err := repo.Close(); err != nil {
			utils.Error("Failed to close database", "error", err)
		}
	}()
	utils.Info("Database initialized")

	// Initialize credential provider
	credProvider := provider.NewDBCredentialProvider(repo)
	credInjector := provider.NewCredentialInjector(credProvider)

	// Initialize workspace manager
	workspaceManager := executor.NewWorkspaceManager(
		cfg.Terraform.WorkspaceRoot,
		cfg.Templates.StoragePath,
	)

	// Ensure workspace root exists and Terraform binary is available.
	if err := os.MkdirAll(cfg.Terraform.WorkspaceRoot, 0o750); err != nil {
		utils.Error("Failed to create workspace root", "error", err, "path", cfg.Terraform.WorkspaceRoot)
		os.Exit(1)
	}
	resolvedBinary, err := exec.LookPath(cfg.Terraform.BinaryPath)
	if err != nil {
		utils.Error("Terraform binary not found or not executable", "error", err, "path", cfg.Terraform.BinaryPath)
		os.Exit(1)
	}
	if info, err := os.Stat(resolvedBinary); err != nil || info.IsDir() {
		utils.Error("Terraform binary path is not a valid executable", "error", err, "path", resolvedBinary)
		os.Exit(1)
	}

	// Initialize terraform executor
	tfExecutor := executor.NewTerraformExecutor(
		cfg.Terraform.BinaryPath,
		cfg.Terraform.PluginDir,
	)

	// Initialize artifact collector
	collector := executor.NewArtifactCollector(repo, workspaceManager)

	// Initialize launcher
	launcher := executor.NewLauncher(
		tfExecutor,
		workspaceManager,
		credInjector,
		collector,
		repo,
		cfg.Terraform.AllowDirectApply,
	)

	// Initialize task processor and handler
	processor := task.NewProcessor(launcher, repo)
	handler := task.NewHandler(processor)

	// Create Asynq server
	srv := task.NewAsynqServer(
		cfg.Asynq.RedisAddr,
		cfg.Asynq.Concurrency,
		cfg.Asynq.Queues,
		cfg.Asynq.ShutdownTimeout,
		handler,
	)

	// Register task handler
	mux := asynq.NewServeMux()
	mux.HandleFunc(task.TaskTypeName, handler.HandleTask)

	// Start the server. Start is non-blocking; this process is the single owner of signal handling
	// and graceful shutdown (using Run would install a second signal handler and race with Shutdown).
	utils.Info("Starting Asynq server",
		"concurrency", cfg.Asynq.Concurrency,
		"queues", cfg.Asynq.Queues)
	if err := srv.Start(mux); err != nil {
		utils.Error("Failed to start Asynq server", "error", err)
		os.Exit(1)
	}

	// Handle shutdown signals
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM, syscall.SIGINT)

	sig := <-sigChan
	utils.Info("Received signal, initiating graceful shutdown",
		"signal", sig,
		"shutdown_timeout", cfg.Asynq.ShutdownTimeout)

	srv.Shutdown()
	utils.Info("Graceful shutdown completed")
}
