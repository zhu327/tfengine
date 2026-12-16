package task

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"

	"github.com/hibiken/asynq"
	"github.com/zhu327/tfengine/internal/db"
	"github.com/zhu327/tfengine/internal/executor"
	"github.com/zhu327/tfengine/pkg/utils"
	"gorm.io/gorm"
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
func (p *Processor) ProcessTask(ctx context.Context, t *asynq.Task) (retErr error) {
	defer func() {
		if r := recover(); r != nil {
			utils.Error("Panic while processing task", "panic", r, "stack", string(debug.Stack()))
			retErr = fmt.Errorf("panic while processing task: %v", r)
		}
	}()

	// Parse payload
	payload, err := UnmarshalTaskPayload(t.Payload())
	if err != nil {
		// A malformed payload can never succeed on redelivery.
		return fmt.Errorf("%w: failed to unmarshal payload: %v", asynq.SkipRetry, err)
	}

	// Get task from database
	task, err := p.repo.GetTask(ctx, payload.TaskID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("%w: task %s not found: %v", asynq.SkipRetry, payload.TaskID, err)
		}
		return fmt.Errorf("failed to get task from database: %w", err)
	}

	utils.Info("Processing task",
		"task_id", payload.TaskID,
		"task_type", task.TaskType,
		"attempt", payload.Attempt)

	// Check if task is already completed or cancelled
	if task.Status == db.StatusSuccess || task.Status == db.StatusCancelled {
		utils.Info("Task already completed/cancelled, skipping", "task_id", payload.TaskID)
		return nil
	}

	// Execute the task. Claiming is atomic inside ExecuteTask; a concurrent or stale
	// message that fails to claim is simply skipped.
	claimed, err := p.launcher.ExecuteTask(ctx, task, payload.Attempt)
	if !claimed {
		if errors.Is(err, executor.ErrTaskAlreadyClaimed) {
			utils.Info("Task already claimed or superseded, skipping",
				"task_id", payload.TaskID, "attempt", payload.Attempt)
			return nil
		}
		// Failures before claiming have not executed Terraform and can be retried.
		return fmt.Errorf("failed to claim task: %w", err)
	}
	if err != nil {
		utils.Error("Task failed", "task_id", payload.TaskID, "attempt", payload.Attempt, "error", err)
		if errors.Is(err, executor.ErrStatusUpdateFailed) {
			// The database still shows the task as running. Retry so lease recovery
			// can reconcile it instead of silently archiving the message.
			return fmt.Errorf("task status persistence failed: %w", err)
		}
		if task.TaskType == db.TaskTypeApply || task.TaskType == db.TaskTypeDestroy ||
			errors.Is(err, executor.ErrNonRetryable) {
			// Never automatically replay a mutation after execution started, including
			// legacy queue messages that were enqueued with a non-zero retry count.
			return fmt.Errorf("%w: %v", asynq.SkipRetry, err)
		}
		return fmt.Errorf("task execution failed: %w", err)
	}

	utils.Info("Task completed successfully", "task_id", payload.TaskID, "attempt", payload.Attempt)
	return nil
}

// GetMaxRetry returns the maximum retry count for a task type
func GetMaxRetry(taskType db.TaskType) int {
	switch taskType {
	case db.TaskTypePlan:
		return 3
	case db.TaskTypeApply, db.TaskTypeDestroy, db.TaskTypeDiscovery:
		// Mutating operations use retries for pre-claim failures and lease recovery;
		// ProcessTask returns SkipRetry once execution has started.
		return 3
	default:
		return 0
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
