package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"os/signal"
	"path"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/hibiken/asynq"
	"github.com/zhu327/tfengine/internal/config"
	"github.com/zhu327/tfengine/internal/db"
	"github.com/zhu327/tfengine/internal/task"
	"github.com/zhu327/tfengine/pkg/utils"
	"gorm.io/gorm"
)

const maxRequestBodyBytes = 1 << 20 // 1 MiB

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
	Attempt        int                    `json:"attempt"`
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
	router := newRouter()

	if cfg.Server.APIToken == "" {
		utils.Warn("API authentication is disabled; set server.api_token or TFENGINE_API_TOKEN when exposing the API")
	}

	// Create HTTP server
	addr := fmt.Sprintf(":%d", *port)
	srv := &http.Server{
		Addr:              addr,
		Handler:           authMiddleware(cfg.Server.APIToken, router),
		ReadTimeout:       15 * time.Second,
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	// Start server in goroutine
	serverErr := make(chan error, 1)
	go func() {
		utils.Info("HTTP server listening", "addr", addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM, syscall.SIGINT)

	serverFailed := false
	select {
	case <-sigChan:
		utils.Info("Shutting down server...")
	case err := <-serverErr:
		utils.Error("Server error", "error", err)
		serverFailed = true
	}

	// Graceful shutdown
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	if err := srv.Shutdown(ctx); err != nil {
		utils.Error("Server shutdown error", "error", err)
	}
	cancel()

	utils.Info("Server stopped")
	if serverFailed {
		if repo != nil {
			_ = repo.Close()
		}
		if asynqClient != nil {
			_ = asynqClient.Close()
		}
		os.Exit(1)
	}
}

func newRouter() *mux.Router {
	router := mux.NewRouter()
	api := router.PathPrefix("/api/v1").Subrouter()
	api.HandleFunc("/tasks", createTaskHandler).Methods("POST")
	api.HandleFunc("/tasks/{task_id}/execute", executeTaskHandler).Methods("POST")
	api.HandleFunc("/tasks/{task_id}", getTaskHandler).Methods("GET")
	api.HandleFunc("/tasks", listTasksHandler).Methods("GET")
	api.HandleFunc("/tasks/{task_id}/files", listTaskFilesHandler).Methods("GET")
	api.HandleFunc("/tasks/{task_id}/files/{file_name:.*}/download", downloadTaskFileHandler).Methods("GET")
	api.HandleFunc("/tasks/{task_id}/files/{file_name:.*}", getTaskFileHandler).Methods("GET")
	router.HandleFunc("/health", healthCheckHandler).Methods("GET")
	return router
}

func authMiddleware(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token == "" || r.URL.Path == "/health" {
			next.ServeHTTP(w, r)
			return
		}
		provided := r.Header.Get("X-API-Key")
		if provided == "" {
			authHeader := r.Header.Get("Authorization")
			if strings.HasPrefix(authHeader, "Bearer ") {
				provided = strings.TrimPrefix(authHeader, "Bearer ")
			}
		}
		if subtle.ConstantTimeCompare([]byte(provided), []byte(token)) != 1 {
			respondError(w, http.StatusUnauthorized, "Unauthorized", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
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
	if err := decodeJSONBody(w, r, &req); err != nil {
		if !errors.Is(err, io.EOF) {
			respondError(w, decodeErrorStatus(err), "Invalid request body", err)
			return
		}
		respondError(w, http.StatusBadRequest, "Request body is required", nil)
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
	if err := utils.ValidateRelativePath(req.TemplateDir); err != nil {
		respondError(w, http.StatusBadRequest, "template_dir must be a safe relative path", err)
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

	ctx := r.Context()
	if req.ParentTaskID != "" {
		parent, err := repo.GetTask(ctx, req.ParentTaskID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				respondError(w, http.StatusBadRequest, "parent task not found", nil)
			} else {
				respondError(w, http.StatusInternalServerError, "Failed to load parent task", err)
			}
			return
		}
		if parent.CloudAccountID != req.CloudAccountID {
			respondError(w, http.StatusBadRequest, "parent task cloud account does not match", nil)
			return
		}
		switch taskType {
		case db.TaskTypeApply:
			if parent.TaskType != db.TaskTypePlan || parent.Status != db.StatusSuccess {
				respondError(w, http.StatusBadRequest, "apply parent must be a successful PLAN task", nil)
				return
			}
		case db.TaskTypeDestroy:
			if parent.TaskType != db.TaskTypeApply && parent.TaskType != db.TaskTypeDestroy {
				respondError(w, http.StatusBadRequest, "destroy parent must be an APPLY or DESTROY task", nil)
				return
			}
		}
	}
	if taskType == db.TaskTypeDestroy && req.ParentTaskID == "" {
		respondError(w, http.StatusBadRequest, "destroy task requires parent_task_id", nil)
		return
	}
	if taskType == db.TaskTypeApply && req.ParentTaskID == "" && !cfg.Terraform.AllowDirectApply {
		respondError(w, http.StatusBadRequest, "apply task requires parent_task_id referencing a successful plan", nil)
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
	if err := decodeJSONBody(w, r, &req); err != nil && !errors.Is(err, io.EOF) {
		respondError(w, decodeErrorStatus(err), "Invalid request body", err)
		return
	}
	if req.TaskID != "" && req.TaskID != taskID {
		respondError(w, http.StatusBadRequest, "task_id in body does not match URL", nil)
		return
	}

	// Default queue
	if req.Queue == "" {
		req.Queue = task.QueueDefault
	}

	// Validate queue against the queues this deployment actually consumes.
	if !isQueueAvailable(req.Queue) {
		respondError(w, http.StatusBadRequest, "invalid queue, must be one of the configured worker queues", nil)
		return
	}

	// Get task from database
	ctx := r.Context()
	tfTask, err := repo.GetTask(ctx, taskID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			respondError(w, http.StatusNotFound, "Task not found", nil)
		} else {
			respondError(w, http.StatusInternalServerError, "Failed to load task", err)
		}
		return
	}

	if tfTask.Status != db.StatusPending && tfTask.Status != db.StatusFailed && tfTask.Status != db.StatusQueued {
		respondError(w, http.StatusConflict, fmt.Sprintf("Task cannot be executed in status %s", tfTask.Status), nil)
		return
	}

	// Atomically move the task to queued and allocate a new attempt.
	previousStatus, attempt, err := repo.MarkTaskQueued(ctx, taskID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			respondError(w, http.StatusNotFound, "Task not found", nil)
		} else if errors.Is(err, db.ErrTaskStateConflict) {
			respondError(w, http.StatusConflict, "Task is already queued or running", nil)
		} else {
			respondError(w, http.StatusInternalServerError, "Failed to queue task", err)
		}
		return
	}

	payload := &task.TaskPayload{
		TaskID:  tfTask.ID,
		Attempt: attempt,
	}

	// Enqueue task
	info, err := task.EnqueueTask(asynqClient, payload, req.Queue, tfTask.TaskType)
	if err != nil {
		// Roll back the queue transition using a context that survives client disconnect.
		// The attempt number stays incremented (monotonic); a subsequent retry allocates a new attempt.
		rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		restoreErr := repo.RestoreTaskStatusAfterEnqueueFailure(rollbackCtx, taskID, attempt, previousStatus)
		cancel()
		if restoreErr != nil {
			utils.Error("Failed to restore task status after enqueue failure",
				"error", restoreErr, "task_id", taskID, "attempt", attempt, "enqueue_error", err)
		}
		respondError(w, http.StatusInternalServerError, "Failed to enqueue task", err)
		return
	}
	utils.Info("Task enqueued", "task_id", taskID, "attempt", attempt, "queue", req.Queue, "asynq_id", info.ID)

	// Respond with execution info
	response := ExecuteTaskResponse{
		TaskID:   taskID,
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

	ctx := r.Context()
	tfTask, err := repo.GetTask(ctx, taskID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			respondError(w, http.StatusNotFound, "Task not found", nil)
		} else {
			respondError(w, http.StatusInternalServerError, "Failed to load task", err)
		}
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

	ctx := r.Context()
	var tasks []*db.TfTask
	var err error

	if parentTaskID != "" {
		tasks, err = repo.GetTasksByParentID(ctx, parentTaskID)
		if err == nil && status != "" {
			filtered := tasks[:0]
			for _, t := range tasks {
				if string(t.Status) == status {
					filtered = append(filtered, t)
				}
			}
			tasks = filtered
		}
	} else {
		tasks, err = repo.GetTasksByStatus(ctx, db.TaskStatus(status), 100)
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

	ctx := r.Context()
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

	ctx := r.Context()
	file, err := repo.GetTaskFile(ctx, taskID, fileName)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			respondError(w, http.StatusNotFound, "File not found", nil)
		} else {
			respondError(w, http.StatusInternalServerError, "Failed to load file", err)
		}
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

	ctx := r.Context()
	file, err := repo.GetTaskFile(ctx, taskID, fileName)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			respondError(w, http.StatusNotFound, "File not found", nil)
		} else {
			respondError(w, http.StatusInternalServerError, "Failed to load file", err)
		}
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
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(fileName)})
	if disposition == "" {
		disposition = "attachment"
	}
	w.Header().Set("Content-Disposition", disposition)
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
		Attempt:        t.Attempt,
		WorkerPod:      t.WorkerPod,
		Commands:       t.Commands,
		Logs:           t.Logs,
		ErrorMsg:       t.ErrorMsg,
		CreatedAt:      t.CreatedAt,
		UpdatedAt:      t.UpdatedAt,
		FinishedAt:     t.FinishedAt,
	}
}

func isQueueAvailable(queue string) bool {
	if cfg != nil && len(cfg.Asynq.Queues) > 0 {
		weight, ok := cfg.Asynq.Queues[queue]
		return ok && weight > 0
	}
	switch queue {
	case task.QueueCritical, task.QueueDefault, task.QueueLow:
		return true
	default:
		return false
	}
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst interface{}) error {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBodyBytes))
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return io.EOF
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var trailing interface{}
	if err := dec.Decode(&trailing); err != io.EOF {
		if err == nil {
			return fmt.Errorf("request body must contain a single JSON value")
		}
		return err
	}
	return nil
}

func decodeErrorStatus(err error) int {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusBadRequest
}

func respondError(w http.ResponseWriter, statusCode int, message string, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)

	response := ErrorResponse{
		Error: message,
	}
	// Avoid leaking internal details (SQL errors, paths, etc.) on 5xx responses.
	if err != nil && statusCode < http.StatusInternalServerError {
		response.Message = err.Error()
	}

	if encErr := json.NewEncoder(w).Encode(response); encErr != nil {
		utils.Error("Failed to encode error response", "error", encErr)
	}

	if err != nil {
		if statusCode >= http.StatusInternalServerError {
			utils.Error("API error", "message", message, "error", err)
		} else {
			utils.Warn("API error", "message", message, "error", err)
		}
	}
}
