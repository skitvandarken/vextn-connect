//go:build !windows && !linux

package engine

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
)

type defaultRunner struct{}

func (defaultRunner) Run(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return buf.String(), err
}

type defaultSysOps struct{}

func (defaultSysOps) FindTailscaleCLI() string {
	p, _ := exec.LookPath("tailscale")
	return p
}

func (defaultSysOps) IsAdmin() bool { return false }

func (defaultSysOps) WriteTailscalePolicy(string) error { return nil }

func (defaultSysOps) EnsureTailscaleInstalled(context.Context, string, func(string)) error {
	return errors.New("instalacao automatica MSI suportada apenas em Windows")
}

func (defaultSysOps) HardenEngineUI(context.Context) error { return nil }

func (defaultSysOps) ServiceRunning(context.Context) (bool, bool, string) {
	return false, false, "apenas suportado em Windows"
}

func (defaultSysOps) RestartService(context.Context) error {
	return errors.New("reinicio de servico Windows nao disponivel neste SO")
}

func (defaultSysOps) FlushDNS(context.Context) error { return nil }

func (defaultSysOps) InstallWatchdogTask(context.Context, string) error {
	return errors.New("schtasks disponivel apenas em Windows")
}

func (defaultSysOps) UninstallWatchdogTask(context.Context) error {
	return errors.New("schtasks disponivel apenas em Windows")
}

func ElevateSelf([]string) error {
	return errors.New("elevacao UAC disponivel apenas em Windows")
}

func CopyToClipboard(string) error {
	return errors.New("clipboard nativo disponivel apenas em Windows")
}
