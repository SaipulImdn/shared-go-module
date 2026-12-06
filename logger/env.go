package logger

import (
	"os"
	"strconv"
	"strings"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// Environment variables every service uses to control application log
// verbosity. The same names and semantics apply to the Rust service.
const (
	// EnvDebug turns on verbose application logging (all levels, including debug).
	EnvDebug = "DEBUG"
	// EnvLogLevel optionally overrides the level explicitly
	// (debug|info|warn|error). When valid it wins over EnvDebug.
	EnvLogLevel = "LOG_LEVEL"
)

// defaultLevel is used when neither variable asks for something more verbose,
// so a deployment that sets nothing logs only warnings and errors from the
// application. HTTP request/response logs are unaffected: they go through
// NewAccess, which is never filtered by level.
const defaultLevel = zapcore.WarnLevel

// ResolveLevel maps the DEBUG and LOG_LEVEL values to a zap level.
//
//	LOG_LEVEL valid          -> that level
//	DEBUG true               -> debug
//	anything else            -> warn
//
// An empty or unrecognized LOG_LEVEL is ignored rather than falling back to
// debug, so a typo can never switch verbose logging on in production.
func ResolveLevel(debug, level string) zapcore.Level {
	if lvl, ok := parseExplicitLevel(level); ok {
		return lvl
	}
	if on, err := strconv.ParseBool(strings.TrimSpace(debug)); err == nil && on {
		return zapcore.DebugLevel
	}
	return defaultLevel
}

// LevelFromEnv resolves the level from the DEBUG and LOG_LEVEL environment variables.
func LevelFromEnv() zapcore.Level {
	return ResolveLevel(os.Getenv(EnvDebug), os.Getenv(EnvLogLevel))
}

// FromEnv builds the standard application logger using LevelFromEnv.
func FromEnv(cfg Config) *zap.Logger {
	return New(LevelFromEnv().String(), cfg)
}

func parseExplicitLevel(level string) (zapcore.Level, bool) {
	level = strings.TrimSpace(level)
	if level == "" {
		return defaultLevel, false
	}
	var lvl zapcore.Level
	if err := lvl.UnmarshalText([]byte(level)); err != nil {
		return defaultLevel, false
	}
	return lvl, true
}
