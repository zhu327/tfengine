package main

import (
	"flag"
	"fmt"
	"os"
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

	// Set Terraform automation environment variables
	// These need to be set at process level before terraform-exec initializes
	os.Setenv("TF_IN_AUTOMATION", "true")
	os.Setenv("TF_INPUT", "0") // Equivalent to -input=false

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
	defer repo.Close()
	utils.Info("Database initialized")

	// Initialize credential provider
	credProvider := provider.NewDBCredentialProvider(repo)
	credInjector := provider.NewCredentialInjector(credProvider)

	// Initialize workspace manager
	workspaceManager := executor.NewWorkspaceManager(
		cfg.Terraform.WorkspaceRoot,
		cfg.Templates.StoragePath,
	)

	// Ensure workspace root exists
	if err := os.MkdirAll(cfg.Terraform.WorkspaceRoot, 0o755); err != nil {
		utils.Error("Failed to create workspace root", "error", err, "path", cfg.Terraform.WorkspaceRoot)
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

	// Handle shutdown signals
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM, syscall.SIGINT)

	// Start server in a goroutine
	errChan := make(chan error, 1)
	go func() {
		utils.Info("Starting Asynq server",
			"concurrency", cfg.Asynq.Concurrency,
			"queues", cfg.Asynq.Queues)
		if err := srv.Run(mux); err != nil {
			errChan <- fmt.Errorf("asynq server error: %w", err)
		}
	}()

	// Wait for shutdown signal or error
	select {
	case sig := <-sigChan:
		utils.Info("Received signal, initiating graceful shutdown",
			"signal", sig,
			"shutdown_timeout", cfg.Asynq.ShutdownTimeout)

		// Shutdown the server gracefully
		srv.Shutdown()

		utils.Info("Graceful shutdown completed")

	case err := <-errChan:
		utils.Error("Server error", "error", err)
		srv.Shutdown()
		os.Exit(1)
	}
}
