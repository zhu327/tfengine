package utils

import (
	"log/slog"
	"os"
	"strings"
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

// 便捷函数
func Info(msg string, args ...any) {
	Logger.Info(msg, args...)
}

func Error(msg string, args ...any) {
	Logger.Error(msg, args...)
}

func Debug(msg string, args ...any) {
	Logger.Debug(msg, args...)
}

func Warn(msg string, args ...any) {
	Logger.Warn(msg, args...)
}

// 带上下文的便捷函数
func With(args ...any) *slog.Logger {
	return Logger.With(args...)
}
