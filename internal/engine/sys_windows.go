//go:build windows

package engine

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/skitvandarken/vextn-connect/internal/config"
)

var (
	modAdvapi32 = syscall.NewLazyDLL("advapi32.dll")
	modShell32  = syscall.NewLazyDLL("shell32.dll")
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")

	procRegCreateKeyExW = modAdvapi32.NewProc("RegCreateKeyExW")
	procRegSetValueExW  = modAdvapi32.NewProc("RegSetValueExW")
	procRegCloseKey     = modAdvapi32.NewProc("RegCloseKey")

	procIsUserAnAdmin = modShell32.NewProc("IsUserAnAdmin")
	procShellExecuteW = modShell32.NewProc("ShellExecuteW")

	procOpenClipboard    = modUser32.NewProc("OpenClipboard")
	procCloseClipboard   = modUser32.NewProc("CloseClipboard")
	procEmptyClipboard   = modUser32.NewProc("EmptyClipboard")
	procSetClipboardData = modUser32.NewProc("SetClipboardData")

	procGlobalAlloc   = modKernel32.NewProc("GlobalAlloc")
	procGlobalLock    = modKernel32.NewProc("GlobalLock")
	procGlobalUnlock  = modKernel32.NewProc("GlobalUnlock")
	procGlobalFree    = modKernel32.NewProc("GlobalFree")
	procRtlMoveMemory = modKernel32.NewProc("RtlMoveMemory")
)

const (
	hkeyLocalMachine  = 0x80000002
	keySetValue       = 0x0002
	keyCreateSubKey   = 0x0004
	keyWow6464Key     = 0x0100
	regSZ             = 1
	cfUnicodeText     = 13
	gmemMoveable      = 0x0002
	swHide            = 0
	swShowNormal      = 1
	watchdogTaskName  = "vextn-watchdog"
	tailscaleRegPath  = `SOFTWARE\Tailscale IPN`
	tailscaleSvcName  = "Tailscale"
)

type defaultRunner struct{}

func (defaultRunner) Run(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return buf.String(), err
}

type defaultSysOps struct{}

func (defaultSysOps) FindTailscaleCLI() string {
	candidates := []string{
		filepath.Join(os.Getenv("ProgramFiles"), "Tailscale", "tailscale.exe"),
		`C:\Program Files\Tailscale\tailscale.exe`,
		`C:\Program Files (x86)\Tailscale\tailscale.exe`,
	}
	for _, p := range candidates {
		if p != "" {
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
	}
	if p, err := exec.LookPath("tailscale.exe"); err == nil {
		return p
	}
	return ""
}

func (defaultSysOps) IsAdmin() bool {
	r, _, _ := procIsUserAnAdmin.Call()
	return r != 0
}

func (defaultSysOps) WriteTailscalePolicy(serverURL string) error {
	subkey, err := syscall.UTF16PtrFromString(tailscaleRegPath)
	if err != nil {
		return err
	}
	var hKey uintptr
	r, _, _ := procRegCreateKeyExW.Call(
		uintptr(hkeyLocalMachine),
		uintptr(unsafe.Pointer(subkey)),
		0,
		0,
		0,
		uintptr(keySetValue|keyCreateSubKey|keyWow6464Key),
		0,
		uintptr(unsafe.Pointer(&hKey)),
		0,
	)
	if r != 0 {
		return fmt.Errorf("RegCreateKeyExW falhou (codigo %d — execute como Administrador)", r)
	}
	defer procRegCloseKey.Call(hKey)

	if err := regSetSZ(hKey, "UnattendedMode", "always"); err != nil {
		return err
	}
	if strings.TrimSpace(serverURL) != "" {
		if err := regSetSZ(hKey, "LoginURL", strings.TrimRight(strings.TrimSpace(serverURL), "/")); err != nil {
			return err
		}
	}
	return nil
}

func regSetSZ(hKey uintptr, name, value string) error {
	nPtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	vSlice, err := syscall.UTF16FromString(value)
	if err != nil {
		return err
	}
	r, _, _ := procRegSetValueExW.Call(
		hKey,
		uintptr(unsafe.Pointer(nPtr)),
		0,
		uintptr(regSZ),
		uintptr(unsafe.Pointer(&vSlice[0])),
		uintptr(len(vSlice)*2),
	)
	if r != 0 {
		return fmt.Errorf("RegSetValueExW(%s) falhou (codigo %d)", name, r)
	}
	return nil
}

func (s defaultSysOps) EnsureTailscaleInstalled(ctx context.Context, serverURL string, logFn func(string)) error {
	if s.FindTailscaleCLI() != "" {
		return nil
	}
	msiURL := config.DefaultMSIURL
	if runtime.GOARCH == "arm64" {
		msiURL = config.DefaultMSIARMURL
	}
	if custom := strings.TrimSpace(os.Getenv("VEXTN_TAILSCALE_MSI_URL")); custom != "" {
		msiURL = custom
	}
	if logFn != nil {
		logFn("A transferir instalador oficial Tailscale MSI...")
	}
	dlCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(dlCtx, http.MethodGet, msiURL, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("transferir MSI: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("transferir MSI: HTTP %d", resp.StatusCode)
	}
	msiPath := filepath.Join(os.TempDir(), "vextn-tailscale-setup.msi")
	f, err := os.Create(msiPath)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	defer os.Remove(msiPath)

	if logFn != nil {
		logFn("A instalar servico Tailscale silenciosamente...")
	}
	args := []string{"/i", msiPath, "/qn", "/norestart", "TS_UNATTENDEDMODE=always"}
	if strings.TrimSpace(serverURL) != "" {
		args = append(args, "TS_LOGINURL="+strings.TrimRight(strings.TrimSpace(serverURL), "/"))
	}
	instCtx, cancel2 := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel2()
	out, err := (defaultRunner{}).Run(instCtx, "msiexec.exe", args...)
	if err != nil {
		return fmt.Errorf("msiexec falhou: %v (%s)", err, strings.TrimSpace(out))
	}
	// Aguardar servico inicializar.
	time.Sleep(2 * time.Second)
	return nil
}

func (defaultSysOps) ServiceRunning(ctx context.Context) (bool, bool, string) {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := (defaultRunner{}).Run(cctx, "sc.exe", "query", tailscaleSvcName)
	upper := strings.ToUpper(out)
	if err != nil && (strings.Contains(upper, "1060") || strings.Contains(upper, "DOES NOT EXIST")) {
		return false, false, "servico nao instalado"
	}
	if strings.Contains(upper, "RUNNING") {
		return true, true, "em execucao"
	}
	if strings.Contains(upper, "START_PENDING") {
		return true, false, "a iniciar"
	}
	if strings.Contains(upper, "STOPPED") {
		return true, false, "parado"
	}
	if err != nil {
		return false, false, strings.TrimSpace(err.Error())
	}
	return true, false, "estado desconhecido"
}

func (s defaultSysOps) RestartService(ctx context.Context) error {
	r := defaultRunner{}
	cctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	_, _ = r.Run(cctx, "sc.exe", "config", tailscaleSvcName, "start=", "auto")
	_, _ = r.Run(cctx, "sc.exe", "stop", tailscaleSvcName)
	for i := 0; i < 10; i++ {
		_, running, _ := s.ServiceRunning(cctx)
		if !running {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	out, err := r.Run(cctx, "sc.exe", "start", tailscaleSvcName)
	if err != nil && !strings.Contains(strings.ToUpper(out), "1056") { // 1056 = already running
		return fmt.Errorf("sc start Tailscale: %v (%s)", err, strings.TrimSpace(out))
	}
	for i := 0; i < 12; i++ {
		_, running, _ := s.ServiceRunning(cctx)
		if running {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("servico Tailscale nao ficou ativo apos reinicio")
}

func (defaultSysOps) FlushDNS(ctx context.Context) error {
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	_, err := (defaultRunner{}).Run(cctx, "ipconfig.exe", "/flushdns")
	return err
}

func (defaultSysOps) InstallWatchdogTask(ctx context.Context, exePath string) error {
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tr := fmt.Sprintf(`"%s" watchdog`, exePath)
	out, err := (defaultRunner{}).Run(cctx, "schtasks.exe",
		"/Create",
		"/TN", watchdogTaskName,
		"/TR", tr,
		"/SC", "MINUTE",
		"/MO", "2",
		"/RU", "SYSTEM",
		"/RL", "HIGHEST",
		"/F",
	)
	if err != nil {
		return fmt.Errorf("schtasks create: %v (%s)", err, strings.TrimSpace(out))
	}
	return nil
}

func (defaultSysOps) UninstallWatchdogTask(ctx context.Context) error {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := (defaultRunner{}).Run(cctx, "schtasks.exe", "/Delete", "/TN", watchdogTaskName, "/F")
	if err != nil {
		return fmt.Errorf("schtasks delete: %v (%s)", err, strings.TrimSpace(out))
	}
	return nil
}

// ElevateSelf relanca o proprio executavel com pedido UAC ("runas") para acoes
// administrativas (instalar MSI, reiniciar servico, gravar registo HKLM).
func ElevateSelf(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	verb, _ := syscall.UTF16PtrFromString("runas")
	file, _ := syscall.UTF16PtrFromString(exe)
	var quoted []string
	for _, a := range args {
		quoted = append(quoted, syscall.EscapeArg(a))
	}
	params, _ := syscall.UTF16PtrFromString(strings.Join(quoted, " "))
	dir, _ := syscall.UTF16PtrFromString(filepath.Dir(exe))
	r, _, callErr := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(file)),
		uintptr(unsafe.Pointer(params)),
		uintptr(unsafe.Pointer(dir)),
		uintptr(swHide),
	)
	if r <= 32 {
		return fmt.Errorf("elevacao UAC cancelada ou recusada (codigo %d: %v)", r, callErr)
	}
	return nil
}

// CopyToClipboard copia texto UTF-16 diretamente para a area de transferencia do Windows.
func CopyToClipboard(text string) error {
	utf16, err := syscall.UTF16FromString(text)
	if err != nil {
		return err
	}
	if r, _, err := procOpenClipboard.Call(0); r == 0 {
		return fmt.Errorf("OpenClipboard: %v", err)
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()

	size := uintptr(len(utf16) * 2)
	hMem, _, err := procGlobalAlloc.Call(gmemMoveable, size)
	if hMem == 0 {
		return fmt.Errorf("GlobalAlloc: %v", err)
	}
	ptr, _, err := procGlobalLock.Call(hMem)
	if ptr == 0 {
		procGlobalFree.Call(hMem)
		return fmt.Errorf("GlobalLock: %v", err)
	}
	procRtlMoveMemory.Call(ptr, uintptr(unsafe.Pointer(&utf16[0])), size)
	procGlobalUnlock.Call(hMem)

	if r, _, err := procSetClipboardData.Call(cfUnicodeText, hMem); r == 0 {
		procGlobalFree.Call(hMem)
		return fmt.Errorf("SetClipboardData: %v", err)
	}
	return nil
}
