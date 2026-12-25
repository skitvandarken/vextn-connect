//go:build linux

package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	linuxTailscaleSvc    = "tailscaled"
	linuxWatchdogService = "/etc/systemd/system/vextn-watchdog.service"
	linuxWatchdogTimer   = "/etc/systemd/system/vextn-watchdog.timer"
	linuxPolicyEnvFile   = "/etc/vextn/control-plane.env"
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
	for _, p := range []string{"/usr/bin/tailscale", "/usr/local/bin/tailscale", "/sbin/tailscale"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	if p, err := exec.LookPath("tailscale"); err == nil {
		return p
	}
	return ""
}

func (defaultSysOps) IsAdmin() bool {
	return os.Geteuid() == 0
}

// WriteTailscalePolicy persiste a URL do plano de controlo em /etc/vextn/control-plane.env
// (equivalente Linux da chave HKLM\SOFTWARE\Tailscale IPN no Windows).
func (defaultSysOps) WriteTailscalePolicy(serverURL string) error {
	if os.Geteuid() != 0 {
		return errors.New("privilegios de administrador (root/pkexec) necessarios para gravar /etc/vextn")
	}
	if err := os.MkdirAll(filepath.Dir(linuxPolicyEnvFile), 0o755); err != nil {
		return err
	}
	content := fmt.Sprintf("VEXTN_LOGIN_SERVER=%s\n", strings.TrimRight(strings.TrimSpace(serverURL), "/"))
	return os.WriteFile(linuxPolicyEnvFile, []byte(content), 0o644)
}

func (s defaultSysOps) EnsureTailscaleInstalled(ctx context.Context, _ string, logFn func(string)) error {
	if s.FindTailscaleCLI() != "" {
		return nil
	}
	if os.Geteuid() != 0 {
		return errors.New("privilegios de administrador (root/pkexec) necessarios para instalar o motor de rede")
	}
	if logFn != nil {
		logFn("A instalar o motor de rede para Linux...")
	}
	instCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	script := `set -eu
if command -v curl >/dev/null 2>&1; then
  curl -fsSL https://tailscale.com/install.sh | sh
elif command -v wget >/dev/null 2>&1; then
  wget -qO- https://tailscale.com/install.sh | sh
else
  echo "curl ou wget necessario para transferir o instalador do motor" >&2
  exit 1
fi
`
	out, err := (defaultRunner{}).Run(instCtx, "sh", "-c", script)
	if err != nil {
		return fmt.Errorf("instalar motor Linux: %v (%s)", err, strings.TrimSpace(out))
	}
	return nil
}

func (defaultSysOps) HardenEngineUI(context.Context) error { return nil }

func (defaultSysOps) ServiceRunning(ctx context.Context) (bool, bool, string) {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	r := defaultRunner{}
	out, err := r.Run(cctx, "systemctl", "is-active", linuxTailscaleSvc)
	st := strings.TrimSpace(out)
	if err == nil && st == "active" {
		return true, true, "em execucao"
	}
	if st == "activating" {
		return true, false, "a iniciar"
	}
	loadOut, _ := r.Run(cctx, "systemctl", "show", "-p", "LoadState", "--value", linuxTailscaleSvc)
	if strings.TrimSpace(loadOut) == "not-found" {
		return false, false, "servico nao instalado"
	}
	if st == "inactive" || st == "failed" || st == "deactivating" {
		return true, false, st
	}
	if _, e := exec.LookPath("tailscaled"); e == nil {
		return true, false, firstNonEmpty(st, "parado")
	}
	return false, false, firstNonEmpty(st, "servico nao instalado")
}

func (s defaultSysOps) RestartService(ctx context.Context) error {
	if os.Geteuid() != 0 {
		return errors.New("privilegios de administrador (root/pkexec) necessarios para reiniciar o servico do motor")
	}
	r := defaultRunner{}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_, _ = r.Run(cctx, "systemctl", "enable", linuxTailscaleSvc)
	out, err := r.Run(cctx, "systemctl", "restart", linuxTailscaleSvc)
	if err != nil {
		return fmt.Errorf("reiniciar servico do motor: %v (%s)", err, strings.TrimSpace(out))
	}
	for i := 0; i < 12; i++ {
		_, running, _ := s.ServiceRunning(cctx)
		if running {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return errors.New("servico do motor nao ficou ativo apos reinicio")
}

func (defaultSysOps) FlushDNS(ctx context.Context) error {
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	r := defaultRunner{}
	if p, err := exec.LookPath("resolvectl"); err == nil {
		_, err = r.Run(cctx, p, "flush-caches")
		return err
	}
	if p, err := exec.LookPath("systemd-resolve"); err == nil {
		_, err = r.Run(cctx, p, "--flush-caches")
		return err
	}
	return nil
}

func (defaultSysOps) InstallWatchdogTask(ctx context.Context, exePath string) error {
	if os.Geteuid() != 0 {
		return errors.New("privilegios de administrador (root/pkexec) necessarios para instalar o timer systemd")
	}
	svc := fmt.Sprintf(`[Unit]
Description=vextn Connect — verificacao e auto-recuperacao do tunel privado
After=network-online.target tailscaled.service
Wants=network-online.target

[Service]
Type=oneshot
ExecStart=%s watchdog
`, exePath)
	timer := `[Unit]
Description=vextn Connect — temporizador de auto-recuperacao (2 min)

[Timer]
OnBootSec=1min
OnUnitActiveSec=2min
Unit=vextn-watchdog.service

[Install]
WantedBy=timers.target
`
	if err := os.WriteFile(linuxWatchdogService, []byte(svc), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(linuxWatchdogTimer, []byte(timer), 0o644); err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	r := defaultRunner{}
	if out, err := r.Run(cctx, "systemctl", "daemon-reload"); err != nil {
		return fmt.Errorf("systemctl daemon-reload: %v (%s)", err, strings.TrimSpace(out))
	}
	if out, err := r.Run(cctx, "systemctl", "enable", "--now", "vextn-watchdog.timer"); err != nil {
		return fmt.Errorf("ativar vextn-watchdog.timer: %v (%s)", err, strings.TrimSpace(out))
	}
	return nil
}

func (defaultSysOps) UninstallWatchdogTask(ctx context.Context) error {
	if os.Geteuid() != 0 {
		return errors.New("privilegios de administrador (root/pkexec) necessarios para remover o timer systemd")
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	r := defaultRunner{}
	_, _ = r.Run(cctx, "systemctl", "disable", "--now", "vextn-watchdog.timer")
	_ = os.Remove(linuxWatchdogTimer)
	_ = os.Remove(linuxWatchdogService)
	_, _ = r.Run(cctx, "systemctl", "daemon-reload")
	return nil
}

// ElevateSelf executa o proprio binario via pkexec (PolicyKit grafico nativo)
// para acoes administrativas (ativar, reparar, instalar watchdog) e devolve o output.
func ElevateSelf(args []string) error {
	out, err := ElevateSelfOutput(context.Background(), args)
	if err != nil {
		if strings.TrimSpace(out) != "" {
			return fmt.Errorf("%s", strings.TrimSpace(out))
		}
		return err
	}
	return nil
}

// ElevateSelfOutput corre o proprio executavel via pkexec (ou diretamente se root)
// e devolve stdout+stderr para exibicao na GUI Linux.
func ElevateSelfOutput(ctx context.Context, args []string) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if os.Geteuid() == 0 {
		return (defaultRunner{}).Run(ctx, exe, args...)
	}
	pkexec, err := exec.LookPath("pkexec")
	if err != nil {
		return "", errors.New("pkexec nao encontrado; execute no terminal com sudo vextn-connect " + strings.Join(args, " "))
	}
	full := append([]string{exe}, args...)
	return (defaultRunner{}).Run(ctx, pkexec, full...)
}

// CopyToClipboard copia texto para a area de transferencia em Wayland (wl-copy) ou X11 (xclip/xsel).
func CopyToClipboard(text string) error {
	type tool struct {
		bin  string
		args []string
	}
	candidates := []tool{
		{bin: "wl-copy"},
		{bin: "xclip", args: []string{"-selection", "clipboard"}},
		{bin: "xsel", args: []string{"--clipboard", "--input"}},
	}
	for _, c := range candidates {
		p, err := exec.LookPath(c.bin)
		if err != nil {
			continue
		}
		cmd := exec.Command(p, c.args...)
		cmd.Stdin = strings.NewReader(text)
		if err := cmd.Run(); err == nil {
			return nil
		}
	}
	return errors.New("nenhum utilitario de clipboard encontrado (instale wl-clipboard ou xclip)")
}
