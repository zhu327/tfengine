package executor

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDetermineFileType(t *testing.T) {
	tests := []struct {
		fileName string
		expected string
	}{
		{"terraform.tfstate", "STATE"},
		{"tf.plan", "PLAN_BINARY"},
		{"terraform.tfplan", "PLAN_BINARY"},
		{"output.json", "JSON"},
		{"variables.json", "JSON"},
		{"main.tf", "TERRAFORM"},
		{"variables.tf", "TERRAFORM"},
		{"README.md", "TEXT"},
	}

	for _, tt := range tests {
		t.Run(tt.fileName, func(t *testing.T) {
			result := determineFileType(tt.fileName)
			if string(result) != tt.expected {
				t.Errorf("determineFileType(%s) = %s, want %s", tt.fileName, result, tt.expected)
			}
		})
	}
}

func TestIsStateLockError(t *testing.T) {
	tests := []struct {
		name     string
		err      string
		expected bool
	}{
		{"nil error", "", false},
		{"state lock error", "Error: state lock", true},
		{"state is locked error", "Error: state is locked by another process", true},
		{"lock acquire error", "Error: failed to lock acquire", true},
		{"other error", "Error: something else", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var err error
			if tt.err != "" {
				err = &testError{msg: tt.err}
			}
			result := IsStateLockError(err)
			if result != tt.expected {
				t.Errorf("IsStateLockError() = %v, want %v", result, tt.expected)
			}
		})
	}
}

type testError struct {
	msg string
}

func (e *testError) Error() string {
	return e.msg
}

func TestCommandErrorPrefersStderrTail(t *testing.T) {
	stdout := strings.Repeat("s", 10000)
	stderr := strings.Repeat("e", 100) + "\nError: state lock\n"
	err := commandError("apply", errors.New("exit status 1"), stdout, stderr)
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "state lock") {
		t.Errorf("stderr tail (with the real failure) missing from error: %q", msg)
	}
	if strings.Contains(msg, strings.Repeat("s", 100)) {
		t.Error("stdout must not be embedded when stderr is present")
	}
	if len(msg) > 4096 {
		t.Errorf("error exceeds error_msg budget: %d bytes", len(msg))
	}

	// tailString must land on a rune boundary.
	s := strings.Repeat("a", 100) + "中" + strings.Repeat("b", 50)
	tail := tailString(s, 51)
	if !utf8.ValidString(tail) {
		t.Fatalf("tail is not valid UTF-8: %q", tail)
	}
	if !strings.HasSuffix(tail, strings.Repeat("b", 50)) {
		t.Errorf("tail should end with the kept suffix, got %q", tail)
	}
}

func TestIsContextCancelledError(t *testing.T) {
	if IsContextCancelledError(nil) {
		t.Error("IsContextCancelledError(nil) should return false")
	}
}
