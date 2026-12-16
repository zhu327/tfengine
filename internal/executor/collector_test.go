package executor

import (
	"testing"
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

func TestIsContextCancelledError(t *testing.T) {
	if IsContextCancelledError(nil) {
		t.Error("IsContextCancelledError(nil) should return false")
	}
}
