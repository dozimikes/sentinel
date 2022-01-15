// Package utils provides shared logging and metrics utilities.
package utils

import (
	"os"
	"strings"
	"sync"
	"sync/atomic"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// globalLoggerPtr stores the *zap.Logger as an unsafe pointer so L() can do
// a safe lock-free read after initialisation without a double-checked race.
var (
	globalLoggerPtr atomic.Pointer[zap.Logger]
	loggerOnce      sync.Once
)

// InitLogger initialises the global zap logger.
// level accepts "debug", "info", "warn", "error". Defaults to "info".
// json controls whether output is JSON (true) or console (false).
// Safe to call from multiple goroutines; only the first call has effect.
func InitLogger(level string, json bool) *zap.Logger {
	var result *zap.Logger
	loggerOnce.Do(func() {
		result = buildLogger(level, json)
		globalLoggerPtr.Store(result)
	})
	if result == nil {
		// Already initialised by a prior call; return the stored pointer.
		result = globalLoggerPtr.Load()
	}
	return result
}

// L returns the global logger. If InitLogger has not been called yet it
// builds a default logger atomically and stores it, so subsequent calls
// to either L() or InitLogger() are consistent and race-free.
func L() *zap.Logger {
	if l := globalLoggerPtr.Load(); l != nil {
		return l
	}
	// First caller races to initialise; only one will actually build.
	return InitLogger("info", isProduction())
}

// Named returns a child logger with the given component name attached.
func Named(name string) *zap.Logger {
	return L().Named(name)
}

// ---------------------------------------------------------------------------
// Internal helpers
// ---------------------------------------------------------------------------

func buildLogger(levelStr string, jsonFormat bool) *zap.Logger {
	var level zapcore.Level
	switch strings.ToLower(levelStr) {
	case "debug":
		level = zapcore.DebugLevel
	case "warn", "warning":
		level = zapcore.WarnLevel
	case "error":
		level = zapcore.ErrorLevel
	default:
		level = zapcore.InfoLevel
	}

	encCfg := zap.NewProductionEncoderConfig()
	encCfg.TimeKey = "ts"
	encCfg.EncodeTime = zapcore.ISO8601TimeEncoder
	encCfg.EncodeLevel = zapcore.CapitalLevelEncoder

	var encoder zapcore.Encoder
	if jsonFormat {
		encoder = zapcore.NewJSONEncoder(encCfg)
	} else {
		encCfg.EncodeLevel = zapcore.CapitalColorLevelEncoder
		encoder = zapcore.NewConsoleEncoder(encCfg)
	}

	core := zapcore.NewCore(
		encoder,
		zapcore.AddSync(os.Stdout),
		zap.NewAtomicLevelAt(level),
	)

	opts := []zap.Option{zap.AddCaller()}
	if level == zapcore.DebugLevel {
		opts = append(opts, zap.AddStacktrace(zapcore.ErrorLevel))
	}
	return zap.New(core, opts...)
}

// isProduction returns true when SENTINEL_ENV is "prod" or "production".
func isProduction() bool {
	env := strings.ToLower(os.Getenv("SENTINEL_ENV"))
	return env == "prod" || env == "production"
}
