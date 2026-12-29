package daemon

import (
	"sync"
	"testing"

	"github.com/bethropolis/kcd/internal/config"
)

func TestLiveLogLevelReflectsReloadWithoutMutatingConfig(t *testing.T) {
	cfg := config.Defaults()
	env := &transportEnv{cfg: cfg}
	if got := configAPIValuesForEnv(env)["log_level"]; got != cfg.LogLevel {
		t.Fatalf("initial log_level = %v, want startup value %q", got, cfg.LogLevel)
	}

	env.setLiveLogLevel("debug")
	if cfg.LogLevel == "debug" {
		t.Fatal("setLiveLogLevel mutated the shared config struct")
	}
	if got := configAPIValuesForEnv(env)["log_level"]; got != "debug" {
		t.Fatalf("log_level after reload = %v, want debug", got)
	}

	// Concurrent writer (SIGHUP reload goroutine) and readers (config_get
	// handlers) must be race-free.
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				env.setLiveLogLevel("warn")
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				_ = configAPIValuesForEnv(env)
			}
		}()
	}
	wg.Wait()
}
