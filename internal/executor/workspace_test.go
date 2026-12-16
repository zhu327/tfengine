package executor

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorkspaceRejectsTraversal(t *testing.T) {
	root := t.TempDir()
	templates := t.TempDir()
	if err := os.MkdirAll(filepath.Join(templates, "execution", "aws", "ec2"), 0o755); err != nil {
		t.Fatal(err)
	}
	manager := NewWorkspaceManager(root, templates)

	if _, err := manager.PrepareWorkspace("task-1", "../../etc"); err == nil {
		t.Error("PrepareWorkspace() should reject traversal template_dir")
	}
	if _, err := manager.PrepareWorkspace("../escape", "execution/aws/ec2"); err == nil {
		t.Error("PrepareWorkspace() should reject traversal taskID")
	}
}

func TestRestoreFileRejectsTraversal(t *testing.T) {
	workDir := t.TempDir()
	manager := NewWorkspaceManager(workDir, t.TempDir())
	if err := manager.RestoreFile(workDir, "../escape.txt", []byte("x")); err == nil {
		t.Error("RestoreFile() should reject traversal file name")
	}
	if err := manager.RestoreFile(workDir, filepath.Join("sub", "..", "..", "escape.txt"), []byte("x")); err == nil {
		t.Error("RestoreFile() should reject traversal file name")
	}
}

func TestRestoreFileRejectsSymlink(t *testing.T) {
	workDir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("orig"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(workDir, "terraform.tfstate")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}
	manager := NewWorkspaceManager(workDir, t.TempDir())
	if err := manager.RestoreFile(workDir, "terraform.tfstate", []byte("evil")); err == nil {
		t.Error("RestoreFile() should reject writing through a symlink")
	}
	content, err := os.ReadFile(outside)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "orig" {
		t.Errorf("outside file was modified: %q", string(content))
	}
}

func TestPrepareWorkspaceResetsStaleFiles(t *testing.T) {
	root := t.TempDir()
	templates := t.TempDir()
	tpl := filepath.Join(templates, "execution", "aws", "ec2")
	if err := os.MkdirAll(tpl, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tpl, "main.tf"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	manager := NewWorkspaceManager(root, templates)
	workDir, err := manager.PrepareWorkspace("task-1", "execution/aws/ec2")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "stale.txt"), []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.PrepareEmptyWorkspace("task-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(workDir, "stale.txt")); !os.IsNotExist(err) {
		t.Errorf("stale file should have been removed, err = %v", err)
	}
}

func TestWorkspaceIDIncludesClaim(t *testing.T) {
	a := WorkspaceID("task-1", 2, "tok-a")
	b := WorkspaceID("task-1", 2, "tok-b")
	c := WorkspaceID("task-1", 3, "tok-a")
	if a == b || a == c {
		t.Errorf("workspace IDs must differ per claim/attempt: %q %q %q", a, b, c)
	}
}

func TestFindWorkspacePathsAndCleanupPriorAttempts(t *testing.T) {
	root := t.TempDir()
	manager := NewWorkspaceManager(root, t.TempDir())

	prior, err := manager.PrepareEmptyWorkspace(WorkspaceID("task-1", 1, "tok-a"))
	if err != nil {
		t.Fatal(err)
	}
	current, err := manager.PrepareEmptyWorkspace(WorkspaceID("task-1", 2, "tok-b"))
	if err != nil {
		t.Fatal(err)
	}
	otherClaim, err := manager.PrepareEmptyWorkspace(WorkspaceID("task-1", 2, "tok-c"))
	if err != nil {
		t.Fatal(err)
	}
	otherTask, err := manager.PrepareEmptyWorkspace(WorkspaceID("task-2", 1, "tok-x"))
	if err != nil {
		t.Fatal(err)
	}

	if got := manager.FindWorkspacePaths("task-1"); len(got) != 3 {
		t.Fatalf("FindWorkspacePaths(task-1) = %v, want 3 paths", got)
	}

	manager.CleanupPriorAttemptWorkspaces("task-1", 2)

	if _, err := os.Stat(prior); !os.IsNotExist(err) {
		t.Errorf("prior attempt workspace should be removed, stat err = %v", err)
	}
	for name, path := range map[string]string{"current": current, "otherClaim": otherClaim, "otherTask": otherTask} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s workspace should remain: %v", name, err)
		}
	}
}

func TestPrepareWorkspaceRejectsIntermediateSymlink(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(outside, "ec2"), 0o755); err != nil {
		t.Fatal(err)
	}
	templates := t.TempDir()
	if err := os.MkdirAll(filepath.Join(templates, "execution"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(templates, "execution", "aws")); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}
	manager := NewWorkspaceManager(root, templates)
	if _, err := manager.PrepareWorkspace("task-1", "execution/aws/ec2"); err == nil {
		t.Error("PrepareWorkspace() should reject intermediate symlink")
	}
}
