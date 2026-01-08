package executor

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/zhu327/tfengine/pkg/utils"
)

// WorkspaceManager manages terraform workspace directories
type WorkspaceManager struct {
	workspaceRoot string
	templatesRoot string
}

// NewWorkspaceManager creates a new workspace manager
func NewWorkspaceManager(workspaceRoot, templatesRoot string) *WorkspaceManager {
	return &WorkspaceManager{
		workspaceRoot: workspaceRoot,
		templatesRoot: templatesRoot,
	}
}

// PrepareWorkspace creates a workspace directory for a task and copies templates
func (w *WorkspaceManager) PrepareWorkspace(taskID string, templateDir string) (string, error) {
	// Create workspace directory
	workDir := filepath.Join(w.workspaceRoot, taskID)
	if err := utils.EnsureDir(workDir); err != nil {
		return "", fmt.Errorf("failed to create workspace directory: %w", err)
	}

	// Copy templates to workspace
	srcDir := filepath.Join(w.templatesRoot, templateDir)
	if _, err := os.Stat(srcDir); os.IsNotExist(err) {
		return "", fmt.Errorf("template directory does not exist: %s", srcDir)
	}

	if err := utils.CopyDir(srcDir, workDir); err != nil {
		return "", fmt.Errorf("failed to copy templates: %w", err)
	}

	return workDir, nil
}

// PrepareEmptyWorkspace creates an empty workspace directory for a task
// This is used when restoring files from a parent task
func (w *WorkspaceManager) PrepareEmptyWorkspace(taskID string) (string, error) {
	workDir := filepath.Join(w.workspaceRoot, taskID)
	if err := utils.EnsureDir(workDir); err != nil {
		return "", fmt.Errorf("failed to create workspace directory: %w", err)
	}
	return workDir, nil
}

// WriteVarsFile writes variables to terraform.tfvars.json
func (w *WorkspaceManager) WriteVarsFile(workDir string, variables map[string]interface{}) error {
	if len(variables) == 0 {
		return nil
	}

	varsFile := filepath.Join(workDir, "terraform.tfvars.json")
	data, err := json.MarshalIndent(variables, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal variables: %w", err)
	}

	if err := os.WriteFile(varsFile, data, 0o644); err != nil {
		return fmt.Errorf("failed to write tfvars file: %w", err)
	}

	return nil
}

// FileExists checks if a file exists in the workspace
func (w *WorkspaceManager) FileExists(workDir, fileName string) bool {
	filePath := filepath.Join(workDir, fileName)
	_, err := os.Stat(filePath)
	return err == nil
}

// CollectFiles collects all files from workspace (excluding .terraform directory)
func (w *WorkspaceManager) CollectFiles(workDir string) (map[string][]byte, error) {
	excludeDirs := []string{".terraform"}
	files, err := utils.ReadFilesInDir(workDir, excludeDirs)
	if err != nil {
		return nil, fmt.Errorf("failed to collect files: %w", err)
	}
	return files, nil
}

// CleanupWorkspace removes the workspace directory
func (w *WorkspaceManager) CleanupWorkspace(taskID string) error {
	workDir := filepath.Join(w.workspaceRoot, taskID)
	if err := utils.RemoveDir(workDir); err != nil {
		return fmt.Errorf("failed to cleanup workspace: %w", err)
	}
	return nil
}

// GetWorkspacePath returns the full path to a task's workspace
func (w *WorkspaceManager) GetWorkspacePath(taskID string) string {
	return filepath.Join(w.workspaceRoot, taskID)
}

// RestoreStateFile restores a state file to the workspace from a previous task
func (w *WorkspaceManager) RestoreStateFile(workDir string, stateContent []byte) error {
	stateFile := filepath.Join(workDir, "terraform.tfstate")
	if err := os.WriteFile(stateFile, stateContent, 0o644); err != nil {
		return fmt.Errorf("failed to restore state file: %w", err)
	}
	return nil
}

// RestorePlanFile restores a plan file to the workspace
func (w *WorkspaceManager) RestorePlanFile(workDir string, planContent []byte) error {
	planFile := filepath.Join(workDir, "tf.plan")
	if err := os.WriteFile(planFile, planContent, 0o644); err != nil {
		return fmt.Errorf("failed to restore plan file: %w", err)
	}
	return nil
}

// RestoreFile restores a file to the workspace
// This is a generic method used by the collector to restore all files from a parent task
func (w *WorkspaceManager) RestoreFile(workDir string, fileName string, content []byte) error {
	filePath := filepath.Join(workDir, fileName)

	// Ensure parent directory exists
	if err := os.MkdirAll(filepath.Dir(filePath), 0o755); err != nil {
		return fmt.Errorf("failed to create directory for file %s: %w", fileName, err)
	}

	if err := os.WriteFile(filePath, content, 0o644); err != nil {
		return fmt.Errorf("failed to restore file %s: %w", fileName, err)
	}
	return nil
}
