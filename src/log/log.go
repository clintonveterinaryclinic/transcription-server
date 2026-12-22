package log

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

type Logger struct {
	out *os.File
}

var (
	instance *Logger
	once     sync.Once
)

// Get
//
// # Returns
//
//   - *Logger:
func Get() *Logger {
	once.Do(func() {
		instance = &Logger{out: os.Stdout}
	})
	return instance
}

// logf
//
// # Parameters
//
//   - level:
//   - format:
//   - args:
func (l *Logger) logf(level, format string, args ...any) {
	_, file, line, ok := runtime.Caller(3)
	if !ok {
		file, line = "???", 0
	}

	ts := time.Now().Format("15:04:05")
	color := levelColor(level)
	fmt.Fprintf(l.out, "%s[%s]%s\t%s[%s] %s:%d%s %s\n",
		color, level, colorReset,
		colorGray, ts, filepath.Base(file), line, colorReset,
		fmt.Sprintf(format, args...),
	)
}

// info
//
// # Parameters
//
//   - format:
//   - args:
func (l *Logger) info(format string, args ...any) { l.logf("INFO", format, args...) }

// warn
//
// # Parameters
//
//   - format:
//   - args:
func (l *Logger) warn(format string, args ...any) { l.logf("WARN", format, args...) }

// error
//
// # Parameters
//
//   - format:
//   - args:
func (l *Logger) error(format string, args ...any) { l.logf("ERROR", format, args...) }

// debug
//
// # Parameters
//
//   - format:
//   - args:
func (l *Logger) debug(format string, args ...any) { l.logf("DEBUG", format, args...) }

// Debug
//
// # Parameters
//
//   - format:
//   - args:
func Debug(format string, args ...any) { Get().debug(format, args...) }

// Info
//
// # Parameters
//
//   - format:
//   - args:
func Info(format string, args ...any) { Get().info(format, args...) }

// Warn
//
// # Parameters
//
//   - format:
//   - args:
func Warn(format string, args ...any) { Get().warn(format, args...) }

// Error
//
// # Parameters
//
//   - format:
//   - args:
func Error(format string, args ...any) { Get().error(format, args...) }

// Abort
//
// # Parameters
//
//   - format:
//   - args:
func Abort(format string, args ...any) { Get().error(format, args...); os.Exit(1) }
