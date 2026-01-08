package executor

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/zhu327/tfengine/internal/db"
	"github.com/zhu327/tfengine/internal/provider"
	"github.com/zhu327/tfengine/pkg/utils"
)

// Launcher orchestrates terraform execution
type Launcher struct {
	tfExecutor       *TerraformExecutor
	workspaceManager *WorkspaceManager
	credInjector     *provider.CredentialInjector
	collector        *ArtifactCollector
	repo             *db.Repository
	workerPodName    string
}

// NewLauncher creates a new launcher
func NewLauncher(
	tfExecutor *TerraformExecutor,
	workspaceManager *WorkspaceManager,
	credInjector *provider.CredentialInjector,
	collector *ArtifactCollector,
	repo *db.Repository,
) *Launcher {
	// Get worker pod name from environment or hostname
	workerPodName := os.Getenv("HOSTNAME")
	if workerPodName == "" {
		workerPodName = "unknown"
	}

	return &Launcher{
		tfExecutor:       tfExecutor,
		workspaceManager: workspaceManager,
		credInjector:     credInjector,
		collector:        collector,
		repo:             repo,
		workerPodName:    workerPodName,
	}
}

// ExecuteTask executes a terraform task
func (l *Launcher) ExecuteTask(ctx context.Context, task *db.TfTask) error {
	// Update task status to running
	if err := l.repo.UpdateTaskStatus(ctx, task.ID, db.StatusRunning, ""); err != nil {
		return fmt.Errorf("failed to update task status: %w", err)
	}

	// Update worker pod
	if err := l.repo.UpdateTaskWorker(ctx, task.ID, l.workerPodName); err != nil {
		utils.Error("Failed to update worker pod", "error", err, "task_id", task.ID, "worker", l.workerPodName)
	}

	// Execute based on task type
	var err error
	switch task.TaskType {
	case db.TaskTypePlan:
		err = l.executePlan(ctx, task)
	case db.TaskTypeApply:
		err = l.executeApply(ctx, task)
	case db.TaskTypeDestroy:
		err = l.executeDestroy(ctx, task)
	case db.TaskTypeDiscovery:
		err = l.executeDiscovery(ctx, task)
	default:
		err = fmt.Errorf("unsupported task type: %s", task.TaskType)
	}

	// Update final status
	if err != nil {
		updateErr := l.repo.UpdateTaskStatus(ctx, task.ID, db.StatusFailed, err.Error())
		if updateErr != nil {
			utils.Error("Failed to update task status", "error", updateErr, "task_id", task.ID)
		}
		// Don't cleanup workspace on failure - keep it for debugging
		return err
	}

	if err := l.repo.UpdateTaskStatus(ctx, task.ID, db.StatusSuccess, ""); err != nil {
		return fmt.Errorf("failed to update task status: %w", err)
	}

	// Cleanup workspace after successful completion
	// Files have been saved to database by this point
	if cleanupErr := l.workspaceManager.CleanupWorkspace(task.ID); cleanupErr != nil {
		utils.Error("Failed to cleanup workspace", "error", cleanupErr, "task_id", task.ID)
		// Don't return error - task was successful, cleanup is just housekeeping
	} else {
		utils.Info("Workspace cleaned up", "task_id", task.ID)
	}

	return nil
}

// executePlan executes a PLAN task
func (l *Launcher) executePlan(ctx context.Context, task *db.TfTask) error {
	// Prepare workspace
	workDir, err := l.workspaceManager.PrepareWorkspace(task.ID, task.TemplateDir)
	if err != nil {
		return fmt.Errorf("failed to prepare workspace: %w", err)
	}

	// Write variables file if provided
	if len(task.Variables) > 0 {
		if err := l.workspaceManager.WriteVarsFile(workDir, task.Variables); err != nil {
			return fmt.Errorf("failed to write vars file: %w", err)
		}
	}

	// Initialize terraform
	tf, err := l.tfExecutor.NewTerraform(workDir)
	if err != nil {
		return fmt.Errorf("failed to initialize terraform: %w", err)
	}

	// Inject credentials
	if err := l.credInjector.InjectCredentials(ctx, tf, task.CloudAccountID, getProviderType(task)); err != nil {
		return fmt.Errorf("failed to inject credentials: %w", err)
	}

	// Run init
	utils.Info("Running terraform init", "task_id", task.ID)
	initOutput, err := l.tfExecutor.Init(ctx, tf)
	if err != nil {
		l.appendLogs(ctx, task.ID, initOutput)
		return fmt.Errorf("init failed: %w", err)
	}
	l.appendLogs(ctx, task.ID, initOutput)

	// Run plan
	utils.Info("Running terraform plan", "task_id", task.ID)
	planOutput, err := l.tfExecutor.Plan(ctx, tf, "tf.plan")
	if err != nil {
		l.appendLogs(ctx, task.ID, planOutput)
		return fmt.Errorf("plan failed: %w", err)
	}
	l.appendLogs(ctx, task.ID, planOutput)

	// Collect and save artifacts
	if err := l.collector.CollectAndSave(ctx, task.ID, workDir); err != nil {
		return fmt.Errorf("failed to collect artifacts: %w", err)
	}

	return nil
}

// executeApply executes an APPLY task
func (l *Launcher) executeApply(ctx context.Context, task *db.TfTask) error {
	var workDir string
	var err error

	// If ParentTaskID is set, restore complete workspace from parent task
	if task.ParentTaskID != "" {
		utils.Info("Apply task restoring workspace from parent task",
			"task_id", task.ID, "parent_task_id", task.ParentTaskID)

		// Create empty workspace directory
		workDir, err = l.workspaceManager.PrepareEmptyWorkspace(task.ID)
		if err != nil {
			return fmt.Errorf("failed to prepare empty workspace: %w", err)
		}

		// Restore all files from parent task (includes .tf, vars, plan, lock file, etc.)
		if err := l.collector.RestoreAllFiles(ctx, task.ParentTaskID, workDir); err != nil {
			return fmt.Errorf("failed to restore files from parent task: %w", err)
		}

		utils.Info("Successfully restored complete workspace from parent task",
			"task_id", task.ID, "parent_task_id", task.ParentTaskID)
	} else {
		// No parent task - create workspace from template (for backward compatibility)
		utils.Info("Apply task creating workspace from template (no parent task)", "task_id", task.ID)

		workDir, err = l.workspaceManager.PrepareWorkspace(task.ID, task.TemplateDir)
		if err != nil {
			return fmt.Errorf("failed to prepare workspace: %w", err)
		}

		// Write variables file if provided
		if len(task.Variables) > 0 {
			if err := l.workspaceManager.WriteVarsFile(workDir, task.Variables); err != nil {
				return fmt.Errorf("failed to write vars file: %w", err)
			}
		}
	}

	// Initialize terraform
	tf, err := l.tfExecutor.NewTerraform(workDir)
	if err != nil {
		return fmt.Errorf("failed to initialize terraform: %w", err)
	}

	// Inject credentials
	if err := l.credInjector.InjectCredentials(ctx, tf, task.CloudAccountID, getProviderType(task)); err != nil {
		return fmt.Errorf("failed to inject credentials: %w", err)
	}

	// Run init
	utils.Info("Running terraform init", "task_id", task.ID)
	initOutput, err := l.tfExecutor.Init(ctx, tf)
	if err != nil {
		l.appendLogs(ctx, task.ID, initOutput)
		return fmt.Errorf("init failed: %w", err)
	}
	l.appendLogs(ctx, task.ID, initOutput)

	// Run apply
	utils.Info("Running terraform apply", "task_id", task.ID)
	planFile := ""
	if l.workspaceManager.FileExists(workDir, "tf.plan") {
		planFile = "tf.plan"
		utils.Info("Using plan file for apply", "task_id", task.ID, "plan_file", planFile)
	}
	applyOutput, err := l.tfExecutor.Apply(ctx, tf, planFile)
	if err != nil {
		l.appendLogs(ctx, task.ID, applyOutput)
		return fmt.Errorf("apply failed: %w", err)
	}
	l.appendLogs(ctx, task.ID, applyOutput)

	// Collect and save artifacts
	if err := l.collector.CollectAndSave(ctx, task.ID, workDir); err != nil {
		return fmt.Errorf("failed to collect artifacts: %w", err)
	}

	return nil
}

// executeDestroy executes a DESTROY task
func (l *Launcher) executeDestroy(ctx context.Context, task *db.TfTask) error {
	var workDir string
	var err error

	// Destroy task MUST have a ParentTaskID (referencing the Apply task)
	if task.ParentTaskID == "" {
		return fmt.Errorf("destroy task must specify ParentTaskID to reference the apply task")
	}

	utils.Info("Destroy task restoring workspace from parent task",
		"task_id", task.ID, "parent_task_id", task.ParentTaskID)

	// Create empty workspace directory
	workDir, err = l.workspaceManager.PrepareEmptyWorkspace(task.ID)
	if err != nil {
		return fmt.Errorf("failed to prepare empty workspace: %w", err)
	}

	// Restore all files from parent task (includes .tf, vars, state, lock file, etc.)
	if err := l.collector.RestoreAllFiles(ctx, task.ParentTaskID, workDir); err != nil {
		return fmt.Errorf("failed to restore files from parent task: %w", err)
	}

	utils.Info("Successfully restored complete workspace from parent task",
		"task_id", task.ID, "parent_task_id", task.ParentTaskID)

	// Initialize terraform
	tf, err := l.tfExecutor.NewTerraform(workDir)
	if err != nil {
		return fmt.Errorf("failed to initialize terraform: %w", err)
	}

	// Inject credentials
	if err := l.credInjector.InjectCredentials(ctx, tf, task.CloudAccountID, getProviderType(task)); err != nil {
		return fmt.Errorf("failed to inject credentials: %w", err)
	}

	// Run init
	utils.Info("Running terraform init", "task_id", task.ID)
	initOutput, err := l.tfExecutor.Init(ctx, tf)
	if err != nil {
		l.appendLogs(ctx, task.ID, initOutput)
		return fmt.Errorf("init failed: %w", err)
	}
	l.appendLogs(ctx, task.ID, initOutput)

	// Run destroy
	utils.Info("Running terraform destroy", "task_id", task.ID)
	destroyOutput, err := l.tfExecutor.Destroy(ctx, tf)
	if err != nil {
		l.appendLogs(ctx, task.ID, destroyOutput)
		return fmt.Errorf("destroy failed: %w", err)
	}
	l.appendLogs(ctx, task.ID, destroyOutput)

	// Collect and save artifacts
	if err := l.collector.CollectAndSave(ctx, task.ID, workDir); err != nil {
		return fmt.Errorf("failed to collect artifacts: %w", err)
	}

	return nil
}

// executeDiscovery executes a DISCOVERY task
// Discovery tasks use data sources to query cloud provider resources
// and output the results as structured data for consumption
func (l *Launcher) executeDiscovery(ctx context.Context, task *db.TfTask) error {
	// Prepare workspace
	workDir, err := l.workspaceManager.PrepareWorkspace(task.ID, task.TemplateDir)
	if err != nil {
		return fmt.Errorf("failed to prepare workspace: %w", err)
	}

	// Write variables file if provided
	if len(task.Variables) > 0 {
		if err := l.workspaceManager.WriteVarsFile(workDir, task.Variables); err != nil {
			return fmt.Errorf("failed to write vars file: %w", err)
		}
	}

	// Initialize terraform
	tf, err := l.tfExecutor.NewTerraform(workDir)
	if err != nil {
		return fmt.Errorf("failed to initialize terraform: %w", err)
	}

	// Inject credentials
	if err := l.credInjector.InjectCredentials(ctx, tf, task.CloudAccountID, getProviderType(task)); err != nil {
		return fmt.Errorf("failed to inject credentials: %w", err)
	}

	// Run init
	utils.Info("Running terraform init", "task_id", task.ID)
	initOutput, err := l.tfExecutor.Init(ctx, tf)
	if err != nil {
		l.appendLogs(ctx, task.ID, initOutput)
		return fmt.Errorf("init failed: %w", err)
	}
	l.appendLogs(ctx, task.ID, initOutput)

	// Run apply to execute data sources and compute outputs
	// For discovery tasks, templates should only contain data sources and outputs (no resources)
	// This is safe as it won't create any infrastructure, just query data
	utils.Info("Running terraform apply for discovery", "task_id", task.ID)
	applyOutput, err := l.tfExecutor.Apply(ctx, tf, "")
	if err != nil {
		l.appendLogs(ctx, task.ID, applyOutput)
		return fmt.Errorf("apply failed: %w", err)
	}
	l.appendLogs(ctx, task.ID, applyOutput)

	// Run output to get the discovered data
	utils.Info("Running terraform output", "task_id", task.ID)
	outputs, outputLogs, err := l.tfExecutor.Output(ctx, tf)
	if err != nil {
		l.appendLogs(ctx, task.ID, outputLogs)
		return fmt.Errorf("output failed: %w", err)
	}
	l.appendLogs(ctx, task.ID, outputLogs)

	// Save outputs as result.json (same format as terraform output -json)
	// This includes value, type, and sensitive fields for each output
	resultFile := filepath.Join(workDir, "result.json")
	resultData, err := json.MarshalIndent(outputs, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal outputs: %w", err)
	}
	if err := os.WriteFile(resultFile, resultData, 0o644); err != nil {
		return fmt.Errorf("failed to write result.json: %w", err)
	}

	l.appendLogs(
		ctx,
		task.ID,
		fmt.Sprintf("\nDiscovery completed. Results saved to result.json (%d outputs)\n", len(outputs)),
	)

	// Collect and save artifacts (including result.json and terraform.tfstate)
	if err := l.collector.CollectAndSave(ctx, task.ID, workDir); err != nil {
		return fmt.Errorf("failed to collect artifacts: %w", err)
	}

	return nil
}

// appendLogs appends logs to task in database
func (l *Launcher) appendLogs(ctx context.Context, taskID string, logs string) {
	if err := l.repo.UpdateTaskLogs(ctx, taskID, logs+"\n"); err != nil {
		utils.Error("Failed to update task logs", "error", err, "task_id", taskID)
	}
}

// getProviderType extracts provider type from task template directory
// Template directory format: <task_type>/<provider>/<resource>
// Examples: execution/aws/ec2, discovery/aliyun/vpc
func getProviderType(task *db.TfTask) string {
	// Split template directory by path separator
	parts := strings.Split(task.TemplateDir, "/")

	// Template directory should follow format: execution/aws/ec2 or discovery/aliyun/vpc
	// Provider type is the second part (index 1)
	if len(parts) >= 2 {
		return parts[1]
	}

	// Fallback to aws if template directory format is unexpected
	utils.Warn("Unable to extract provider type from template directory",
		"template_dir", task.TemplateDir,
		"task_id", task.ID)
	return "aws"
}
