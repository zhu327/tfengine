package executor

import (
	"context"
	"fmt"
	"strings"

	"github.com/zhu327/tfengine/internal/db"
)

// ArtifactCollector collects and saves task artifacts
type ArtifactCollector struct {
	repo             *db.Repository
	workspaceManager *WorkspaceManager
}

// NewArtifactCollector creates a new artifact collector
func NewArtifactCollector(repo *db.Repository, workspaceManager *WorkspaceManager) *ArtifactCollector {
	return &ArtifactCollector{
		repo:             repo,
		workspaceManager: workspaceManager,
	}
}

// CollectAndSave collects all artifacts from workspace and saves them for the given claim.
func (c *ArtifactCollector) CollectAndSave(
	ctx context.Context,
	taskID string,
	attempt int,
	claimToken, workDir string,
) error {
	return c.collectAndSave(ctx, taskID, attempt, claimToken, workDir, nil)
}

// CollectAndSaveFiltered collects artifacts while excluding names matched by exclude.
func (c *ArtifactCollector) CollectAndSaveFiltered(
	ctx context.Context,
	taskID string,
	attempt int,
	claimToken string,
	workDir string,
	exclude func(fileName string, content []byte) bool,
) error {
	return c.collectAndSave(ctx, taskID, attempt, claimToken, workDir, exclude)
}

func (c *ArtifactCollector) collectAndSave(
	ctx context.Context,
	taskID string,
	attempt int,
	claimToken string,
	workDir string,
	exclude func(fileName string, content []byte) bool,
) error {
	// Collect files from workspace
	files, err := c.workspaceManager.CollectFiles(workDir)
	if err != nil {
		return fmt.Errorf("failed to collect files: %w", err)
	}

	// Convert to TfTaskFile records
	taskFiles := make([]*db.TfTaskFile, 0, len(files))
	for fileName, content := range files {
		if exclude != nil && exclude(fileName, content) {
			continue
		}
		fileType := determineFileType(fileName)
		taskFiles = append(taskFiles, &db.TfTaskFile{
			TaskID:   taskID,
			FileName: fileName,
			Content:  content,
			FileType: fileType,
		})
	}

	// Save to database
	if err := c.repo.SaveTaskFiles(ctx, taskID, attempt, claimToken, taskFiles); err != nil {
		return fmt.Errorf("failed to save task files: %w", err)
	}

	return nil
}

// RestoreAllFiles restores all files from a parent task to the workspace
// This is used for Apply and Destroy tasks to ensure they use the exact same
// configuration files, variables, and state as their parent task
func (c *ArtifactCollector) RestoreAllFiles(ctx context.Context, parentTaskID string, workDir string) error {
	// Get all files from parent task
	files, err := c.repo.GetTaskFiles(ctx, parentTaskID)
	if err != nil {
		return fmt.Errorf("failed to get parent task files: %w", err)
	}

	if len(files) == 0 {
		return fmt.Errorf("no files found for parent task %s", parentTaskID)
	}

	// Restore each file to the workspace
	for _, file := range files {
		if err := c.workspaceManager.RestoreFile(workDir, file.FileName, file.Content); err != nil {
			return fmt.Errorf("failed to restore file %s: %w", file.FileName, err)
		}
	}

	return nil
}

// determineFileType determines the file type based on file name
func determineFileType(fileName string) db.FileType {
	lowerName := strings.ToLower(fileName)

	switch {
	case strings.HasSuffix(lowerName, ".tfstate"):
		return db.FileTypeState
	case strings.HasSuffix(lowerName, ".tfplan") || strings.HasSuffix(lowerName, ".plan"):
		return db.FileTypePlanBinary
	case strings.HasSuffix(lowerName, ".tf"):
		return db.FileTypeTerraform
	case strings.HasSuffix(lowerName, ".json"):
		return db.FileTypeJSON
	default:
		return db.FileTypeText
	}
}
