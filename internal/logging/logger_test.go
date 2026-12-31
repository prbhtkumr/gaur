package logging

import (
	"sync"
	"testing"
)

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
