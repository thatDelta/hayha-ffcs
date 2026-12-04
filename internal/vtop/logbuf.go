package vtop

import (
	"fmt"
	"log"
	"sync"
	"time"
)

// logBuf is a goroutine-safe ring of recent log lines shown in the Log screen,
// optionally mirrored to a debug file.
type LogBuf struct {
	mu    sync.Mutex
	lines []string
	max   int
	file  *log.Logger
}

func NewLogBuf(max int, file *log.Logger) *LogBuf { return &LogBuf{max: max, file: file} }

func (l *LogBuf) Printf(format string, a ...any) {
	msg := fmt.Sprintf(format, a...)
	l.mu.Lock()
	l.lines = append(l.lines, time.Now().Format("15:04:05.000")+" "+msg)
	if len(l.lines) > l.max {
		l.lines = l.lines[len(l.lines)-l.max:]
	}
	l.mu.Unlock()
	if l.file != nil {
		l.file.Print(msg)
	}
}

func (l *LogBuf) Tail(n int) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n > len(l.lines) {
		n = len(l.lines)
	}
	out := make([]string, n)
	copy(out, l.lines[len(l.lines)-n:])
	return out
}
