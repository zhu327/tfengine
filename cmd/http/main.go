package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/hibiken/asynq"
	"github.com/zhu327/tfengine/internal/config"
	"github.com/zhu327/tfengine/internal/db"
	"github.com/zhu327/tfengine/internal/task"
	"github.com/zhu327/tfengine/pkg/utils"
)

var (
	repo        *db.Repository
	asynqClient *asynq.Client
	cfg         *config.Config
)

// CreateTaskRequest represents the request to create a task
type CreateTaskRequest struct {
	TaskType       string                 `json:"task_type"` // PLAN, APPLY, DESTROY, DISCOVERY
	TemplateDir    string                 `json:"template_dir"`
	Variables      map[string]interface{} `json:"variables,omitempty"`
	CloudAccountID string                 `json:"cloud_account_id"`
	ParentTaskID   string                 `json:"parent_task_id,omitempty"` // For APPLY/DESTROY operations
}

// CreateTaskResponse represents the response when creating a task
type CreateTaskResponse struct {
	TaskID    string    `json:"task_id"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

// ExecuteTaskRequest represents the request to execute a task
type ExecuteTaskRequest struct {
	TaskID string `json:"task_id"`
	Queue  string `json:"queue,omitempty"` // default, critical, low
}

// ExecuteTaskResponse represents the response when executing a task
type ExecuteTaskResponse struct {
	TaskID   string `json:"task_id"`
	QueuedAt string `json:"queued_at"`
	Queue    string `json:"queue"`
	Message  string `json:"message"`
}

// TaskResponse represents a task in API responses
type TaskResponse struct {
	ID             string                 `json:"id"`
	ParentTaskID   string                 `json:"parent_task_id,omitempty"`
	TaskType       string                 `json:"task_type"`
	TemplateDir    string                 `json:"template_dir"`
	Variables      map[string]interface{} `json:"variables,omitempty"`
	CloudAccountID string                 `json:"cloud_account_id"`
	Status         string                 `json:"status"`
	WorkerPod      string                 `json:"worker_pod,omitempty"`
	Commands       map[string]interface{} `json:"commands,omitempty"`
	Logs           string                 `json:"logs,omitempty"`
	ErrorMsg       string                 `json:"error_msg,omitempty"`
	CreatedAt      time.Time              `json:"created_at"`
	UpdatedAt      time.Time              `json:"updated_at"`
	FinishedAt     *time.Time             `json:"finished_at,omitempty"`
}

// TaskFileResponse represents a task file in API responses
type TaskFileResponse struct {
	ID       uint   `json:"id"`
	TaskID   string `json:"task_id"`
	FileName string `json:"file_name"`
	FileType string `json:"file_type"`
	Size     int    `json:"size"`
}

// ErrorResponse represents an error response
type ErrorResponse struct {
	Error   string `json:"error"`
	Message string `json:"message,omitempty"`
}

func main() {
	// Parse command line flags
	configPath := flag.String("config", "config.yaml", "Path to configuration file")
	port := flag.Int("port", 8080, "HTTP server port")
	flag.Parse()

	utils.Info("Starting TFEngine HTTP API server...")

	// Load configuration
	var err error
	cfg, err = config.LoadConfig(*configPath)
	if err != nil {
		utils.Error("Failed to load configuration", "error", err)
		os.Exit(1)
	}

	// Initialize logger with configuration
	utils.InitLogger(cfg.Logging.Level, cfg.Logging.AddSource, cfg.Logging.Format)
	utils.Info("Logger initialized", "level", cfg.Logging.Level, "format", cfg.Logging.Format)

	// Initialize database
	repo, err = db.NewRepository(cfg.Database.GetDSN())
	if err != nil {
		utils.Error("Failed to initialize database", "error", err)
		os.Exit(1)
	}
	defer repo.Close()
	utils.Info("Database initialized")

	// Initialize Asynq client
	asynqClient = asynq.NewClient(asynq.RedisClientOpt{Addr: cfg.Asynq.RedisAddr})
	defer asynqClient.Close()
	utils.Info("Asynq client initialized")

	// Setup HTTP router
	router := mux.NewRouter()

	// API routes
	api := router.PathPrefix("/api/v1").Subrouter()
	api.HandleFunc("/tasks", createTaskHandler).Methods("POST")
	api.HandleFunc("/tasks/{task_id}/execute", executeTaskHandler).Methods("POST")
	api.HandleFunc("/tasks/{task_id}", getTaskHandler).Methods("GET")
	api.HandleFunc("/tasks", listTasksHandler).Methods("GET")
	api.HandleFunc("/tasks/{task_id}/files", listTaskFilesHandler).Methods("GET")
	api.HandleFunc("/tasks/{task_id}/files/{file_name}", getTaskFileHandler).Methods("GET")
	api.HandleFunc("/tasks/{task_id}/files/{file_name}/download", downloadTaskFileHandler).Methods("GET")

	// Health check
	router.HandleFunc("/health", healthCheckHandler).Methods("GET")

	// Create HTTP server
	addr := fmt.Sprintf(":%d", *port)
	srv := &http.Server{
		Addr:         addr,
		Handler:      router,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	// Start server in goroutine
	go func() {
		utils.Info("HTTP server listening", "addr", addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			utils.Error("Server error", "error", err)
			os.Exit(1)
		}
	}()

	// Wait for interrupt signal
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM, syscall.SIGINT)
	<-sigChan

	utils.Info("Shutting down server...")

	// Graceful shutdown
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		utils.Error("Server shutdown error", "error", err)
	}

	utils.Info("Server stopped")
}

// healthCheckHandler handles health check requests
func healthCheckHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]string{
		"status": "healthy",
		"time":   time.Now().Format(time.RFC3339),
	}); err != nil {
		utils.Error("Failed to encode health check response", "error", err)
	}
}

// createTaskHandler creates a new task
func createTaskHandler(w http.ResponseWriter, r *http.Request) {
	var req CreateTaskRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respondError(w, http.StatusBadRequest, "Invalid request body", err)
		return
	}

	// Validate request
	if req.TaskType == "" {
		respondError(w, http.StatusBadRequest, "task_type is required", nil)
		return
	}
	if req.TemplateDir == "" {
		respondError(w, http.StatusBadRequest, "template_dir is required", nil)
		return
	}
	if req.CloudAccountID == "" {
		respondError(w, http.StatusBadRequest, "cloud_account_id is required", nil)
		return
	}

	// Convert string to TaskType
	taskType := db.TaskType(req.TaskType)
	validTaskTypes := map[db.TaskType]bool{
		db.TaskTypePlan:      true,
		db.TaskTypeApply:     true,
		db.TaskTypeDestroy:   true,
		db.TaskTypeDiscovery: true,
	}
	if !validTaskTypes[taskType] {
		respondError(
			w,
			http.StatusBadRequest,
			"invalid task_type, must be one of: PLAN, APPLY, DESTROY, DISCOVERY",
			nil,
		)
		return
	}

	// Generate task ID
	taskID := uuid.New().String()

	// Create task in database
	now := time.Now()
	tfTask := &db.TfTask{
		ID:             taskID,
		ParentTaskID:   req.ParentTaskID,
		TaskType:       taskType,
		TemplateDir:    req.TemplateDir,
		Variables:      req.Variables,
		CloudAccountID: req.CloudAccountID,
		Status:         db.StatusPending,
		CreatedAt:      now,
		UpdatedAt:      now,
	}

	ctx := context.Background()
	if err := repo.CreateTask(ctx, tfTask); err != nil {
		respondError(w, http.StatusInternalServerError, "Failed to create task", err)
		return
	}

	utils.Info("Task created", "task_id", taskID, "task_type", taskType)

	// Respond with created task
	response := CreateTaskResponse{
		TaskID:    taskID,
		Status:    string(db.StatusPending),
		CreatedAt: now,
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	if err := json.NewEncoder(w).Encode(response); err != nil {
		utils.Error("Failed to encode create task response", "error", err)
	}
}

// executeTaskHandler enqueues a task for execution
func executeTaskHandler(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	taskID := vars["task_id"]

	var req ExecuteTaskRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		// If body is empty, just use task_id from URL
		req.TaskID = taskID
		req.Queue = task.QueueDefault
	}

	// Use task_id from URL if not in body
	if req.TaskID == "" {
		req.TaskID = taskID
	}

	// Default queue
	if req.Queue == "" {
		req.Queue = task.QueueDefault
	}

	// Validate queue
	validQueues := map[string]bool{
		task.QueueCritical: true,
		task.QueueDefault:  true,
		task.QueueLow:      true,
	}
	if !validQueues[req.Queue] {
		respondError(w, http.StatusBadRequest, "invalid queue, must be one of: critical, default, low", nil)
		return
	}

	// Get task from database
	ctx := context.Background()
	tfTask, err := repo.GetTask(ctx, req.TaskID)
	if err != nil {
		respondError(w, http.StatusNotFound, "Task not found", err)
		return
	}

	// Check if task is already running or completed
	if tfTask.Status == db.StatusRunning {
		respondError(w, http.StatusConflict, "Task is already running", nil)
		return
	}
	if tfTask.Status == db.StatusSuccess {
		respondError(w, http.StatusConflict, "Task already completed successfully", nil)
		return
	}

	// Create task payload (只需要 TaskID)
	payload := &task.TaskPayload{
		TaskID: tfTask.ID,
	}

	// Enqueue task
	info, err := task.EnqueueTask(asynqClient, payload, req.Queue, tfTask.TaskType)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "Failed to enqueue task", err)
		return
	}

	utils.Info("Task enqueued", "task_id", req.TaskID, "queue", req.Queue, "asynq_id", info.ID)

	// Respond with execution info
	response := ExecuteTaskResponse{
		TaskID:   req.TaskID,
		QueuedAt: time.Now().Format(time.RFC3339),
		Queue:    req.Queue,
		Message:  "Task enqueued successfully",
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(response); err != nil {
		utils.Error("Failed to encode execute task response", "error", err)
	}
}

// getTaskHandler retrieves a task by ID
func getTaskHandler(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	taskID := vars["task_id"]

	ctx := context.Background()
	tfTask, err := repo.GetTask(ctx, taskID)
	if err != nil {
		respondError(w, http.StatusNotFound, "Task not found", err)
		return
	}

	response := convertToTaskResponse(tfTask)

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(response); err != nil {
		utils.Error("Failed to encode task response", "error", err)
	}
}

// listTasksHandler lists tasks with optional filtering
func listTasksHandler(w http.ResponseWriter, r *http.Request) {
	// Parse query parameters
	status := r.URL.Query().Get("status")
	parentTaskID := r.URL.Query().Get("parent_task_id")

	ctx := context.Background()
	var tasks []*db.TfTask
	var err error

	if status != "" {
		// Filter by status
		tasks, err = repo.GetTasksByStatus(ctx, db.TaskStatus(status), 100)
	} else if parentTaskID != "" {
		// Filter by parent task ID
		tasks, err = repo.GetTasksByParentID(ctx, parentTaskID)
	} else {
		// Get all tasks (limit 100)
		tasks, err = repo.GetTasksByStatus(ctx, "", 100)
		if err != nil {
			// If status filter fails, try getting all
			db := repo.GetDB()
			err = db.Limit(100).Order("created_at DESC").Find(&tasks).Error
		}
	}

	if err != nil {
		respondError(w, http.StatusInternalServerError, "Failed to list tasks", err)
		return
	}

	// Convert to response format
	responses := make([]TaskResponse, len(tasks))
	for i, t := range tasks {
		responses[i] = convertToTaskResponse(t)
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(responses); err != nil {
		utils.Error("Failed to encode tasks list response", "error", err)
	}
}

// listTaskFilesHandler lists all files for a task
func listTaskFilesHandler(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	taskID := vars["task_id"]

	// Parse query parameters
	fileType := r.URL.Query().Get("file_type")

	ctx := context.Background()
	var files []*db.TfTaskFile
	var err error

	if fileType != "" {
		files, err = repo.GetTaskFilesByType(ctx, taskID, db.FileType(fileType))
	} else {
		files, err = repo.GetTaskFiles(ctx, taskID)
	}

	if err != nil {
		respondError(w, http.StatusInternalServerError, "Failed to list task files", err)
		return
	}

	// Convert to response format (without content)
	responses := make([]TaskFileResponse, len(files))
	for i, f := range files {
		responses[i] = TaskFileResponse{
			ID:       f.ID,
			TaskID:   f.TaskID,
			FileName: f.FileName,
			FileType: string(f.FileType),
			Size:     len(f.Content),
		}
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(responses); err != nil {
		utils.Error("Failed to encode task files list response", "error", err)
	}
}

// getTaskFileHandler retrieves a specific task file
func getTaskFileHandler(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	taskID := vars["task_id"]
	fileName := vars["file_name"]

	ctx := context.Background()
	file, err := repo.GetTaskFile(ctx, taskID, fileName)
	if err != nil {
		respondError(w, http.StatusNotFound, "File not found", err)
		return
	}

	response := TaskFileResponse{
		ID:       file.ID,
		TaskID:   file.TaskID,
		FileName: file.FileName,
		FileType: string(file.FileType),
		Size:     len(file.Content),
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(response); err != nil {
		utils.Error("Failed to encode task file response", "error", err)
	}
}

// downloadTaskFileHandler downloads a task file
func downloadTaskFileHandler(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	taskID := vars["task_id"]
	fileName := vars["file_name"]

	ctx := context.Background()
	file, err := repo.GetTaskFile(ctx, taskID, fileName)
	if err != nil {
		respondError(w, http.StatusNotFound, "File not found", err)
		return
	}

	// Set appropriate content type based on file type
	contentType := "application/octet-stream"
	switch file.FileType {
	case db.FileTypeJSON:
		contentType = "application/json"
	case db.FileTypeText:
		contentType = "text/plain"
	case db.FileTypeTerraform:
		contentType = "text/plain"
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%s", fileName))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(file.Content)))

	if _, err := w.Write(file.Content); err != nil {
		utils.Error("Failed to write file content", "error", err)
	}
}

// Helper functions

func convertToTaskResponse(t *db.TfTask) TaskResponse {
	return TaskResponse{
		ID:             t.ID,
		ParentTaskID:   t.ParentTaskID,
		TaskType:       string(t.TaskType),
		TemplateDir:    t.TemplateDir,
		Variables:      t.Variables,
		CloudAccountID: t.CloudAccountID,
		Status:         string(t.Status),
		WorkerPod:      t.WorkerPod,
		Commands:       t.Commands,
		Logs:           t.Logs,
		ErrorMsg:       t.ErrorMsg,
		CreatedAt:      t.CreatedAt,
		UpdatedAt:      t.UpdatedAt,
		FinishedAt:     t.FinishedAt,
	}
}

func respondError(w http.ResponseWriter, statusCode int, message string, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)

	response := ErrorResponse{
		Error: message,
	}
	if err != nil {
		response.Message = err.Error()
	}

	if encErr := json.NewEncoder(w).Encode(response); encErr != nil {
		utils.Error("Failed to encode error response", "error", encErr)
	}

	if err != nil {
		utils.Warn("API error", "message", message, "error", err)
	}
}
