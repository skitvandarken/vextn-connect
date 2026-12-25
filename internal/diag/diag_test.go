package diag

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/skitvandarken/vextn-connect/internal/config"
	"github.com/skitvandarken/vextn-connect/internal/engine"
)

type stubRunner struct{ statusJSON string }

func (s stubRunner) Run(_ context.Context, _ string, args ...string) (string, error) {
	if len(args) > 0 && args[0] == "status" {
		return s.statusJSON, nil
	}
	return "Report:\n\t* UDP: true", nil
}

type stubSys struct {
	installed bool
	running   bool
}

func (s stubSys) FindTailscaleCLI() string                                             { return "tailscale.exe" }
func (s stubSys) IsAdmin() bool                                                        { return true }
func (s stubSys) WriteTailscalePolicy(string) error                                    { return nil }
func (s stubSys) EnsureTailscaleInstalled(context.Context, string, func(string)) error { return nil }
func (stubSys) HardenEngineUI(context.Context) error                                   { return nil }
func (s stubSys) ServiceRunning(context.Context) (bool, bool, string) {
	return s.installed, s.running, "em execucao"
}
func (s stubSys) RestartService(context.Context) error              { return nil }
func (s stubSys) FlushDNS(context.Context) error                    { return nil }
func (s stubSys) InstallWatchdogTask(context.Context, string) error { return nil }
func (s stubSys) UninstallWatchdogTask(context.Context) error       { return nil }

func TestDiagFiveChecksHealthy(t *testing.T) {
	t.Setenv("VEXTN_DATA_DIR", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	_ = config.Save(config.Config{
		ServerURL:    srv.URL,
		DERPURL:      srv.URL,
		AcceptRoutes: true,
		AcceptDNS:    true,
	})
	eng := &engine.Engine{
		Run: stubRunner{statusJSON: `{"Version":"1.80.0","BackendState":"Running","Self":{"HostName":"pc-01","TailscaleIPs":["100.64.1.5"],"Online":true}}`},
		Sys: stubSys{installed: true, running: true},
	}
	r := New(eng)
	r.InternetFn = func(context.Context) error { return nil }

	rep := r.Run(context.Background(), true)
	if len(rep.Checks) != 5 {
		t.Fatalf("expected 5 checks, got %d", len(rep.Checks))
	}
	for _, c := range rep.Checks {
		if !c.OK {
			t.Fatalf("check %s unexpectedly failed: %+v", c.ID, c)
		}
	}
	txt := FormatReport(rep)
	if !strings.Contains(txt, "100.64.1.5") || !strings.Contains(txt, "[OK   ] Plano de controlo") {
		t.Fatalf("unexpected formatted report:\n%s", txt)
	}
}
