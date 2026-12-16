package utils

import (
	"context"
	"log/slog"
	"os"
	"runtime"
	"strings"
	"time"
)

var Logger *slog.Logger

func init() {
	// 默认配置：使用 Info 级别
	InitLogger("info", true, "json")
}

// InitLogger 初始化日志系统
func InitLogger(level string, addSource bool, format string) {
	// 解析日志级别
	var logLevel slog.Level
	switch strings.ToLower(level) {
	case "debug":
		logLevel = slog.LevelDebug
	case "info":
		logLevel = slog.LevelInfo
	case "warn", "warning":
		logLevel = slog.LevelWarn
	case "error":
		logLevel = slog.LevelError
	default:
		logLevel = slog.LevelInfo
	}

	// 创建 handler 选项
	opts := &slog.HandlerOptions{
		AddSource: addSource,
		Level:     logLevel,
	}

	// 根据格式创建不同的 handler
	var handler slog.Handler
	switch strings.ToLower(format) {
	case "text":
		handler = slog.NewTextHandler(os.Stdout, opts)
	case "json":
		fallthrough
	default:
		handler = slog.NewJSONHandler(os.Stdout, opts)
	}

	Logger = slog.New(handler)

	// 设置为全局默认 logger
	slog.SetDefault(Logger)
}

// log emits a record attributed to the caller of the public helper below it,
// so AddSource reports the real call site instead of this wrapper file.
// runtime.Callers skip counts: 0=Callers, 1=log, 2=Info/Warn/..., 3=user code.
func log(level slog.Level, msg string, args ...any) {
	if Logger == nil {
		return
	}
	ctx := context.Background()
	if !Logger.Handler().Enabled(ctx, level) {
		return
	}
	var pcs [1]uintptr
	runtime.Callers(3, pcs[:])
	record := slog.NewRecord(time.Now(), level, msg, pcs[0])
	record.Add(args...)
	if err := Logger.Handler().Handle(ctx, record); err != nil {
		// The default handlers write to stdout and effectively never fail;
		// avoid any recursive logging here.
		_, _ = os.Stderr.WriteString("failed to write log record: " + err.Error() + "\n")
	}
}

// 便捷函数
func Info(msg string, args ...any) {
	log(slog.LevelInfo, msg, args...)
}

func Error(msg string, args ...any) {
	log(slog.LevelError, msg, args...)
}

func Debug(msg string, args ...any) {
	log(slog.LevelDebug, msg, args...)
}

func Warn(msg string, args ...any) {
	log(slog.LevelWarn, msg, args...)
}

// 带上下文的便捷函数
func With(args ...any) *slog.Logger {
	return Logger.With(args...)
}
