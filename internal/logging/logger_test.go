package logging

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestInitLoggerRejectsSymlinkLogFile(t *testing.T) {
	logDir := t.TempDir()
	target := filepath.Join(t.TempDir(), "outside.log")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	logFile := filepath.Join(logDir, fmt.Sprintf("gaur-%s.log", time.Now().Format("2006-01-02")))
	if err := os.Symlink(target, logFile); err != nil {
		t.Fatal(err)
	}

	if err := InitLogger(LogLevelInfo, logDir); err == nil {
		CloseLogger()
		t.Fatal("expected InitLogger to reject symlink log file")
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "keep" {
		t.Fatalf("symlink target was modified: %q, err=%v", data, err)
	}
}

func TestConcurrentSetLevelAndLogInfo(t *testing.T) {
	if err := InitLogger(LogLevelInfo, t.TempDir()); err != nil {
		t.Fatalf("InitLogger failed: %v", err)
	}
	defer CloseLogger()

	levels := []LogLevel{
		LogLevelOff,
		LogLevelError,
		LogLevelWarn,
		LogLevelInfo,
		LogLevelDebug,
		LogLevelVerbose,
	}

	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				SetLogLevel(levels[(i+id)%len(levels)])
			}
		}(g)
	}
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				LogInfo("RACE", "worker %d iteration %d", id, i)
			}
		}(g)
	}
	wg.Wait()
}
