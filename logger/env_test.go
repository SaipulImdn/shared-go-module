package logger

import (
	"testing"

	"go.uber.org/zap/zapcore"
)

func TestResolveLevel(t *testing.T) {
	cases := []struct {
		name         string
		debug, level string
		want         zapcore.Level
	}{
		{"nothing set -> warn", "", "", zapcore.WarnLevel},
		{"DEBUG false -> warn", "false", "", zapcore.WarnLevel},
		{"DEBUG true -> debug", "true", "", zapcore.DebugLevel},
		{"DEBUG 1 -> debug", "1", "", zapcore.DebugLevel},
		{"DEBUG garbage -> warn", "maybe", "", zapcore.WarnLevel},
		{"LOG_LEVEL info overrides", "false", "info", zapcore.InfoLevel},
		{"LOG_LEVEL beats DEBUG true", "true", "error", zapcore.ErrorLevel},
		{"LOG_LEVEL uppercase", "", "INFO", zapcore.InfoLevel},
		{"LOG_LEVEL invalid ignored", "", "verbose", zapcore.WarnLevel},
		{"LOG_LEVEL invalid still honours DEBUG", "true", "verbose", zapcore.DebugLevel},
		{"whitespace trimmed", " true ", " ", zapcore.DebugLevel},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ResolveLevel(c.debug, c.level); got != c.want {
				t.Errorf("ResolveLevel(%q, %q) = %v, want %v", c.debug, c.level, got, c.want)
			}
		})
	}
}

func TestLevelFromEnv(t *testing.T) {
	t.Setenv(EnvDebug, "true")
	t.Setenv(EnvLogLevel, "")
	if got := LevelFromEnv(); got != zapcore.DebugLevel {
		t.Errorf("LevelFromEnv() = %v, want debug", got)
	}
	t.Setenv(EnvDebug, "false")
	if got := LevelFromEnv(); got != zapcore.WarnLevel {
		t.Errorf("LevelFromEnv() = %v, want warn", got)
	}
}

// With DEBUG off the application logger drops debug and info but keeps
// warn/error; the access logger must keep passing everything through.
func TestFromEnv_FiltersAppButNotAccess(t *testing.T) {
	t.Setenv(EnvDebug, "false")
	t.Setenv(EnvLogLevel, "")
	dir := t.TempDir()

	app := FromEnv(Config{Dir: dir})
	if app.Core().Enabled(zapcore.DebugLevel) || app.Core().Enabled(zapcore.InfoLevel) {
		t.Error("app logger must not emit debug/info when DEBUG is off")
	}
	if !app.Core().Enabled(zapcore.WarnLevel) || !app.Core().Enabled(zapcore.ErrorLevel) {
		t.Error("app logger must keep warn/error when DEBUG is off")
	}

	access := NewAccess(Config{Dir: dir})
	if !access.Core().Enabled(zapcore.InfoLevel) {
		t.Error("access logger must always emit request/response logs")
	}
}
