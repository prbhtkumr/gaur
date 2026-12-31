package main

import (
	"fmt"
	"sync"
	"time"

	"gaur/internal/logging"
)

// LogLevel represents the verbosity level of logging.
type LogLevel = logging.LogLevel

const (
	LogLevelOff     = logging.LogLevelOff
	LogLevelError   = logging.LogLevelError
	LogLevelWarn    = logging.LogLevelWarn
	LogLevelInfo    = logging.LogLevelInfo
	LogLevelDebug   = logging.LogLevelDebug
	LogLevelVerbose = logging.LogLevelVerbose
)

// LogLevelNames maps log levels to their string representation.
var LogLevelNames = logging.LogLevelNames

// Logger is the application-wide logger with support for levels and file output.
type Logger = logging.Logger

var (
	appLoggerMu sync.RWMutex
	appLogger   *Logger
)

func LogLevelFromString(s string) LogLevel { return logging.LogLevelFromString(s) }

func InitLogger(level LogLevel, logDir string) error {
	err := logging.InitLogger(level, logDir)
	appLoggerMu.Lock()
	appLogger = logging.Active()
	appLoggerMu.Unlock()
	return err
}

func CloseLogger() {
	logging.CloseLogger()
	appLoggerMu.Lock()
	appLogger = nil
	appLoggerMu.Unlock()
}

func GetLogFilePath() string          { return logging.GetLogFilePath() }
func SetLogLevel(level LogLevel)      { logging.SetLogLevel(level) }
func GetLogLevel() LogLevel           { return logging.GetLogLevel() }
func sanitizeLogString(s string) string { return logging.SanitizeLogString(s) }

func LogError(category, format string, args ...interface{})   { logging.LogError(category, format, args...) }
func LogWarn(category, format string, args ...interface{})    { logging.LogWarn(category, format, args...) }
func LogInfo(category, format string, args ...interface{})    { logging.LogInfo(category, format, args...) }
func LogDebug(category, format string, args ...interface{})   { logging.LogDebug(category, format, args...) }
func LogVerbose(category, format string, args ...interface{}) { logging.LogVerbose(category, format, args...) }

func LogCommand(action string, packages []string)                    { logging.LogCommand(action, packages) }
func LogCommandResult(action string, success bool, err error)        { logging.LogCommandResult(action, success, err) }
func LogSearch(source, query string, count int, d time.Duration)     { logging.LogSearch(source, query, count, d) }
func LogPackageOperation(op string, packages []string, ok bool)      { logging.LogPackageOperation(op, packages, ok) }
func LogSettingChange(setting, oldValue, newValue string)            { logging.LogSettingChange(setting, oldValue, newValue) }
func LogDataLoad(dataType string, count int, d time.Duration, err error) {
	logging.LogDataLoad(dataType, count, d, err)
}
func LogMouseEvent(action string, x, y int)           { logging.LogMouseEvent(action, x, y) }
func LogCacheOperation(strategy, estimatedSize string) { logging.LogCacheOperation(strategy, estimatedSize) }
func LogRefresh(trigger string)                       { logging.LogRefresh(trigger) }

// LogModeChange logs a mode transition.
func LogModeChange(from, to viewMode) {
	LogInfo("MODE", "Mode changed: %s -> %s", modeString(from), modeString(to))
}

// LogKeyPress logs key press events (verbose level only).
func LogKeyPress(key string, mode viewMode, focused bool) {
	focusStr := ""
	if focused {
		focusStr = " (input focused)"
	}
	LogVerbose("INPUT", "Key: %s in %s%s", key, modeString(mode), focusStr)
}

// modeString converts a viewMode to its string representation.
func modeString(m viewMode) string {
	switch m {
	case modeDashboard:
		return "dashboard"
	case modeInstall:
		return "install"
	case modeRemove:
		return "remove"
	case modeUpdate:
		return "update"
	case modeUpdateSelective:
		return "update-selective"
	case modeCacheMenu:
		return "cache-menu"
	case modeCacheSelective:
		return "cache-selective"
	case modeSettings:
		return "settings"
	default:
		return fmt.Sprintf("unknown(%d)", m)
	}
}
