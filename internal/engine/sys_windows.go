//go:build windows

package engine

import (
	"bytes"
	"context"
	"errors"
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
	"github.com/skitvandarken/vextn-connect/internal/version"
)

var (
	modAdvapi32 = syscall.NewLazyDLL("advapi32.dll")
	modOle32    = syscall.NewLazyDLL("ole32.dll")
	modShell32  = syscall.NewLazyDLL("shell32.dll")
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")

	procRegCreateKeyExW     = modAdvapi32.NewProc("RegCreateKeyExW")
	procRegOpenKeyExW       = modAdvapi32.NewProc("RegOpenKeyExW")
	procRegEnumKeyExW       = modAdvapi32.NewProc("RegEnumKeyExW")
	procRegQueryValueExW    = modAdvapi32.NewProc("RegQueryValueExW")
	procRegSetValueExW      = modAdvapi32.NewProc("RegSetValueExW")
	procRegCloseKey         = modAdvapi32.NewProc("RegCloseKey")
	procOpenSCManagerW      = modAdvapi32.NewProc("OpenSCManagerW")
	procOpenServiceW        = modAdvapi32.NewProc("OpenServiceW")
	procQueryServiceStatus  = modAdvapi32.NewProc("QueryServiceStatus")
	procCloseServiceHandle  = modAdvapi32.NewProc("CloseServiceHandle")

	procCoInitializeEx = modOle32.NewProc("CoInitializeEx")
	procCoUninitialize = modOle32.NewProc("CoUninitialize")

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
	hkeyLocalMachine = 0x80000002
	keyRead          = 0x20019
	keySetValue      = 0x0002
	keyCreateSubKey  = 0x0004
	keyWow6432Key    = 0x0200
	keyWow6464Key    = 0x0100
	regSZ            = 1
	regExpandSZ      = 2
	errorNoMoreItems = 259
	errorMoreData    = 234
	cfUnicodeText    = 13
	gmemMoveable     = 0x0002
	swHide           = 0
	swShowNormal     = 1
	watchdogTaskName = "vextn-watchdog"
	tailscaleRegPath = `SOFTWARE\Tailscale IPN`
	uninstallRegPath = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`
	tailscaleSvcName = "Tailscale"

	msiExitOK             = 0
	msiExitNotInstalled   = 1605
	msiExitInProgress     = 1618
	msiExitAnotherVersion = 1638
	msiExitRebootRequired = 3010

	scManagerConnect         = 0x0001
	serviceQueryStatus       = 0x0004
	errorServiceDoesNotExist = 1060
	serviceStopped           = 1
	serviceStartPending      = 2
	serviceStopPending       = 3
	serviceRunning           = 4

	createNoWindow = 0x08000000
	cmdWaitDelay   = 3 * time.Second
)

type serviceStatus struct {
	dwServiceType             uint32
	dwCurrentState            uint32
	dwControlsAccepted        uint32
	dwWin32ExitCode           uint32
	dwServiceSpecificExitCode uint32
	dwCheckPoint              uint32
	dwWaitHint                uint32
}

type defaultRunner struct{}

func (defaultRunner) Run(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	cmd.WaitDelay = cmdWaitDelay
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

func regQueryString(hKey uintptr, name string) string {
	nPtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return ""
	}
	var valType uint32
	var size uint32
	r, _, _ := procRegQueryValueExW.Call(
		hKey,
		uintptr(unsafe.Pointer(nPtr)),
		0,
		uintptr(unsafe.Pointer(&valType)),
		0,
		uintptr(unsafe.Pointer(&size)),
	)
	if (r != 0 && r != errorMoreData) || size == 0 || (valType != regSZ && valType != regExpandSZ) {
		return ""
	}
	buf := make([]uint16, (size+1)/2)
	size = uint32(len(buf) * 2)
	r, _, _ = procRegQueryValueExW.Call(
		hKey,
		uintptr(unsafe.Pointer(nPtr)),
		0,
		uintptr(unsafe.Pointer(&valType)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
	)
	if r != 0 {
		return ""
	}
	return strings.TrimSpace(syscall.UTF16ToString(buf))
}

func findInstalledTailscaleMSIs() (guids []string, displayVersion string) {
	seen := map[string]bool{}
	rootPtr, err := syscall.UTF16PtrFromString(uninstallRegPath)
	if err != nil {
		return nil, ""
	}
	for _, view := range []uintptr{keyRead | keyWow6464Key, keyRead | keyWow6432Key} {
		var hRoot uintptr
		r, _, _ := procRegOpenKeyExW.Call(
			uintptr(hkeyLocalMachine),
			uintptr(unsafe.Pointer(rootPtr)),
			0,
			view,
			uintptr(unsafe.Pointer(&hRoot)),
		)
		if r != 0 {
			continue
		}
		var idx uint32
		nameBuf := make([]uint16, 256)
		for {
			nameLen := uint32(len(nameBuf))
			er, _, _ := procRegEnumKeyExW.Call(
				hRoot,
				uintptr(idx),
				uintptr(unsafe.Pointer(&nameBuf[0])),
				uintptr(unsafe.Pointer(&nameLen)),
				0, 0, 0, 0,
			)
			idx++
			if er == errorNoMoreItems {
				break
			}
			if er != 0 {
				continue
			}
			subName := syscall.UTF16ToString(nameBuf[:nameLen])
			subPtr, serr := syscall.UTF16PtrFromString(subName)
			if serr != nil {
				continue
			}
			var hSub uintptr
			sr, _, _ := procRegOpenKeyExW.Call(
				hRoot,
				uintptr(unsafe.Pointer(subPtr)),
				0,
				view,
				uintptr(unsafe.Pointer(&hSub)),
			)
			if sr != 0 {
				continue
			}
			dispName := regQueryString(hSub, "DisplayName")
			if strings.Contains(strings.ToLower(dispName), "tailscale") {
				if displayVersion == "" {
					if v := ParseEngineVersion(regQueryString(hSub, "DisplayVersion")); v != "" {
						displayVersion = v
					}
				}
				for _, cand := range []string{
					subName,
					regQueryString(hSub, "UninstallString"),
					regQueryString(hSub, "QuietUninstallString"),
				} {
					if g := ExtractProductGUID(cand); g != "" {
						key := strings.ToLower(g)
						if !seen[key] {
							seen[key] = true
							guids = append(guids, g)
						}
					}
				}
			}
			procRegCloseKey.Call(hSub)
		}
		procRegCloseKey.Call(hRoot)
	}
	return guids, displayVersion
}

func (s defaultSysOps) installedEngineVersion(ctx context.Context) string {
	if cli := s.FindTailscaleCLI(); cli != "" {
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		out, err := (defaultRunner{}).Run(cctx, cli, "version")
		cancel()
		if err == nil {
			if v := ParseEngineVersion(out); v != "" {
				return v
			}
		}
	}
	_, regVer := findInstalledTailscaleMSIs()
	return regVer
}

func processRunning(ctx context.Context, imageName string) bool {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := (defaultRunner{}).Run(cctx, "tasklist.exe", "/FI", "IMAGENAME eq "+imageName, "/FO", "CSV", "/NH")
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(out), strings.ToLower(imageName))
}

func killEngineProcesses(ctx context.Context) {
	r := defaultRunner{}
	for _, proc := range []string{"tailscale-ipn.exe", "tailscaled.exe", "tailscale.exe", "tailscale-update.exe"} {
		kctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, _ = r.Run(kctx, "taskkill.exe", "/F", "/T", "/IM", proc)
		cancel()
	}
}

func clearEngineFileLocks(ctx context.Context, cli string) {
	r := defaultRunner{}
	seen := map[string]bool{}
	var candidates []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		key := strings.ToLower(filepath.Clean(p))
		if seen[key] {
			return
		}
		seen[key] = true
		candidates = append(candidates, p)
	}
	if cli != "" {
		add(filepath.Join(filepath.Dir(cli), "tailscale-ipn.exe"))
	}
	if pf := os.Getenv("ProgramFiles"); pf != "" {
		add(filepath.Join(pf, "Tailscale", "tailscale-ipn.exe"))
	}
	add(`C:\Program Files\Tailscale\tailscale-ipn.exe`)
	add(`C:\Program Files (x86)\Tailscale\tailscale-ipn.exe`)

	for _, gui := range candidates {
		if _, err := os.Stat(gui); err != nil {
			continue
		}
		ictx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, _ = r.Run(ictx, "icacls.exe", gui, "/remove:d", "*S-1-5-32-545")
		_, _ = r.Run(ictx, "icacls.exe", gui, "/reset")
		cancel()
	}
}

func (s defaultSysOps) stopAndKillEngine(ctx context.Context, logFn func(string)) {
	r := defaultRunner{}
	cli := s.FindTailscaleCLI()

	if logFn != nil {
		logFn("A encerrar o motor de rede de forma limpa...")
	}
	if cli != "" {
		dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, _ = r.Run(dctx, cli, "down")
		cancel()
	}
	sctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	_, _ = r.Run(sctx, "sc.exe", "stop", tailscaleSvcName)
	cancel()

	for i := 0; i < 20; i++ {
		_, running, _ := s.ServiceRunning(ctx)
		if !running {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}

	killEngineProcesses(ctx)
	for i := 0; i < 20; i++ {
		_, running, _ := s.ServiceRunning(ctx)
		if !running && !processRunning(ctx, "tailscaled.exe") && !processRunning(ctx, "tailscale-ipn.exe") {
			break
		}
		if i == 10 {
			killEngineProcesses(ctx)
		}
		time.Sleep(250 * time.Millisecond)
	}

	// Limpar eventuais regras deny antigas em tailscale-ipn.exe antes do MSI mexer nos ficheiros.
	clearEngineFileLocks(ctx, cli)
}

func ensureDataDir() string {
	dir := config.DataDir()
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

func runMSIExec(ctx context.Context, args []string, allowExitCodes ...int) (int, string, error) {
	allowed := map[int]bool{
		msiExitOK:             true,
		msiExitRebootRequired: true,
	}
	for _, c := range allowExitCodes {
		allowed[c] = true
	}

	var code int
	var out string
	var runErr error
	for attempt := 0; attempt < 5; attempt++ {
		cmd := exec.CommandContext(ctx, "msiexec.exe", args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
		cmd.WaitDelay = cmdWaitDelay
		var buf bytes.Buffer
		cmd.Stdout = &buf
		cmd.Stderr = &buf
		runErr = cmd.Run()
		out = buf.String()
		code = 0
		if runErr != nil {
			var ee *exec.ExitError
			if errors.As(runErr, &ee) {
				code = ee.ExitCode()
			} else {
				return -1, out, runErr
			}
		}
		if code == msiExitInProgress && attempt < 4 {
			timer := time.NewTimer(5 * time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				return code, out, ctx.Err()
			case <-timer.C:
			}
			continue
		}
		break
	}
	if allowed[code] {
		return code, out, nil
	}
	return code, out, fmt.Errorf("msiexec falhou (codigo %d)", code)
}

func (s defaultSysOps) uninstallExistingEngine(ctx context.Context, logFn func(string)) error {
	s.stopAndKillEngine(ctx, logFn)
	guids, _ := findInstalledTailscaleMSIs()
	logPath := filepath.Join(ensureDataDir(), "msi-uninstall.log")
	for _, guid := range guids {
		if logFn != nil {
			logFn("A desinstalar versao anterior do motor (" + guid + ")...")
		}
		uCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		code, out, err := runMSIExec(uCtx, []string{"/x", guid, "/qn", "/norestart", "/L*v", logPath},
			msiExitOK, msiExitNotInstalled, msiExitRebootRequired)
		cancel()
		if err != nil {
			return fmt.Errorf("desinstalacao do motor %s falhou (codigo %d, log %s): %s", guid, code, logPath, strings.TrimSpace(out))
		}
	}
	s.stopAndKillEngine(ctx, nil)
	for i := 0; i < 10; i++ {
		if s.FindTailscaleCLI() == "" {
			break
		}
		if installed, _, _ := s.ServiceRunning(ctx); !installed {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	return nil
}

func (s defaultSysOps) EnsureTailscaleInstalled(ctx context.Context, serverURL string, logFn func(string)) error {
	emit := func(msg string) {
		config.AppendLog("info", msg)
		if logFn != nil {
			logFn(msg)
		}
	}
	keepEnv := strings.TrimSpace(os.Getenv("VEXTN_KEEP_ENGINE"))
	cliExists := s.FindTailscaleCLI() != ""
	if (keepEnv == "1" || strings.EqualFold(keepEnv, "true")) && cliExists {
		_ = s.HardenEngineUI(ctx)
		return nil
	}

	target := ParseEngineVersion(version.EngineVersion)
	installed := s.installedEngineVersion(ctx)
	needsUninstall := false

	if cliExists {
		var replace bool
		replace, needsUninstall = ShouldReplaceEngine(installed, target)
		if !replace {
			_ = s.HardenEngineUI(ctx)
			return nil
		}
	}

	// Validar o MSI substituto ANTES de parar ou desinstalar o motor existente.
	msiPath, cleanup, err := s.resolveEngineMSI(ctx, emit)
	if err != nil {
		return err
	}
	defer cleanup()

	if err := verifyEngineSignature(ctx, msiPath); err != nil {
		return err
	}

	if cliExists {
		emit(fmt.Sprintf("Motor de rede %s difere da versao aprovada %s; a substituir automaticamente...", installed, target))
		if needsUninstall {
			emit(fmt.Sprintf("A remover versao anterior do motor (%s)...", installed))
			if err := s.uninstallExistingEngine(ctx, emit); err != nil {
				return err
			}
		} else {
			s.stopAndKillEngine(ctx, emit)
		}
	} else {
		s.stopAndKillEngine(ctx, emit)
		if guids, _ := findInstalledTailscaleMSIs(); len(guids) > 0 {
			emit("Encontrado registo orfao do motor de rede; a limpar antes de instalar...")
			needsUninstall = true
			if err := s.uninstallExistingEngine(ctx, emit); err != nil {
				return err
			}
		}
	}

	installLog := filepath.Join(ensureDataDir(), "msi-install.log")
	installArgs := append(EngineMSIArgs(msiPath, serverURL), "/L*v", installLog)
	emit(fmt.Sprintf("A instalar o motor de rede %s em modo silencioso...", target))
	instCtx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	code, out, err := runMSIExec(instCtx, installArgs, msiExitOK, msiExitRebootRequired)
	cancel()

	if err != nil && !needsUninstall {
		emit("Instalacao direta falhou; a remover residuos anteriores e reinstalar...")
		if uerr := s.uninstallExistingEngine(ctx, emit); uerr != nil {
			return fmt.Errorf("instalacao do motor falhou (codigo %d) e limpeza falhou: %w", code, uerr)
		}
		retryCtx, rcancel := context.WithTimeout(ctx, 4*time.Minute)
		code, out, err = runMSIExec(retryCtx, installArgs, msiExitOK, msiExitRebootRequired)
		rcancel()
	}
	if err != nil {
		return fmt.Errorf("instalacao do motor falhou (codigo %d, log %s): %v (%s)", code, installLog, err, strings.TrimSpace(out))
	}

	// Aguardar CLI e servico inicializarem.
	for i := 0; i < 30; i++ {
		if s.FindTailscaleCLI() != "" {
			if _, running, _ := s.ServiceRunning(ctx); running {
				break
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	if installedSvc, running, _ := s.ServiceRunning(ctx); installedSvc && !running {
		_ = s.RestartService(ctx)
	}

	if after := s.installedEngineVersion(ctx); target != "" && after != "" && after != target {
		return fmt.Errorf("versao do motor apos instalacao (%s) nao corresponde a versao esperada (%s)", after, target)
	}
	_ = s.HardenEngineUI(ctx)
	return nil
}

// resolveEngineMSI prefere o MSI embutido no instalador (funciona offline) e so
// descarrega como plano B.
func (s defaultSysOps) resolveEngineMSI(ctx context.Context, logFn func(string)) (string, func(), error) {
	noop := func() {}
	arch := "amd64"
	if runtime.GOARCH == "arm64" {
		arch = "arm64"
	}
	var candidates []string
	if custom := strings.TrimSpace(os.Getenv("VEXTN_ENGINE_MSI")); custom != "" {
		candidates = append(candidates, custom)
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(dir, "engine", "engine-"+arch+".msi"),
			filepath.Join(dir, "engine-"+arch+".msi"))
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			if logFn != nil {
				logFn("A usar o motor de rede embutido no instalador.")
			}
			return c, noop, nil
		}
	}

	msiURL := config.DefaultMSIURL
	if arch == "arm64" {
		msiURL = config.DefaultMSIARMURL
	}
	if custom := strings.TrimSpace(os.Getenv("VEXTN_TAILSCALE_MSI_URL")); custom != "" {
		msiURL = custom
	}
	if logFn != nil {
		logFn("Motor embutido nao encontrado; a transferir o instalador oficial...")
	}
	dlCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(dlCtx, http.MethodGet, msiURL, nil)
	if err != nil {
		return "", noop, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", noop, fmt.Errorf("transferir motor: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", noop, fmt.Errorf("transferir motor: HTTP %d", resp.StatusCode)
	}
	msiPath := filepath.Join(os.TempDir(), "vextn-engine-setup.msi")
	f, err := os.Create(msiPath)
	if err != nil {
		return "", noop, err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		return "", noop, err
	}
	if err := f.Close(); err != nil {
		return "", noop, err
	}
	return msiPath, func() { _ = os.Remove(msiPath) }, nil
}

// verifyEngineSignature confirma a assinatura Authenticode valida do fabricante.
func verifyEngineSignature(ctx context.Context, msiPath string) error {
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	ps := `$s = Get-AuthenticodeSignature -LiteralPath $env:VEXTN_MSI; ` +
		`if ($s.Status -ne 'Valid' -or $s.SignerCertificate.Subject -notmatch 'Tailscale Inc') { Write-Output ('INVALID:' + $s.Status); exit 3 }; Write-Output 'OK'`
	cmd := exec.CommandContext(cctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", ps)
	cmd.Env = append(os.Environ(), "VEXTN_MSI="+msiPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	cmd.WaitDelay = cmdWaitDelay
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "OK") {
		return fmt.Errorf("assinatura do motor invalida ou ausente (%s)", strings.TrimSpace(string(out)))
	}
	return nil
}

// HardenEngineUI impede que o utilizador veja ou use a interface do motor:
// remove os atalhos de arranque e de menu, o arranque por utilizador, termina o
// cliente grafico e nega a execucao dele a utilizadores sem privilegios.
// E idempotente e e repetido pelo watchdog (atualizacoes podem recriar atalhos).
func (s defaultSysOps) HardenEngineUI(ctx context.Context) error {
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	r := defaultRunner{}

	pd := os.Getenv("ProgramData")
	if pd == "" {
		pd = `C:\ProgramData`
	}
	programs := filepath.Join(pd, "Microsoft", "Windows", "Start Menu", "Programs")
	for _, lnk := range []string{
		filepath.Join(programs, "Startup", "Tailscale.lnk"),
		filepath.Join(programs, "Tailscale.lnk"),
	} {
		_ = os.Remove(lnk)
	}
	for _, name := range []string{"Tailscale-IPN", "Tailscale"} {
		_, _ = r.Run(cctx, "reg.exe", "delete", `HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Run`, "/v", name, "/f")
		_, _ = r.Run(cctx, "reg.exe", "delete", `HKLM\SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Run`, "/v", name, "/f")
	}
	_, _ = r.Run(cctx, "taskkill.exe", "/F", "/IM", "tailscale-ipn.exe")

	// Limpar qualquer ACE deny legada em tailscale-ipn.exe (aplicada por versoes 0.4.10-0.4.13)
	// para nunca bloquear atualizacoes ou reinstalacoes MSI com Error 1321 / System Error 5.
	clearEngineFileLocks(cctx, s.FindTailscaleCLI())
	return nil
}

func (defaultSysOps) ServiceRunning(ctx context.Context) (bool, bool, string) {
	if installed, running, detail, ok := queryServiceSCM(tailscaleSvcName); ok {
		return installed, running, detail
	}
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

func queryServiceSCM(name string) (installed bool, running bool, detail string, ok bool) {
	scm, _, _ := procOpenSCManagerW.Call(0, 0, uintptr(scManagerConnect))
	if scm == 0 {
		return false, false, "", false
	}
	defer procCloseServiceHandle.Call(scm)

	svcName, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return false, false, "", false
	}
	svc, _, lastErr := procOpenServiceW.Call(scm, uintptr(unsafe.Pointer(svcName)), uintptr(serviceQueryStatus))
	if svc == 0 {
		if errno, isErrno := lastErr.(syscall.Errno); isErrno && errno == errorServiceDoesNotExist {
			return false, false, "servico nao instalado", true
		}
		return false, false, "", false
	}
	defer procCloseServiceHandle.Call(svc)

	var st serviceStatus
	r, _, _ := procQueryServiceStatus.Call(svc, uintptr(unsafe.Pointer(&st)))
	if r == 0 {
		return false, false, "", false
	}
	switch st.dwCurrentState {
	case serviceRunning:
		return true, true, "em execucao", true
	case serviceStartPending:
		return true, false, "a iniciar", true
	case serviceStopPending:
		return true, false, "a parar", true
	case serviceStopped:
		return true, false, "parado", true
	default:
		return true, false, "estado desconhecido", true
	}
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
		return fmt.Errorf("iniciar servico do motor: %v (%s)", err, strings.TrimSpace(out))
	}
	for i := 0; i < 12; i++ {
		_, running, _ := s.ServiceRunning(cctx)
		if running {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("servico do motor nao ficou ativo apos reinicio")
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
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// COINIT_APARTMENTTHREADED | COINIT_DISABLE_OLE1DDE (recomendado para ShellExecuteW).
	if hr, _, _ := procCoInitializeEx.Call(0, 0x2|0x4); hr == 0 || hr == 1 {
		defer procCoUninitialize.Call()
	}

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
	return CopyToClipboardWindow(0, text)
}

// CopyToClipboardWindow copia texto UTF-16 para a area de transferencia associando
// o pedido a janela dona (quando fornecida) e repetindo brevemente em caso de bloqueio transitorio.
func CopyToClipboardWindow(hwnd uintptr, text string) error {
	utf16, err := syscall.UTF16FromString(text)
	if err != nil {
		return err
	}
	var opened bool
	var lastErr error
	for i := 0; i < 5; i++ {
		if r, _, err := procOpenClipboard.Call(hwnd); r != 0 {
			opened = true
			break
		} else {
			lastErr = err
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !opened {
		return fmt.Errorf("OpenClipboard: %v", lastErr)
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
