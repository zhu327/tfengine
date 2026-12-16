package executor

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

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

// WorkspaceID returns the on-disk directory name for one task claim. It
// embeds the attempt and the unique claim token so a redelivered message
// (new claim) or a concurrent duplicate delivery never shares — and thus
// never deletes — the directory another worker is actively using.
func WorkspaceID(taskID string, attempt int, claimToken string) string {
	return fmt.Sprintf("%s-%d-%s", taskID, attempt, claimToken)
}

// FindWorkspacePaths returns existing workspace directories belonging to a
// task, newest first. It is used to recover local state/artifacts left by a
// previous claim of the same task on this host.
func (w *WorkspaceManager) FindWorkspacePaths(taskID string) []string {
	entries, err := os.ReadDir(w.workspaceRoot)
	if err != nil {
		return nil
	}
	prefix := taskID + "-"
	var paths []string
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), prefix) {
			continue
		}
		paths = append(paths, filepath.Join(w.workspaceRoot, entry.Name()))
	}
	sort.Slice(paths, func(i, j int) bool {
		ti, errI := dirModTime(paths[i])
		tj, errJ := dirModTime(paths[j])
		if errI != nil || errJ != nil {
			return paths[i] < paths[j]
		}
		return ti.After(tj)
	})
	return paths
}

func dirModTime(path string) (time.Time, error) {
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}, err
	}
	return info.ModTime(), nil
}

// CleanupPriorAttemptWorkspaces removes workspace directories of earlier
// attempts of the same task on this host (their artifacts are already in the
// database by the time a later attempt succeeds). Same-attempt directories
// of other claims are left untouched.
func (w *WorkspaceManager) CleanupPriorAttemptWorkspaces(taskID string, currentAttempt int) {
	for _, path := range w.FindWorkspacePaths(taskID) {
		rest := strings.TrimPrefix(filepath.Base(path), taskID+"-")
		attemptStr, _, found := strings.Cut(rest, "-")
		if !found {
			continue
		}
		attempt, err := strconv.Atoi(attemptStr)
		if err != nil {
			continue
		}
		if attempt < currentAttempt {
			if err := utils.RemoveDir(path); err != nil {
				utils.Error("Failed to cleanup prior attempt workspace", "error", err, "path", path)
			}
		}
	}
}

// PrepareWorkspace creates a clean workspace directory for a task claim and copies templates.
func (w *WorkspaceManager) PrepareWorkspace(taskID string, templateDir string) (string, error) {
	// Create a clean workspace directory for this claim.
	workDir, err := utils.SafeJoin(w.workspaceRoot, taskID)
	if err != nil {
		return "", fmt.Errorf("invalid task workspace path: %w", err)
	}
	if err := utils.RemoveDir(workDir); err != nil {
		return "", fmt.Errorf("failed to reset workspace directory: %w", err)
	}
	if err := utils.EnsureDir(workDir); err != nil {
		return "", fmt.Errorf("failed to create workspace directory: %w", err)
	}

	// Copy templates to workspace; templateDir is client supplied, so confine it to templates root.
	srcDir, err := utils.SafeJoin(w.templatesRoot, templateDir)
	if err != nil {
		return "", fmt.Errorf("invalid template directory: %w", err)
	}
	if err := utils.EnsureNoSymlinks(w.templatesRoot, srcDir); err != nil {
		return "", fmt.Errorf("unsafe template path: %w", err)
	}
	info, err := os.Lstat(srcDir)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("template directory does not exist: %s", srcDir)
		}
		return "", fmt.Errorf("failed to stat template directory: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("template directory must not be a symlink: %s", srcDir)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("template path is not a directory: %s", srcDir)
	}

	if err := utils.CopyDir(srcDir, workDir); err != nil {
		return "", fmt.Errorf("failed to copy templates: %w", err)
	}

	return workDir, nil
}

// PrepareEmptyWorkspace creates a clean empty workspace directory for a task attempt.
// This is used when restoring files from a parent task or from saved attempt artifacts.
func (w *WorkspaceManager) PrepareEmptyWorkspace(taskID string) (string, error) {
	workDir, err := utils.SafeJoin(w.workspaceRoot, taskID)
	if err != nil {
		return "", fmt.Errorf("invalid task workspace path: %w", err)
	}
	if err := utils.RemoveDir(workDir); err != nil {
		return "", fmt.Errorf("failed to reset workspace directory: %w", err)
	}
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

	if err := os.WriteFile(varsFile, data, 0o600); err != nil {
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
	workDir, err := utils.SafeJoin(w.workspaceRoot, taskID)
	if err != nil {
		return fmt.Errorf("invalid task workspace path: %w", err)
	}
	if err := utils.RemoveDir(workDir); err != nil {
		return fmt.Errorf("failed to cleanup workspace: %w", err)
	}
	return nil
}

// GetWorkspacePath returns the full path to a task's workspace
func (w *WorkspaceManager) GetWorkspacePath(taskID string) string {
	workDir, err := utils.SafeJoin(w.workspaceRoot, taskID)
	if err != nil {
		return ""
	}
	return workDir
}

// RestoreStateFile restores a state file to the workspace from a previous task
func (w *WorkspaceManager) RestoreStateFile(workDir string, stateContent []byte) error {
	return w.RestoreFile(workDir, "terraform.tfstate", stateContent)
}

// RestorePlanFile restores a plan file to the workspace
func (w *WorkspaceManager) RestorePlanFile(workDir string, planContent []byte) error {
	return w.RestoreFile(workDir, "tf.plan", planContent)
}

// RestoreFile restores a file to the workspace.
// This is a generic method used by the collector to restore all files from a parent task.
func (w *WorkspaceManager) RestoreFile(workDir string, fileName string, content []byte) error {
	filePath, err := utils.SafeJoin(workDir, fileName)
	if err != nil {
		return fmt.Errorf("invalid artifact file name %q: %w", fileName, err)
	}
	if err := utils.EnsureNoSymlinks(workDir, filePath); err != nil {
		return fmt.Errorf("unsafe artifact path %q: %w", fileName, err)
	}

	// Ensure parent directory exists
	if err := os.MkdirAll(filepath.Dir(filePath), 0o750); err != nil {
		return fmt.Errorf("failed to create directory for file %s: %w", fileName, err)
	}

	if err := os.WriteFile(filePath, content, 0o600); err != nil {
		return fmt.Errorf("failed to restore file %s: %w", fileName, err)
	}
	return nil
}
