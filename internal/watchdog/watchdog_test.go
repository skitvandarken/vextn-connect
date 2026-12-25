package watchdog

import (
	"context"
	"errors"
	"testing"

	"github.com/skitvandarken/vextn-connect/internal/config"
	"github.com/skitvandarken/vextn-connect/internal/engine"
)

type wdRunner struct {
	statusOut string
	upErr     error
}

func (r *wdRunner) Run(_ context.Context, _ string, args ...string) (string, error) {
	if len(args) > 0 && args[0] == "status" {
		return r.statusOut, nil
	}
	return "", r.upErr
}

type wdSys struct{ restarts int }

func (s *wdSys) FindTailscaleCLI() string                                             { return "tailscale.exe" }
func (s *wdSys) IsAdmin() bool                                                        { return true }
func (s *wdSys) WriteTailscalePolicy(string) error                                    { return nil }
func (s *wdSys) EnsureTailscaleInstalled(context.Context, string, func(string)) error { return nil }
func (s *wdSys) HardenEngineUI(context.Context) error                                 { return nil }
func (s *wdSys) ServiceRunning(context.Context) (bool, bool, string)                  { return true, false, "parado" }
func (s *wdSys) RestartService(context.Context) error                                 { s.restarts++; return nil }
func (s *wdSys) FlushDNS(context.Context) error                                       { return nil }
func (s *wdSys) InstallWatchdogTask(context.Context, string) error                    { return nil }
func (s *wdSys) UninstallWatchdogTask(context.Context) error                          { return nil }

func TestWatchdogRespectsManualDisconnect(t *testing.T) {
	t.Setenv("VEXTN_DATA_DIR", t.TempDir())
	_ = config.Save(config.Config{ServerURL: "https://acme.ctrl.vextn.com", UserDisconnected: true})
	sys := &wdSys{}
	eng := &engine.Engine{Run: &wdRunner{statusOut: `{"BackendState":"Stopped"}`}, Sys: sys}

	res := RunOnce(context.Background(), eng)
	if res.Action != "paused" || sys.restarts != 0 {
		t.Fatalf("expected paused with 0 restarts, got %+v (restarts=%d)", res, sys.restarts)
	}
}

func TestWatchdogRecoversAndAppliesBackoffOnFailure(t *testing.T) {
	t.Setenv("VEXTN_DATA_DIR", t.TempDir())
	_ = config.Save(config.Config{ServerURL: "https://acme.ctrl.vextn.com"})
	sys := &wdSys{}
	runner := &wdRunner{statusOut: `{"BackendState":"Stopped"}`, upErr: errors.New("no internet")}
	eng := &engine.Engine{Run: runner, Sys: sys}

	first := RunOnce(context.Background(), eng)
	if first.Action != "failed" || sys.restarts != 1 {
		t.Fatalf("expected first failure + 1 restart, got %+v (restarts=%d)", first, sys.restarts)
	}
	second := RunOnce(context.Background(), eng)
	if second.Action != "cooldown" || sys.restarts != 1 {
		t.Fatalf("expected cooldown without extra restart, got %+v (restarts=%d)", second, sys.restarts)
	}

	// Reset and verify successful auto-repair.
	_ = config.Save(config.Config{ServerURL: "https://acme.ctrl.vextn.com"})
	runner.upErr = nil
	okRes := RunOnce(context.Background(), eng)
	if okRes.Action != "repaired" {
		t.Fatalf("expected repaired, got %+v", okRes)
	}
}
