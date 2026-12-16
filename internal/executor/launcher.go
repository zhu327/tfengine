package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	tfexec "github.com/hashicorp/terraform-exec/tfexec"
	tfjson "github.com/hashicorp/terraform-json"
	"github.com/zhu327/tfengine/internal/db"
	"github.com/zhu327/tfengine/internal/provider"
	"github.com/zhu327/tfengine/pkg/utils"
	"gorm.io/gorm"
)

var (
	// ErrTaskAlreadyClaimed is returned when another attempt/message already owns the task.
	ErrTaskAlreadyClaimed = errors.New("task already claimed or superseded")
	// ErrNonRetryable marks deterministic validation errors that should not be auto-retried.
	ErrNonRetryable = errors.New("non-retryable task error")
	// ErrStatusUpdateFailed marks failures to persist a task's final state. The caller
	// should retry so reconciliation can resolve the still-running task.
	ErrStatusUpdateFailed = errors.New("task status update failed")
)

// Launcher orchestrates terraform execution
type Launcher struct {
	tfExecutor       *TerraformExecutor
	workspaceManager *WorkspaceManager
	credInjector     *provider.CredentialInjector
	collector        *ArtifactCollector
	repo             *db.Repository
	workerPodName    string
	allowDirectApply bool
}

// NewLauncher creates a new launcher
func NewLauncher(
	tfExecutor *TerraformExecutor,
	workspaceManager *WorkspaceManager,
	credInjector *provider.CredentialInjector,
	collector *ArtifactCollector,
	repo *db.Repository,
	allowDirectApply bool,
) *Launcher {
	// Get worker pod name from environment or hostname
	workerPodName := os.Getenv("HOSTNAME")
	if workerPodName == "" {
		workerPodName = "unknown"
	}
	if len(workerPodName) > 255 {
		workerPodName = workerPodName[:255]
	}

	return &Launcher{
		tfExecutor:       tfExecutor,
		workspaceManager: workspaceManager,
		credInjector:     credInjector,
		collector:        collector,
		repo:             repo,
		workerPodName:    workerPodName,
		allowDirectApply: allowDirectApply,
	}
}

func persistContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
}

func isMutatingTaskType(taskType db.TaskType) bool {
	return taskType == db.TaskTypeApply || taskType == db.TaskTypeDestroy
}

// ExecuteTask executes a terraform task. The boolean result reports whether this
// worker claimed the task attempt; errors before claiming are retryable transport errors.
func (l *Launcher) ExecuteTask(ctx context.Context, task *db.TfTask, attempt int) (claimed bool, retErr error) {
	claim, err := l.repo.ClaimTask(ctx, task.ID, attempt, l.workerPodName)
	if err != nil {
		return false, fmt.Errorf("failed to claim task: %w", err)
	}
	if !claim.Claimed {
		return false, ErrTaskAlreadyClaimed
	}
	claimed = true
	attempt = claim.Attempt
	claimToken := claim.ClaimToken

	if claim.Recovered && isMutatingTaskType(task.TaskType) {
		return true, l.failRecoveredMutatingTask(ctx, task, attempt, claimToken)
	}

	// Convert panics after claiming into a normal failed status so tasks never remain stuck in running.
	defer func() {
		if r := recover(); r != nil {
			utils.Error("Panic while executing task",
				"panic", r,
				"stack", string(debug.Stack()),
				"task_id", task.ID,
				"attempt", attempt)
			panicErr := fmt.Errorf("panic while executing task: %v", r)
			if updateErr := l.updateStatus(ctx, task.ID, attempt, claimToken, db.StatusFailed, panicErr.Error()); updateErr != nil {
				utils.Error("Failed to update task status after panic",
					"error", updateErr, "task_id", task.ID, "attempt", attempt)
				retErr = fmt.Errorf("%w: %v", ErrStatusUpdateFailed, panicErr)
				return
			}
			retErr = panicErr
		}
	}()

	// Execute based on task type
	var execErr error
	switch task.TaskType {
	case db.TaskTypePlan:
		execErr = l.executePlan(ctx, task, attempt, claimToken)
	case db.TaskTypeApply:
		execErr = l.executeApply(ctx, task, attempt, claimToken)
	case db.TaskTypeDestroy:
		execErr = l.executeDestroy(ctx, task, attempt, claimToken)
	case db.TaskTypeDiscovery:
		execErr = l.executeDiscovery(ctx, task, attempt, claimToken)
	default:
		execErr = fmt.Errorf("%w: unsupported task type: %s", ErrNonRetryable, task.TaskType)
	}

	// Update final status.
	if execErr != nil {
		if updateErr := l.updateStatus(ctx, task.ID, attempt, claimToken, db.StatusFailed, execErr.Error()); updateErr != nil {
			utils.Error("Failed to update task status", "error", updateErr, "task_id", task.ID, "attempt", attempt)
			return true, fmt.Errorf(
				"%w: %v (failed to persist failure status: %v)",
				ErrStatusUpdateFailed,
				execErr,
				updateErr,
			)
		}
		// Don't cleanup workspace on failure - keep it for debugging
		return true, execErr
	}

	if err := l.updateStatus(ctx, task.ID, attempt, claimToken, db.StatusSuccess, ""); err != nil {
		return true, fmt.Errorf("%w: failed to update task status: %v", ErrStatusUpdateFailed, err)
	}

	// Cleanup this claim's workspace after successful completion.
	// Files have been saved to database by this point.
	workspaceID := WorkspaceID(task.ID, attempt, claimToken)
	if cleanupErr := l.workspaceManager.CleanupWorkspace(workspaceID); cleanupErr != nil {
		utils.Error("Failed to cleanup workspace", "error", cleanupErr, "task_id", task.ID)
		// Don't return error - task was successful, cleanup is just housekeeping
	} else {
		utils.Info("Workspace cleaned up", "task_id", task.ID)
	}
	// Earlier attempts' local workspaces on this host are obsolete now that
	// this attempt's artifacts are persisted.
	l.workspaceManager.CleanupPriorAttemptWorkspaces(task.ID, attempt)

	return true, nil
}

func (l *Launcher) failRecoveredMutatingTask(
	ctx context.Context,
	task *db.TfTask,
	attempt int,
	claimToken string,
) error {
	const message = "previous worker lost its lease after claiming this task; execution outcome is unknown; " +
		"inspect the infrastructure and create a new task from the latest confirmed state"

	// If a previous claim of this attempt ran on this host, preserve its
	// unsaved local artifacts before failing. Workspaces are per-claim, so
	// scan this task's directories (newest first) for one with files.
	for _, workDir := range l.workspaceManager.FindWorkspacePaths(task.ID) {
		if info, err := os.Stat(workDir); err != nil || !info.IsDir() {
			continue
		}
		files, err := l.workspaceManager.CollectFiles(workDir)
		if err != nil || len(files) == 0 {
			continue
		}
		l.collectBestEffort(ctx, task.ID, attempt, claimToken, workDir)
		break
	}
	if err := l.updateStatus(ctx, task.ID, attempt, claimToken, db.StatusFailed, message); err != nil {
		return fmt.Errorf("%w: %s (failed to persist recovery status: %v)", ErrStatusUpdateFailed, message, err)
	}
	return fmt.Errorf("%w: %s", ErrNonRetryable, message)
}

func (l *Launcher) updateStatus(
	ctx context.Context,
	taskID string,
	attempt int,
	claimToken string,
	status db.TaskStatus,
	errorMsg string,
) error {
	updateCtx, cancel := persistContext(ctx)
	defer cancel()
	return l.repo.UpdateTaskStatusForClaim(updateCtx, taskID, attempt, claimToken, status, errorMsg)
}

// prepareTaskWorkspace centralizes workspace restoration rules for all task types.
// workspaceID is this claim's unique directory (see WorkspaceID).
func (l *Launcher) prepareTaskWorkspace(ctx context.Context, task *db.TfTask, workspaceID string) (string, error) {
	// Discovery is read-only and should always start from the current template.
	if task.TaskType == db.TaskTypeDiscovery {
		return l.prepareTemplateWorkspace(task, workspaceID)
	}

	// Preserve only the latest local Terraform state. If artifact persistence failed
	// after a partial apply/destroy, this may be the only copy of the new state.
	localStates, err := l.localStateFiles(task.ID)
	if err != nil {
		return "", fmt.Errorf("failed to snapshot local Terraform state: %w", err)
	}

	files, err := l.repo.GetTaskFiles(ctx, task.ID)
	if err != nil {
		return "", fmt.Errorf("failed to check existing task artifacts: %w", err)
	}
	var workDir string
	if len(files) > 0 {
		workDir, err = l.workspaceManager.PrepareEmptyWorkspace(workspaceID)
		if err != nil {
			return "", fmt.Errorf("failed to prepare empty workspace: %w", err)
		}
		if err := l.restoreFiles(workDir, files); err != nil {
			return "", err
		}
		utils.Info("Restored workspace from previous attempt artifacts",
			"task_id", task.ID, "files", len(files))
	} else {
		switch task.TaskType {
		case db.TaskTypePlan:
			if task.ParentTaskID == "" {
				workDir, err = l.prepareTemplateWorkspace(task, workspaceID)
			} else {
				var parent *db.TfTask
				parent, err = l.getValidatedParent(ctx, task)
				if err != nil {
					return "", err
				}
				if parent.TaskType == db.TaskTypeDiscovery {
					return "", fmt.Errorf("%w: plan parent task %s is a DISCOVERY task and has no state to carry forward", ErrNonRetryable, parent.ID)
				}
				if parent.Status != db.StatusSuccess && parent.Status != db.StatusFailed {
					return "", fmt.Errorf("%w: plan parent task %s has not finished (status: %s)", ErrNonRetryable, parent.ID, parent.Status)
				}
				workDir, err = l.prepareTemplateWorkspace(task, workspaceID)
				if err == nil {
					// Use the current task's template, but carry forward the parent's state.
					err = l.restoreParentStateFiles(ctx, task.ParentTaskID, workDir)
				}
			}

		case db.TaskTypeApply:
			if task.ParentTaskID == "" {
				if !l.allowDirectApply {
					return "", fmt.Errorf("%w: apply task requires parent_task_id referencing a successful plan", ErrNonRetryable)
				}
				utils.Warn("Apply task creating workspace from template (direct apply enabled)", "task_id", task.ID)
				workDir, err = l.prepareTemplateWorkspace(task, workspaceID)
			} else {
				var parent *db.TfTask
				parent, err = l.getValidatedParent(ctx, task)
				if err != nil {
					return "", err
				}
				if parent.TaskType != db.TaskTypePlan {
					return "", fmt.Errorf("%w: apply parent task must be PLAN, got %s", ErrNonRetryable, parent.TaskType)
				}
				if parent.Status != db.StatusSuccess {
					return "", fmt.Errorf("%w: apply parent plan %s is not successful (status: %s)", ErrNonRetryable, parent.ID, parent.Status)
				}
				workDir, err = l.restoreParentWorkspace(ctx, task, workspaceID)
				if err == nil && !l.workspaceManager.FileExists(workDir, "tf.plan") {
					return "", fmt.Errorf("%w: parent plan task %s has no tf.plan artifact", ErrNonRetryable, parent.ID)
				}
			}

		case db.TaskTypeDestroy:
			if task.ParentTaskID == "" {
				return "", fmt.Errorf("%w: destroy task must specify ParentTaskID to reference the apply task", ErrNonRetryable)
			}
			var parent *db.TfTask
			parent, err = l.getValidatedParent(ctx, task)
			if err != nil {
				return "", err
			}
			if parent.TaskType != db.TaskTypeApply && parent.TaskType != db.TaskTypeDestroy {
				return "", fmt.Errorf("%w: destroy parent task must be APPLY or DESTROY, got %s", ErrNonRetryable, parent.TaskType)
			}
			// Destroying from a still-running/queued parent would race the
			// parent's own execution; a failed parent is allowed because its
			// partially-created resources are exactly what destroy must clean up.
			if parent.Status != db.StatusSuccess && parent.Status != db.StatusFailed {
				return "", fmt.Errorf("%w: destroy parent task %s has not finished (status: %s)", ErrNonRetryable, parent.ID, parent.Status)
			}
			workDir, err = l.restoreParentWorkspace(ctx, task, workspaceID)
			if err == nil {
				var states map[string][]byte
				states, err = stateFilesInDir(workDir)
				if err == nil && len(primaryStateFiles(states)) == 0 {
					err = fmt.Errorf("%w: parent task %s has no Terraform state artifact", ErrNonRetryable, parent.ID)
				}
			}

		default:
			return "", fmt.Errorf("%w: unsupported task type: %s", ErrNonRetryable, task.TaskType)
		}
	}
	if err != nil {
		return "", err
	}

	if err := l.restoreStateFiles(workDir, localStates); err != nil {
		return "", fmt.Errorf("failed to restore latest local Terraform state: %w", err)
	}
	return workDir, nil
}

func (l *Launcher) prepareTemplateWorkspace(task *db.TfTask, workspaceID string) (string, error) {
	workDir, err := l.workspaceManager.PrepareWorkspace(workspaceID, task.TemplateDir)
	if err != nil {
		return "", fmt.Errorf("failed to prepare workspace: %w", err)
	}
	if len(task.Variables) > 0 {
		if err := l.workspaceManager.WriteVarsFile(workDir, task.Variables); err != nil {
			return "", fmt.Errorf("failed to write vars file: %w", err)
		}
	}
	return workDir, nil
}

func (l *Launcher) getValidatedParent(ctx context.Context, task *db.TfTask) (*db.TfTask, error) {
	parent, err := l.repo.GetTask(ctx, task.ParentTaskID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("%w: parent task %s not found: %w", ErrNonRetryable, task.ParentTaskID, err)
		}
		return nil, fmt.Errorf("failed to load parent task %s: %w", task.ParentTaskID, err)
	}
	if parent.CloudAccountID != task.CloudAccountID {
		return nil, fmt.Errorf("%w: parent task %s cloud account %s does not match task cloud account %s",
			ErrNonRetryable, parent.ID, parent.CloudAccountID, task.CloudAccountID)
	}
	return parent, nil
}

func (l *Launcher) restoreParentWorkspace(ctx context.Context, task *db.TfTask, workspaceID string) (string, error) {
	workDir, err := l.workspaceManager.PrepareEmptyWorkspace(workspaceID)
	if err != nil {
		return "", fmt.Errorf("failed to prepare empty workspace: %w", err)
	}
	if err := l.collector.RestoreAllFiles(ctx, task.ParentTaskID, workDir); err != nil {
		return "", fmt.Errorf("failed to restore files from parent task: %w", err)
	}
	return workDir, nil
}

func (l *Launcher) restoreParentStateFiles(ctx context.Context, parentTaskID, workDir string) error {
	files, err := l.repo.GetTaskFiles(ctx, parentTaskID)
	if err != nil {
		return fmt.Errorf("failed to load parent task files: %w", err)
	}
	for _, file := range files {
		if !isTerraformStateFile(file.FileName, file.Content) {
			continue
		}
		if err := l.workspaceManager.RestoreFile(workDir, file.FileName, file.Content); err != nil {
			return fmt.Errorf("failed to restore parent state file %s: %w", file.FileName, err)
		}
	}
	return nil
}

func (l *Launcher) restoreFiles(workDir string, files []*db.TfTaskFile) error {
	for _, file := range files {
		if err := l.workspaceManager.RestoreFile(workDir, file.FileName, file.Content); err != nil {
			return fmt.Errorf("failed to restore file %s: %w", file.FileName, err)
		}
	}
	return nil
}

func (l *Launcher) restoreStateFiles(workDir string, states map[string][]byte) error {
	for name, content := range states {
		if err := l.workspaceManager.RestoreFile(workDir, name, content); err != nil {
			return fmt.Errorf("failed to restore state file %s: %w", name, err)
		}
	}
	return nil
}

// localStateFiles returns the newest local state found in any previous
// claim's workspace for this task on this host (workspaces are per-claim, so
// scan newest-first and take the first directory that has state).
func (l *Launcher) localStateFiles(taskID string) (map[string][]byte, error) {
	for _, workDir := range l.workspaceManager.FindWorkspacePaths(taskID) {
		states, err := stateFilesInDir(workDir)
		if err != nil {
			return nil, err
		}
		if len(states) > 0 {
			return states, nil
		}
	}
	return nil, nil
}

// removeStateFiles deletes Terraform state files from a workspace. Used for
// DISCOVERY, whose state is excluded from database artifacts but must not be
// left on disk after a failed run either.
func removeStateFiles(workDir string) {
	states, err := stateFilesInDir(workDir)
	if err != nil {
		utils.Warn("Failed to inspect discovery workspace state for cleanup", "error", err, "work_dir", workDir)
		return
	}
	for name := range states {
		p := filepath.Join(workDir, name)
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			utils.Warn("Failed to remove discovery state file", "error", err, "path", p)
		}
	}
}

func stateFilesInDir(dir string) (map[string][]byte, error) {
	info, err := os.Stat(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	if !info.IsDir() {
		return nil, nil
	}
	files, err := utils.ReadFilesInDir(dir, []string{".terraform"})
	if err != nil {
		return nil, err
	}
	states := make(map[string][]byte)
	for name, content := range files {
		if isTerraformStateFile(name, content) {
			states[name] = content
		}
	}
	return states, nil
}

func isTerraformStateFile(fileName string, content []byte) bool {
	lower := strings.ToLower(fileName)
	if strings.HasSuffix(lower, ".tfstate") || strings.HasSuffix(lower, ".tfstate.backup") {
		return true
	}
	var state struct {
		Version          int    `json:"version"`
		TerraformVersion string `json:"terraform_version"`
		Lineage          string `json:"lineage"`
	}
	if json.Unmarshal(content, &state) != nil {
		return false
	}
	return state.Version > 0 && state.TerraformVersion != "" && state.Lineage != ""
}

func stateFilesEqual(a, b map[string][]byte) bool {
	if len(a) != len(b) {
		return false
	}
	for name, content := range a {
		other, ok := b[name]
		if !ok || !bytes.Equal(content, other) {
			return false
		}
	}
	return true
}

func primaryStateFiles(states map[string][]byte) map[string][]byte {
	primary := make(map[string][]byte, len(states))
	for name, content := range states {
		if strings.HasSuffix(strings.ToLower(name), ".backup") {
			continue
		}
		primary[name] = content
	}
	return primary
}

func (l *Launcher) parentStateFiles(ctx context.Context, parentTaskID string) (map[string][]byte, error) {
	files, err := l.repo.GetTaskFiles(ctx, parentTaskID)
	if err != nil {
		return nil, fmt.Errorf("failed to load parent task files: %w", err)
	}
	states := make(map[string][]byte)
	for _, file := range files {
		if isTerraformStateFile(file.FileName, file.Content) {
			states[file.FileName] = file.Content
		}
	}
	return states, nil
}

func (l *Launcher) ensureApplyPlanCurrent(ctx context.Context, task *db.TfTask, workDir string) error {
	if task.ParentTaskID == "" {
		return nil
	}
	parentStates, err := l.parentStateFiles(ctx, task.ParentTaskID)
	if err != nil {
		return err
	}
	currentStates, err := stateFilesInDir(workDir)
	if err != nil {
		return fmt.Errorf("failed to inspect current Terraform state: %w", err)
	}
	if !stateFilesEqual(primaryStateFiles(parentStates), primaryStateFiles(currentStates)) {
		return fmt.Errorf(
			"%w: Terraform state changed since parent plan %s; create a new PLAN task from the latest state instead of retrying this APPLY",
			ErrNonRetryable,
			task.ParentTaskID,
		)
	}
	return nil
}

func isDiscoveryExcludedArtifact(fileName string, content []byte) bool {
	lower := strings.ToLower(fileName)
	if lower == "tf.plan" {
		return true
	}
	return strings.HasSuffix(lower, ".tfstate") ||
		strings.HasSuffix(lower, ".tfstate.backup") ||
		isTerraformStateFile(fileName, content)
}

type artifactSaveFunc func(ctx context.Context, taskID string, attempt int, claimToken, workDir string) error

func (l *Launcher) saveArtifacts(ctx context.Context, taskID string, attempt int, claimToken, workDir string) error {
	saveCtx, cancel := persistContext(ctx)
	defer cancel()
	return l.collector.CollectAndSave(saveCtx, taskID, attempt, claimToken, workDir)
}

func (l *Launcher) saveDiscoveryArtifacts(
	ctx context.Context,
	taskID string,
	attempt int,
	claimToken, workDir string,
) error {
	saveCtx, cancel := persistContext(ctx)
	defer cancel()
	return l.collector.CollectAndSaveFiltered(
		saveCtx,
		taskID,
		attempt,
		claimToken,
		workDir,
		isDiscoveryExcludedArtifact,
	)
}

func (l *Launcher) collectBestEffortWith(
	ctx context.Context,
	taskID string,
	attempt int,
	claimToken string,
	workDir string,
	save artifactSaveFunc,
) {
	if workDir == "" {
		return
	}
	if err := save(ctx, taskID, attempt, claimToken, workDir); err != nil {
		utils.Warn("Failed to collect artifacts after task error",
			"error", err, "task_id", taskID, "attempt", attempt)
	}
}

func (l *Launcher) collectBestEffort(ctx context.Context, taskID string, attempt int, claimToken, workDir string) {
	l.collectBestEffortWith(ctx, taskID, attempt, claimToken, workDir, l.saveArtifacts)
}

func (l *Launcher) collectDiscoveryBestEffort(
	ctx context.Context,
	taskID string,
	attempt int,
	claimToken, workDir string,
) {
	l.collectBestEffortWith(ctx, taskID, attempt, claimToken, workDir, l.saveDiscoveryArtifacts)
}

func providerTypeFromTemplateDir(templateDir string) string {
	// Clean first so "./execution/aws/ec2" yields "aws", not "execution".
	parts := strings.Split(path.Clean(filepath.ToSlash(templateDir)), "/")
	if len(parts) >= 2 && parts[1] != "" && parts[1] != "." {
		return parts[1]
	}
	return "aws"
}

func (l *Launcher) configureTerraform(
	ctx context.Context,
	task *db.TfTask,
	workDir string,
) (*tfexec.Terraform, func(), error) {
	tf, err := l.tfExecutor.NewTerraform(workDir)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to initialize terraform: %w", err)
	}

	homeDir, err := os.MkdirTemp("", "tfengine-home-")
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create isolated HOME directory: %w", err)
	}
	cleanup := func() { _ = os.RemoveAll(homeDir) }
	if err := l.credInjector.InjectCredentials(
		ctx,
		tf,
		task.CloudAccountID,
		homeDir,
		providerTypeFromTemplateDir(task.TemplateDir),
	); err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("failed to inject credentials: %w", err)
	}
	return tf, cleanup, nil
}

// executePlan executes a PLAN task
func (l *Launcher) executePlan(ctx context.Context, task *db.TfTask, attempt int, claimToken string) (retErr error) {
	workDir, err := l.prepareTaskWorkspace(ctx, task, WorkspaceID(task.ID, attempt, claimToken))
	if err != nil {
		return err
	}
	defer func() {
		if retErr != nil {
			l.collectBestEffort(ctx, task.ID, attempt, claimToken, workDir)
		}
	}()

	// Initialize terraform
	tf, cleanup, err := l.configureTerraform(ctx, task, workDir)
	if err != nil {
		return err
	}
	defer cleanup()

	// Run init
	utils.Info("Running terraform init", "task_id", task.ID)
	initOutput, err := l.tfExecutor.Init(ctx, tf)
	if err != nil {
		l.appendLogs(ctx, task.ID, attempt, claimToken, initOutput)
		return fmt.Errorf("init failed: %w", err)
	}
	l.appendLogs(ctx, task.ID, attempt, claimToken, initOutput)

	// Run plan
	utils.Info("Running terraform plan", "task_id", task.ID)
	planOutput, err := l.tfExecutor.Plan(ctx, tf, "tf.plan")
	if err != nil {
		l.appendLogs(ctx, task.ID, attempt, claimToken, planOutput)
		return fmt.Errorf("plan failed: %w", err)
	}
	l.appendLogs(ctx, task.ID, attempt, claimToken, planOutput)

	// Collect and save artifacts
	if err := l.saveArtifacts(ctx, task.ID, attempt, claimToken, workDir); err != nil {
		return fmt.Errorf("failed to collect artifacts: %w", err)
	}

	return nil
}

// executeApply executes an APPLY task
func (l *Launcher) executeApply(ctx context.Context, task *db.TfTask, attempt int, claimToken string) (retErr error) {
	workDir, err := l.prepareTaskWorkspace(ctx, task, WorkspaceID(task.ID, attempt, claimToken))
	if err != nil {
		return err
	}
	defer func() {
		if retErr != nil {
			l.collectBestEffort(ctx, task.ID, attempt, claimToken, workDir)
		}
	}()

	// A saved plan is bound to the state it was created from. Never replay it after
	// a partial apply changed the state; require a fresh PLAN instead.
	if err := l.ensureApplyPlanCurrent(ctx, task, workDir); err != nil {
		return err
	}

	// Initialize terraform
	tf, cleanup, err := l.configureTerraform(ctx, task, workDir)
	if err != nil {
		return err
	}
	defer cleanup()

	// Run init
	utils.Info("Running terraform init", "task_id", task.ID)
	initOutput, err := l.tfExecutor.Init(ctx, tf)
	if err != nil {
		l.appendLogs(ctx, task.ID, attempt, claimToken, initOutput)
		return fmt.Errorf("init failed: %w", err)
	}
	l.appendLogs(ctx, task.ID, attempt, claimToken, initOutput)

	// Run apply
	utils.Info("Running terraform apply", "task_id", task.ID)
	planFile := ""
	if l.workspaceManager.FileExists(workDir, "tf.plan") {
		planFile = "tf.plan"
		utils.Info("Using plan file for apply", "task_id", task.ID, "plan_file", planFile)
	}
	applyOutput, err := l.tfExecutor.Apply(ctx, tf, planFile)
	if err != nil {
		l.appendLogs(ctx, task.ID, attempt, claimToken, applyOutput)
		return fmt.Errorf("apply failed: %w", err)
	}
	l.appendLogs(ctx, task.ID, attempt, claimToken, applyOutput)

	// Collect and save artifacts
	if err := l.saveArtifacts(ctx, task.ID, attempt, claimToken, workDir); err != nil {
		return fmt.Errorf("failed to collect artifacts: %w", err)
	}

	return nil
}

// executeDestroy executes a DESTROY task
func (l *Launcher) executeDestroy(ctx context.Context, task *db.TfTask, attempt int, claimToken string) (retErr error) {
	workDir, err := l.prepareTaskWorkspace(ctx, task, WorkspaceID(task.ID, attempt, claimToken))
	if err != nil {
		return err
	}
	defer func() {
		if retErr != nil {
			l.collectBestEffort(ctx, task.ID, attempt, claimToken, workDir)
		}
	}()

	// Initialize terraform
	tf, cleanup, err := l.configureTerraform(ctx, task, workDir)
	if err != nil {
		return err
	}
	defer cleanup()

	// Run init
	utils.Info("Running terraform init", "task_id", task.ID)
	initOutput, err := l.tfExecutor.Init(ctx, tf)
	if err != nil {
		l.appendLogs(ctx, task.ID, attempt, claimToken, initOutput)
		return fmt.Errorf("init failed: %w", err)
	}
	l.appendLogs(ctx, task.ID, attempt, claimToken, initOutput)

	// Run destroy
	utils.Info("Running terraform destroy", "task_id", task.ID)
	destroyOutput, err := l.tfExecutor.Destroy(ctx, tf)
	if err != nil {
		l.appendLogs(ctx, task.ID, attempt, claimToken, destroyOutput)
		return fmt.Errorf("destroy failed: %w", err)
	}
	l.appendLogs(ctx, task.ID, attempt, claimToken, destroyOutput)

	// Collect and save artifacts
	if err := l.saveArtifacts(ctx, task.ID, attempt, claimToken, workDir); err != nil {
		return fmt.Errorf("failed to collect artifacts: %w", err)
	}

	return nil
}

// executeDiscovery executes a DISCOVERY task.
// Discovery tasks use data sources to query cloud provider resources
// and output the results as structured data for consumption.
func (l *Launcher) executeDiscovery(
	ctx context.Context,
	task *db.TfTask,
	attempt int,
	claimToken string,
) (retErr error) {
	workDir, err := l.prepareTaskWorkspace(ctx, task, WorkspaceID(task.ID, attempt, claimToken))
	if err != nil {
		return err
	}
	defer func() {
		if retErr != nil {
			l.collectDiscoveryBestEffort(ctx, task.ID, attempt, claimToken, workDir)
			// Discovery state is excluded from artifacts; do not leave it
			// (it may embed sensitive outputs) on disk after a failure.
			removeStateFiles(workDir)
		}
	}()

	// Discovery must never start from a template-provided state, which could cause
	// Terraform to destroy resources that are absent from the data-only configuration.
	states, err := stateFilesInDir(workDir)
	if err != nil {
		return fmt.Errorf("failed to inspect discovery workspace state: %w", err)
	}
	if len(states) > 0 {
		return fmt.Errorf("%w: discovery template must not include Terraform state files", ErrNonRetryable)
	}

	// Initialize terraform
	tf, cleanup, err := l.configureTerraform(ctx, task, workDir)
	if err != nil {
		return err
	}
	defer cleanup()

	// Run init
	utils.Info("Running terraform init", "task_id", task.ID)
	initOutput, err := l.tfExecutor.Init(ctx, tf)
	if err != nil {
		l.appendLogs(ctx, task.ID, attempt, claimToken, initOutput)
		return fmt.Errorf("init failed: %w", err)
	}
	l.appendLogs(ctx, task.ID, attempt, claimToken, initOutput)

	// Plan first and inspect every resource change before applying anything.
	utils.Info("Running terraform plan for discovery", "task_id", task.ID)
	planOutput, err := l.tfExecutor.Plan(ctx, tf, "tf.plan")
	if err != nil {
		l.appendLogs(ctx, task.ID, attempt, claimToken, planOutput)
		return fmt.Errorf("plan failed: %w", err)
	}
	l.appendLogs(ctx, task.ID, attempt, claimToken, planOutput)

	plan, err := l.tfExecutor.ShowPlan(ctx, tf, "tf.plan")
	if err != nil {
		return fmt.Errorf("failed to inspect discovery plan: %w", err)
	}
	if err := validateDiscoveryPlan(plan); err != nil {
		return fmt.Errorf("%w: %v", ErrNonRetryable, err)
	}

	// Apply only the validated plan.
	utils.Info("Running terraform apply for discovery", "task_id", task.ID)
	applyOutput, err := l.tfExecutor.Apply(ctx, tf, "tf.plan")
	if err != nil {
		l.appendLogs(ctx, task.ID, attempt, claimToken, applyOutput)
		return fmt.Errorf("apply failed: %w", err)
	}
	l.appendLogs(ctx, task.ID, attempt, claimToken, applyOutput)

	// Run output to get the discovered data
	utils.Info("Running terraform output", "task_id", task.ID)
	outputs, outputLogs, err := l.tfExecutor.Output(ctx, tf)
	if err != nil {
		l.appendLogs(ctx, task.ID, attempt, claimToken, outputLogs)
		return fmt.Errorf("output failed: %w", err)
	}
	l.appendLogs(ctx, task.ID, attempt, claimToken, outputLogs)

	// Save outputs as result.json (sensitive values are redacted by TerraformExecutor.Output)
	resultFile := filepath.Join(workDir, "result.json")
	resultData, err := json.MarshalIndent(outputs, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal outputs: %w", err)
	}
	if err := os.WriteFile(resultFile, resultData, 0o600); err != nil {
		return fmt.Errorf("failed to write result.json: %w", err)
	}

	l.appendLogs(
		ctx,
		task.ID,
		attempt,
		claimToken,
		fmt.Sprintf("\nDiscovery completed. Results saved to result.json (%d outputs)\n", len(outputs)),
	)

	// Collect and save artifacts (result.json and config files; state/plan are skipped for discovery)
	if err := l.saveDiscoveryArtifacts(ctx, task.ID, attempt, claimToken, workDir); err != nil {
		return fmt.Errorf("failed to collect artifacts: %w", err)
	}

	return nil
}

func validateDiscoveryPlan(plan *tfjson.Plan) error {
	if plan == nil {
		return fmt.Errorf("discovery plan is empty")
	}
	if plan.Complete != nil && !*plan.Complete {
		return fmt.Errorf("discovery plan is incomplete or contains deferred changes")
	}
	if len(plan.DeferredChanges) > 0 {
		return fmt.Errorf("discovery plan contains deferred changes; only data sources and outputs are allowed")
	}
	for _, change := range plan.ResourceChanges {
		if change == nil {
			continue
		}
		if change.Mode != tfjson.DataResourceMode {
			return fmt.Errorf(
				"discovery plan contains non-data resource %s (mode %q); only data sources and outputs are allowed",
				change.Address,
				change.Mode,
			)
		}
		if change.Change == nil {
			continue
		}
		if !change.Change.Actions.NoOp() && !change.Change.Actions.Read() {
			return fmt.Errorf(
				"discovery plan would modify data source %s (actions: %v); only read operations are allowed",
				change.Address,
				change.Change.Actions,
			)
		}
	}
	return nil
}

// appendLogs appends logs to task in database
func (l *Launcher) appendLogs(ctx context.Context, taskID string, attempt int, claimToken, logs string) {
	if logs == "" {
		return
	}
	logCtx, cancel := persistContext(ctx)
	defer cancel()
	if err := l.repo.UpdateTaskLogs(logCtx, taskID, attempt, claimToken, logs+"\n"); err != nil {
		utils.Error("Failed to update task logs", "error", err, "task_id", taskID, "attempt", attempt)
	}
}
