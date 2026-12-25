package engine

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/skitvandarken/vextn-connect/internal/activation"
	"github.com/skitvandarken/vextn-connect/internal/config"
)

type fakeRunner struct {
	cmds    [][]string
	outputs map[string]string
	errs    map[string]error
}

func (f *fakeRunner) Run(_ context.Context, name string, args ...string) (string, error) {
	full := append([]string{name}, args...)
	f.cmds = append(f.cmds, full)
	key := ""
	if len(args) > 0 {
		key = args[0]
	}
	return f.outputs[key], f.errs[key]
}

type fakeSys struct {
	cli        string
	installed  bool
	running    bool
	policyURL  string
	restarted  bool
	flushedDNS bool
}

func (s *fakeSys) FindTailscaleCLI() string { return s.cli }
func (s *fakeSys) IsAdmin() bool            { return true }
func (s *fakeSys) WriteTailscalePolicy(u string) error {
	s.policyURL = u
	return nil
}
func (s *fakeSys) HardenEngineUI(context.Context) error { return nil }

func (s *fakeSys) EnsureTailscaleInstalled(_ context.Context, _ string, _ func(string)) error {
	s.installed = true
	if s.cli == "" {
		s.cli = "tailscale.exe"
	}
	return nil
}
func (s *fakeSys) ServiceRunning(context.Context) (bool, bool, string) {
	return s.installed, s.running, "em execucao"
}
func (s *fakeSys) RestartService(context.Context) error {
	s.restarted = true
	s.running = true
	return nil
}
func (s *fakeSys) FlushDNS(context.Context) error {
	s.flushedDNS = true
	return nil
}
func (s *fakeSys) InstallWatchdogTask(context.Context, string) error { return nil }
func (s *fakeSys) UninstallWatchdogTask(context.Context) error       { return nil }

func TestActivateRepairAndStatus(t *testing.T) {
	t.Setenv("VEXTN_DATA_DIR", t.TempDir())
	fr := &fakeRunner{
		outputs: map[string]string{
			"status": `{"Version":"1.80.0","BackendState":"Running","Self":{"HostName":"win-hq","DNSName":"win-hq.vextn.internal.","TailscaleIPs":["100.64.2.15","fd7a:7e57:2::15"],"Online":true,"Relay":"lad"}}`,
		},
		errs: map[string]error{},
	}
	fs := &fakeSys{cli: "tailscale.exe", installed: true, running: true}
	eng := &Engine{Run: fr, Sys: fs}

	err := eng.Activate(context.Background(), activation.Payload{
		ServerURL:       "https://acme.ctrl.vextn.com",
		AuthKey:         "tskey-auth-secret99",
		AdvertiseRoutes: "10.10.0.0/24",
	}, nil)
	if err != nil {
		t.Fatalf("Activate: %v", err)
	}
	if fs.policyURL != "https://acme.ctrl.vextn.com" {
		t.Fatalf("expected policy URL saved, got %q", fs.policyURL)
	}
	cfg, _ := config.Load()
	if cfg.ServerURL != "https://acme.ctrl.vextn.com" || cfg.AdvertiseRoutes != "10.10.0.0/24" {
		t.Fatalf("saved config mismatch: %+v", cfg)
	}

	st := eng.Status(context.Background())
	if !st.Connected || st.PrimaryIP() != "100.64.2.15" || !strings.Contains(st.TunnelMode, "DERP") {
		t.Fatalf("unexpected status: %+v", st)
	}

	if err := eng.Repair(context.Background(), nil); err != nil {
		t.Fatalf("Repair: %v", err)
	}
	if !fs.restarted || !fs.flushedDNS {
		t.Fatalf("expected restart and dns flush: restarted=%v dns=%v", fs.restarted, fs.flushedDNS)
	}
}

func TestRepairDetectsExpiredSession(t *testing.T) {
	t.Setenv("VEXTN_DATA_DIR", t.TempDir())
	_ = config.Save(config.Config{ServerURL: "https://acme.ctrl.vextn.com", AcceptRoutes: true, AcceptDNS: true})
	fr := &fakeRunner{
		outputs: map[string]string{"up": "Logged out; login required"},
		errs:    map[string]error{"up": errors.New("exit 1")},
	}
	fs := &fakeSys{cli: "tailscale.exe", installed: true, running: true}
	eng := &Engine{Run: fr, Sys: fs}

	err := eng.Repair(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "Reativar") {
		t.Fatalf("expected reauth hint error, got %v", err)
	}
}
