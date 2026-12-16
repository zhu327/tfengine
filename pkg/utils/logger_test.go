package utils

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestLogWrapperReportsCallerSource(t *testing.T) {
	var buf bytes.Buffer
	old := Logger
	defer func() {
		Logger = old
		slog.SetDefault(old)
	}()
	Logger = slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{
		AddSource: true,
		Level:     slog.LevelDebug,
	}))

	Info("hello-source-test", "key", "value")

	out := buf.String()
	if !strings.Contains(out, "logger_test.go") {
		t.Fatalf("expected log source to point at the caller (logger_test.go), got: %s", out)
	}
	if strings.Contains(out, "/logger.go:") {
		t.Fatalf("log source must not point at the wrapper (logger.go), got: %s", out)
	}
	if !strings.Contains(out, "hello-source-test") {
		t.Fatalf("expected log message in output, got: %s", out)
	}
}
