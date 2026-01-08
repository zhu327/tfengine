package task

import (
	"context"
	"fmt"

	"github.com/hibiken/asynq"
	"github.com/zhu327/tfengine/internal/db"
	"github.com/zhu327/tfengine/internal/executor"
	"github.com/zhu327/tfengine/pkg/utils"
)

// Processor handles task processing
type Processor struct {
	launcher *executor.Launcher
	repo     *db.Repository
}

// NewProcessor creates a new task processor
func NewProcessor(launcher *executor.Launcher, repo *db.Repository) *Processor {
	return &Processor{
		launcher: launcher,
		repo:     repo,
	}
}

// ProcessTask processes a terraform task
func (p *Processor) ProcessTask(ctx context.Context, t *asynq.Task) error {
	// Parse payload
	payload, err := UnmarshalTaskPayload(t.Payload())
	if err != nil {
		return fmt.Errorf("failed to unmarshal payload: %w", err)
	}

	// Get task from database
	task, err := p.repo.GetTask(ctx, payload.TaskID)
	if err != nil {
		return fmt.Errorf("failed to get task from database: %w", err)
	}

	utils.Info("Processing task", "task_id", payload.TaskID, "task_type", task.TaskType)

	// Check if task is already completed or cancelled
	if task.Status == db.StatusSuccess || task.Status == db.StatusCancelled {
		utils.Info("Task already completed/cancelled, skipping", "task_id", payload.TaskID)
		return nil
	}

	// Execute the task
	if err := p.launcher.ExecuteTask(ctx, task); err != nil {
		utils.Error("Task failed", "task_id", payload.TaskID, "error", err)
		return fmt.Errorf("task execution failed: %w", err)
	}

	utils.Info("Task completed successfully", "task_id", payload.TaskID)
	return nil
}

// GetMaxRetry returns the maximum retry count for a task type
func GetMaxRetry(taskType db.TaskType) int {
	switch taskType {
	case db.TaskTypePlan:
		return 3
	case db.TaskTypeApply:
		return 3
	case db.TaskTypeDestroy:
		return 2
	case db.TaskTypeDiscovery:
		return 3
	default:
		return 1
	}
}

// GetRetryDelay returns the retry delay for a task type
func GetRetryDelay(taskType db.TaskType) int {
	// Return delay in seconds
	switch taskType {
	case db.TaskTypePlan:
		return 30
	case db.TaskTypeApply:
		return 60
	case db.TaskTypeDestroy:
		return 60
	case db.TaskTypeDiscovery:
		return 30
	default:
		return 30
	}
}
