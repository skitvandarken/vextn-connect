//go:build linux

package gui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/skitvandarken/vextn-connect/internal/engine"
)

type stubGUIRunner struct{}

func (stubGUIRunner) Run(_ context.Context, _ string, args ...string) (string, error) {
	if len(args) > 0 && args[0] == "status" {
		return `{"Version":"1.80.0","BackendState":"Running","Self":{"HostName":"ubuntu-01","TailscaleIPs":["100.64.3.10"],"Online":true}}`, nil
	}
	return "", nil
}

type stubGUISys struct{}

func (stubGUISys) FindTailscaleCLI() string                                             { return "/usr/bin/tailscale" }
func (stubGUISys) IsAdmin() bool                                                        { return true }
func (stubGUISys) WriteTailscalePolicy(string) error                                    { return nil }
func (stubGUISys) EnsureTailscaleInstalled(context.Context, string, func(string)) error { return nil }
func (stubGUISys) HardenEngineUI(context.Context) error                                 { return nil }
func (stubGUISys) ServiceRunning(context.Context) (bool, bool, string) {
	return true, true, "em execucao"
}
func (stubGUISys) RestartService(context.Context) error              { return nil }
func (stubGUISys) FlushDNS(context.Context) error                    { return nil }
func (stubGUISys) InstallWatchdogTask(context.Context, string) error { return nil }
func (stubGUISys) UninstallWatchdogTask(context.Context) error       { return nil }

func TestLinuxGUITokenGuardAndStatusEndpoint(t *testing.T) {
	t.Setenv("VEXTN_DATA_DIR", t.TempDir())
	eng := &engine.Engine{Run: stubGUIRunner{}, Sys: stubGUISys{}}
	ui := newLinuxUI(eng, "test-secret-token")
	srv := httptest.NewServer(ui.routes())
	defer srv.Close()

	// Without token -> 403 Forbidden.
	resp, err := http.Get(srv.URL + "/api/status")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 without token, got %d", resp.StatusCode)
	}

	// With valid token -> 200 OK with parsed status.
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/status", nil)
	req.Header.Set("X-Vextn-Token", "test-secret-token")
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with valid token, got %d", resp2.StatusCode)
	}
	var got struct {
		OK         bool   `json:"ok"`
		StateLabel string `json:"stateLabel"`
		PrimaryIP  string `json:"primaryIp"`
	}
	if err := json.NewDecoder(resp2.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if !got.OK || got.StateLabel != "Ligado" || got.PrimaryIP != "100.64.3.10" {
		t.Fatalf("unexpected GUI status response: %+v", got)
	}

	// Index HTML with valid token renders Brand Book GUI.
	resp3, err := http.Get(srv.URL + "/?t=test-secret-token")
	if err != nil {
		t.Fatal(err)
	}
	defer resp3.Body.Close()
	if resp3.StatusCode != http.StatusOK || !strings.Contains(resp3.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("expected 200 text/html for index, got %d %s", resp3.StatusCode, resp3.Header.Get("Content-Type"))
	}
}
