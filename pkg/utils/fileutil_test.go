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

func TestValidateRelativePath(t *testing.T) {
	tests := []struct {
		path    string
		wantErr bool
	}{
		{"execution/aws/ec2", false},
		{"main.tf", false},
		{"../etc/passwd", true},
		{"execution/../../etc", true},
		{"/etc/passwd", true},
		{"", true},
		{".", true},
		{"a\\..\\b", true},
	}
	for _, tt := range tests {
		err := ValidateRelativePath(tt.path)
		if (err != nil) != tt.wantErr {
			t.Errorf("ValidateRelativePath(%q) error = %v, wantErr %v", tt.path, err, tt.wantErr)
		}
	}
}

func TestSafeJoin(t *testing.T) {
	root := t.TempDir()
	got, err := SafeJoin(root, "execution/aws/ec2")
	if err != nil {
		t.Fatalf("SafeJoin() error = %v", err)
	}
	want := filepath.Join(root, "execution", "aws", "ec2")
	if got != want {
		t.Errorf("SafeJoin() = %q, want %q", got, want)
	}
	if _, err := SafeJoin(root, "../outside"); err == nil {
		t.Error("SafeJoin() should reject path traversal")
	}
}

func TestCopyDirRejectsSymlink(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	dst := filepath.Join(tmp, "dst")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(tmp, "secret.txt")
	if err := os.WriteFile(target, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(src, "link.txt")); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}
	if err := CopyDir(src, dst); err == nil {
		t.Fatal("CopyDir() should reject symbolic links")
	}
}

func TestCopyDirAllowsInternalSymlink(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	dst := filepath.Join(tmp, "dst")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "main.tf"), []byte("output {}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("main.tf", filepath.Join(src, "link.tf")); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}
	if err := CopyDir(src, dst); err != nil {
		t.Fatalf("CopyDir() should allow internal symlink: %v", err)
	}
	content, err := os.ReadFile(filepath.Join(dst, "link.tf"))
	if err != nil {
		t.Fatalf("read copied symlink target: %v", err)
	}
	if string(content) != "output {}" {
		t.Errorf("copied symlink content = %q, want output {}", content)
	}
}

func TestReadFilesInDirSkipsSymlink(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("main.tf", filepath.Join(dir, "generated-link")); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}
	files, err := ReadFilesInDir(dir, nil)
	if err != nil {
		t.Fatalf("ReadFilesInDir() error = %v", err)
	}
	if _, ok := files["generated-link"]; ok {
		t.Error("symlink should be skipped")
	}
	if string(files["main.tf"]) != "ok" {
		t.Errorf("regular file missing: %#v", files)
	}
}

func TestCopyDirReadOnlyTemplate(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	dst := filepath.Join(tmp, "dst")
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "main.tf"), []byte("resource {}"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "sub", "vars.tf"), []byte("variable {}"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(src, "sub"), 0o555); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(src, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(src, 0o755)
		_ = os.Chmod(filepath.Join(src, "sub"), 0o755)
	})
	if err := CopyDir(src, dst); err != nil {
		t.Fatalf("CopyDir() on read-only template failed: %v", err)
	}
	info, err := os.Stat(filepath.Join(dst, "sub"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o700 != 0o700 {
		t.Errorf("copied directory mode = %o, want owner rwx", info.Mode().Perm())
	}
}

func TestCopyFileMakesReadOnlySourceWritable(t *testing.T) {
	tmpDir := t.TempDir()
	srcFile := filepath.Join(tmpDir, "readonly.tf")
	if err := os.WriteFile(srcFile, []byte("resource {}"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(srcFile, 0o444); err != nil {
		t.Fatal(err)
	}

	dstFile := filepath.Join(tmpDir, "dest.tf")
	if err := CopyFile(srcFile, dstFile); err != nil {
		t.Fatalf("CopyFile failed: %v", err)
	}
	info, err := os.Stat(dstFile)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o600 != 0o600 {
		t.Errorf("copied file mode = %o, want owner rw (workspace files must be writable)", info.Mode().Perm())
	}
}
