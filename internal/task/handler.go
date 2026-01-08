package task

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/hibiken/asynq"
	"github.com/zhu327/tfengine/internal/db"
	"github.com/zhu327/tfengine/pkg/utils"
)

// Handler handles Asynq task routing
type Handler struct {
	processor *Processor
}

// NewHandler creates a new task handler
func NewHandler(processor *Processor) *Handler {
	return &Handler{
		processor: processor,
	}
}

// HandleTask routes tasks to the appropriate processor
func (h *Handler) HandleTask(ctx context.Context, t *asynq.Task) error {
	switch t.Type() {
	case TaskTypeName:
		return h.processor.ProcessTask(ctx, t)
	default:
		return fmt.Errorf("unknown task type: %s", t.Type())
	}
}

// EnqueueTask enqueues a terraform task
func EnqueueTask(
	client *asynq.Client,
	payload *TaskPayload,
	queue string,
	taskType db.TaskType,
) (*asynq.TaskInfo, error) {
	// Marshal payload
	data, err := payload.Marshal()
	if err != nil {
		return nil, fmt.Errorf("failed to marshal payload: %w", err)
	}

	// Create task
	task := asynq.NewTask(TaskTypeName, data)

	// Set task options
	opts := []asynq.Option{
		asynq.Queue(queue),
		asynq.MaxRetry(GetMaxRetry(taskType)),
		asynq.Timeout(30 * time.Minute), // 30 minute timeout per task
		asynq.Retention(24 * time.Hour), // Keep completed tasks for 24 hours
	}

	// Enqueue task
	info, err := client.Enqueue(task, opts...)
	if err != nil {
		return nil, fmt.Errorf("failed to enqueue task: %w", err)
	}

	utils.Info("Enqueued task",
		"task_id", payload.TaskID,
		"queue", queue,
		"asynq_id", info.ID)
	return info, nil
}

// NewAsynqServer creates a new Asynq server
func NewAsynqServer(
	redisAddr string,
	concurrency int,
	queues map[string]int,
	shutdownTimeout time.Duration,
	handler *Handler,
) *asynq.Server {
	srv := asynq.NewServer(
		asynq.RedisClientOpt{Addr: redisAddr},
		asynq.Config{
			Concurrency:     concurrency,
			Queues:          queues,
			ShutdownTimeout: shutdownTimeout,
			ErrorHandler: asynq.ErrorHandlerFunc(func(ctx context.Context, task *asynq.Task, err error) {
				utils.Error("Task failed", "task_type", task.Type(), "error", err)
			}),
			Logger: &AsynqLogger{},
		},
	)
	return srv
}

// AsynqLogger implements asynq.Logger interface
type AsynqLogger struct{}

func (l *AsynqLogger) Debug(args ...interface{}) {
	utils.Debug(fmt.Sprint(args...))
}

func (l *AsynqLogger) Info(args ...interface{}) {
	utils.Info(fmt.Sprint(args...))
}

func (l *AsynqLogger) Warn(args ...interface{}) {
	utils.Warn(fmt.Sprint(args...))
}

func (l *AsynqLogger) Error(args ...interface{}) {
	utils.Error(fmt.Sprint(args...))
}

func (l *AsynqLogger) Fatal(args ...interface{}) {
	utils.Error(fmt.Sprint(args...))
	os.Exit(1)
}
