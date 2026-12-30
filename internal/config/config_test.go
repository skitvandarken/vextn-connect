package config

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSaveLoadAndLogRedaction(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("VEXTN_DATA_DIR", dir)

	// Load defaults when file missing.
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load default: %v", err)
	}
	if cfg.DERPURL != DefaultDERPURL || !cfg.AcceptRoutes || !cfg.AcceptDNS {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}

	now := time.Now().UTC().Truncate(time.Second)
	cfg.ServerURL = "https://acme.ctrl.vextn.com"
	cfg.Hostname = "win-01"
	cfg.ActivatedAt = &now
	if err := Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got, err := Load()
	if err != nil {
		t.Fatalf("Load saved: %v", err)
	}
	if got.ServerURL != cfg.ServerURL || got.Hostname != cfg.Hostname {
		t.Fatalf("roundtrip mismatch: %+v", got)
	}

	AppendLog("info", "tailscale up --authkey=tskey-auth-verysecret")
	lines := TailLog(5)
	if len(lines) != 1 {
		t.Fatalf("expected 1 log line, got %d", len(lines))
	}
	if strings.Contains(lines[0], "verysecret") {
		t.Fatalf("secret leaked into log: %s", lines[0])
	}
	if _, err := os.Stat(LogPath()); err != nil {
		t.Fatalf("log file missing: %v", err)
	}
}

func TestConcurrentSaveAndAppendLog(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("VEXTN_DATA_DIR", dir)

	const workers = 6
	const iters = 25
	var wg sync.WaitGroup
	errCh := make(chan error, workers*iters*2)

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				cfg := Default()
				cfg.ServerURL = fmt.Sprintf("https://t-%d.ctrl.vextn.com", id)
				cfg.Hostname = fmt.Sprintf("host-%d-%d", id, i)
				if err := Save(cfg); err != nil {
					errCh <- fmt.Errorf("Save(%d,%d): %w", id, i, err)
				}
				if _, err := Load(); err != nil {
					errCh <- fmt.Errorf("Load(%d,%d): %w", id, i, err)
				}
				AppendLog("info", fmt.Sprintf("worker=%d iter=%d", id, i))
			}
		}(w)
	}
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatal(err)
	}
	lines := TailLog(workers * iters)
	if len(lines) != workers*iters {
		t.Fatalf("expected %d log lines, got %d", workers*iters, len(lines))
	}
}
