package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/skitvandarken/vextn-connect/internal/activation"
)

const (
	DefaultDERPURL   = "https://derp-lad01.vextn.com/derp"
	DefaultMSIURL    = "https://pkgs.tailscale.com/stable/tailscale-setup-latest-amd64.msi"
	DefaultMSIARMURL = "https://pkgs.tailscale.com/stable/tailscale-setup-latest-arm64.msi"
	maxLogBytes      = 1 << 20 // 1 MiB
)

var (
	cfgMu sync.RWMutex
	logMu sync.RWMutex
)

// Config guarda apenas metadados nao-sensiveis da ligacao vextn.
// A pre-auth key NUNCA e persistida em disco.
type Config struct {
	ServerURL           string     `json:"serverUrl"`
	DERPURL             string     `json:"derpUrl"`
	Hostname            string     `json:"hostname,omitempty"`
	AdvertiseRoutes     string     `json:"advertiseRoutes,omitempty"`
	AcceptRoutes        bool       `json:"acceptRoutes"`
	AcceptDNS           bool       `json:"acceptDns"`
	UserDisconnected    bool       `json:"userDisconnected,omitempty"`
	ActivatedAt         *time.Time `json:"activatedAt,omitempty"`
	LastRepairAt        *time.Time `json:"lastRepairAt,omitempty"`
	LastHealthyAt       *time.Time `json:"lastHealthyAt,omitempty"`
	ConsecutiveFailures int        `json:"consecutiveFailures,omitempty"`
}

func Default() Config {
	return Config{
		DERPURL:      DefaultDERPURL,
		AcceptRoutes: true,
		AcceptDNS:    true,
	}
}

// DataDir devolve o diretorio persistente (%ProgramData%\vextn em Windows,
// /etc/vextn em Linux quando root ou ja existente, com fallback ~/.config/vextn).
// Pode ser sobreposto com VEXTN_DATA_DIR (util em testes ou modo portatil).
func DataDir() string {
	if custom := strings.TrimSpace(os.Getenv("VEXTN_DATA_DIR")); custom != "" {
		return custom
	}
	if runtime.GOOS == "windows" {
		if pd := strings.TrimSpace(os.Getenv("ProgramData")); pd != "" {
			return filepath.Join(pd, "vextn")
		}
		if la := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); la != "" {
			return filepath.Join(la, "vextn")
		}
		return `C:\ProgramData\vextn`
	}
	if runtime.GOOS == "linux" {
		if os.Geteuid() == 0 {
			return "/etc/vextn"
		}
		// Se ja existe configuracao a nivel de maquina (criada via pkexec/root),
		// a GUI de utilizador le-a para mostrar o estado real do servico.
		if _, err := os.Stat("/etc/vextn/config.json"); err == nil {
			return "/etc/vextn"
		}
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "vextn")
	}
	home, _ := os.UserHomeDir()
	if home == "" {
		return "/tmp/vextn"
	}
	return filepath.Join(home, ".config", "vextn")
}

func Path() string {
	return filepath.Join(DataDir(), "config.json")
}

func LogPath() string {
	if strings.TrimSpace(os.Getenv("VEXTN_DATA_DIR")) == "" && runtime.GOOS == "linux" && os.Geteuid() == 0 {
		return "/var/log/vextn/vextn-connect.log"
	}
	return filepath.Join(DataDir(), "vextn-connect.log")
}

func readFileRetry(path string) ([]byte, error) {
	attempts := 1
	if runtime.GOOS == "windows" {
		attempts = 5
	}
	var raw []byte
	var err error
	for i := 0; i < attempts; i++ {
		raw, err = os.ReadFile(path)
		if err == nil || errors.Is(err, os.ErrNotExist) {
			return raw, err
		}
		if i+1 < attempts {
			time.Sleep(15 * time.Millisecond)
		}
	}
	return raw, err
}

func Load() (Config, error) {
	cfgMu.RLock()
	defer cfgMu.RUnlock()

	cfg := Default()
	raw, err := readFileRetry(Path())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return cfg, err
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Default(), fmt.Errorf("config.json invalido: %w", err)
	}
	if strings.TrimSpace(cfg.DERPURL) == "" {
		cfg.DERPURL = DefaultDERPURL
	}
	return cfg, nil
}

func Save(cfg Config) error {
	if strings.TrimSpace(cfg.DERPURL) == "" {
		cfg.DERPURL = DefaultDERPURL
	}
	cfgMu.Lock()
	defer cfgMu.Unlock()

	dir := DataDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "config.json.*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return err
	}
	attempts := 1
	if runtime.GOOS == "windows" {
		attempts = 5
	}
	var renameErr error
	for i := 0; i < attempts; i++ {
		renameErr = os.Rename(tmpName, Path())
		if renameErr == nil {
			break
		}
		if i+1 < attempts {
			time.Sleep(15 * time.Millisecond)
		}
	}
	if renameErr != nil {
		return renameErr
	}
	cleanup = false
	return nil
}

// AppendLog grava uma linha com timestamp no log local (com redacao de segredos
// e rotacao simples acima de 1 MiB).
func AppendLog(level, msg string) {
	logMu.Lock()
	defer logMu.Unlock()

	lp := LogPath()
	if err := os.MkdirAll(filepath.Dir(lp), 0o755); err != nil {
		return
	}
	if st, err := os.Stat(lp); err == nil && st.Size() > maxLogBytes {
		_ = os.Rename(lp, lp+".1")
	}
	f, err := os.OpenFile(lp, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	line := fmt.Sprintf("%s [%s] %s\n", time.Now().UTC().Format(time.RFC3339), strings.ToUpper(level), activation.Redact(strings.TrimSpace(msg)))
	_, _ = f.WriteString(line)
}

// TailLog le as ultimas N linhas do ficheiro de log.
func TailLog(maxLines int) []string {
	logMu.RLock()
	defer logMu.RUnlock()

	raw, err := os.ReadFile(LogPath())
	if err != nil || len(raw) == 0 {
		return nil
	}
	lines := strings.Split(strings.TrimRight(string(raw), "\r\n"), "\n")
	if maxLines > 0 && len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return lines
}
