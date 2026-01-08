package utils

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCopyFile(t *testing.T) {
	// Create temp directory
	tmpDir := t.TempDir()

	// Create source file
	srcFile := filepath.Join(tmpDir, "source.txt")
	content := []byte("test content")
	if err := os.WriteFile(srcFile, content, 0o644); err != nil {
		t.Fatalf("Failed to create source file: %v", err)
	}

	// Copy file
	dstFile := filepath.Join(tmpDir, "dest.txt")
	if err := CopyFile(srcFile, dstFile); err != nil {
		t.Fatalf("CopyFile failed: %v", err)
	}

	// Verify destination file
	dstContent, err := os.ReadFile(dstFile)
	if err != nil {
		t.Fatalf("Failed to read destination file: %v", err)
	}

	if string(dstContent) != string(content) {
		t.Errorf("Content mismatch: got %q, want %q", string(dstContent), string(content))
	}
}

func TestCopyDir(t *testing.T) {
	// Create temp directory
	tmpDir := t.TempDir()

	// Create source directory structure
	srcDir := filepath.Join(tmpDir, "source")
	if err := os.MkdirAll(filepath.Join(srcDir, "subdir"), 0o755); err != nil {
		t.Fatalf("Failed to create source directory: %v", err)
	}

	// Create files
	files := map[string]string{
		"file1.txt":        "content1",
		"subdir/file2.txt": "content2",
	}

	for name, content := range files {
		path := filepath.Join(srcDir, name)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("Failed to create file %s: %v", name, err)
		}
	}

	// Copy directory
	dstDir := filepath.Join(tmpDir, "dest")
	if err := CopyDir(srcDir, dstDir); err != nil {
		t.Fatalf("CopyDir failed: %v", err)
	}

	// Verify copied files
	for name, expectedContent := range files {
		path := filepath.Join(dstDir, name)
		content, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("Failed to read copied file %s: %v", name, err)
			continue
		}
		if string(content) != expectedContent {
			t.Errorf("Content mismatch for %s: got %q, want %q", name, string(content), expectedContent)
		}
	}
}

func TestReadFilesInDir(t *testing.T) {
	// Create temp directory
	tmpDir := t.TempDir()

	// Create files
	files := map[string]string{
		"file1.txt": "content1",
		"file2.txt": "content2",
	}

	for name, content := range files {
		path := filepath.Join(tmpDir, name)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("Failed to create file %s: %v", name, err)
		}
	}

	// Create excluded directory
	excludeDir := filepath.Join(tmpDir, ".terraform")
	if err := os.MkdirAll(excludeDir, 0o755); err != nil {
		t.Fatalf("Failed to create excluded directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(excludeDir, "excluded.txt"), []byte("excluded"), 0o644); err != nil {
		t.Fatalf("Failed to create excluded file: %v", err)
	}

	// Read files
	result, err := ReadFilesInDir(tmpDir, []string{".terraform"})
	if err != nil {
		t.Fatalf("ReadFilesInDir failed: %v", err)
	}

	// Verify results
	if len(result) != len(files) {
		t.Errorf("Expected %d files, got %d", len(files), len(result))
	}

	for name, expectedContent := range files {
		content, ok := result[name]
		if !ok {
			t.Errorf("File %s not found in results", name)
			continue
		}
		if string(content) != expectedContent {
			t.Errorf("Content mismatch for %s: got %q, want %q", name, string(content), expectedContent)
		}
	}

	// Verify excluded file is not present
	if _, ok := result[".terraform/excluded.txt"]; ok {
		t.Error("Excluded file should not be in results")
	}
}

func TestEnsureDir(t *testing.T) {
	tmpDir := t.TempDir()
	testDir := filepath.Join(tmpDir, "test", "nested", "dir")

	if err := EnsureDir(testDir); err != nil {
		t.Fatalf("EnsureDir failed: %v", err)
	}

	// Verify directory exists
	info, err := os.Stat(testDir)
	if err != nil {
		t.Fatalf("Directory not created: %v", err)
	}

	if !info.IsDir() {
		t.Error("Path is not a directory")
	}
}

func TestRemoveDir(t *testing.T) {
	tmpDir := t.TempDir()
	testDir := filepath.Join(tmpDir, "testremove")

	// Create directory with files
	if err := os.MkdirAll(testDir, 0o755); err != nil {
		t.Fatalf("Failed to create directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(testDir, "file.txt"), []byte("test"), 0o644); err != nil {
		t.Fatalf("Failed to create file: %v", err)
	}

	// Remove directory
	if err := RemoveDir(testDir); err != nil {
		t.Fatalf("RemoveDir failed: %v", err)
	}

	// Verify directory is removed
	if _, err := os.Stat(testDir); !os.IsNotExist(err) {
		t.Error("Directory still exists after removal")
	}
}
