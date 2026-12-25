package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/skitvandarken/vextn-connect/internal/activation"
	"github.com/skitvandarken/vextn-connect/internal/config"
)

// CommandRunner abstrai execucao de comandos externos para testes deterministas.
type CommandRunner interface {
	Run(ctx context.Context, name string, args ...string) (string, error)
}

// SystemOps abstrai operacoes especificas do sistema operativo (Windows).
type SystemOps interface {
	FindTailscaleCLI() string
	IsAdmin() bool
	WriteTailscalePolicy(serverURL string) error
	EnsureTailscaleInstalled(ctx context.Context, serverURL string, logFn func(string)) error
	// HardenEngineUI esconde/impede a interface propria do motor (idempotente).
	HardenEngineUI(ctx context.Context) error
	ServiceRunning(ctx context.Context) (installed bool, running bool, detail string)
	RestartService(ctx context.Context) error
	FlushDNS(ctx context.Context) error
	InstallWatchdogTask(ctx context.Context, exePath string) error
	UninstallWatchdogTask(ctx context.Context) error
}

// Status resume o estado atual do tunel Tailscale/Headscale.
type Status struct {
	Installed        bool      `json:"installed"`
	ServiceRunning   bool      `json:"serviceRunning"`
	ServiceDetail    string    `json:"serviceDetail,omitempty"`
	BackendState     string    `json:"backendState"`
	Connected        bool      `json:"connected"`
	NeedsReauth      bool      `json:"needsReauth"`
	ServerURL        string    `json:"serverUrl"`
	Hostname         string    `json:"hostname"`
	DNSName          string    `json:"dnsName,omitempty"`
	TailscaleIPs     []string  `json:"tailscaleIps,omitempty"`
	TunnelMode       string    `json:"tunnelMode,omitempty"`
	Version          string    `json:"version,omitempty"`
	HealthWarnings   []string  `json:"healthWarnings,omitempty"`
	UserDisconnected bool      `json:"userDisconnected,omitempty"`
	CheckedAt        time.Time `json:"checkedAt"`
}

// Engine coordena o cliente Tailscale oficial, politicas Windows e configuracao vextn.
type Engine struct {
	Run CommandRunner
	Sys SystemOps
}

func New() *Engine {
	return &Engine{
		Run: defaultRunner{},
		Sys: defaultSysOps{},
	}
}

type tsStatusJSON struct {
	Version      string   `json:"Version"`
	BackendState string   `json:"BackendState"`
	Health       []string `json:"Health"`
	Self         *struct {
		HostName     string   `json:"HostName"`
		DNSName      string   `json:"DNSName"`
		TailscaleIPs []string `json:"TailscaleIPs"`
		Online       bool     `json:"Online"`
		Relay        string   `json:"Relay"`
		CurAddr      string   `json:"CurAddr"`
	} `json:"Self"`
}

// Status devolve uma fotografia consolidada do servico e do tunel.
func (e *Engine) Status(ctx context.Context) Status {
	cfg, _ := config.Load()
	st := Status{
		ServerURL:        cfg.ServerURL,
		Hostname:         cfg.Hostname,
		UserDisconnected: cfg.UserDisconnected,
		CheckedAt:        time.Now().UTC(),
	}
	installed, running, detail := e.Sys.ServiceRunning(ctx)
	cli := e.Sys.FindTailscaleCLI()
	st.Installed = installed || cli != ""
	st.ServiceRunning = running
	st.ServiceDetail = detail
	if cli == "" {
		st.BackendState = "NotInstalled"
		return st
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out, err := e.Run.Run(cmdCtx, cli, "status", "--json")
	if err != nil && strings.TrimSpace(out) == "" {
		if !running {
			st.BackendState = "ServiceStopped"
		} else {
			st.BackendState = "Unavailable"
		}
		st.HealthWarnings = append(st.HealthWarnings, strings.TrimSpace(err.Error()))
		return st
	}
	var parsed tsStatusJSON
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		st.BackendState = "ParseError"
		st.HealthWarnings = append(st.HealthWarnings, "resposta de estado do motor invalida")
		return st
	}
	st.Version = parsed.Version
	st.BackendState = parsed.BackendState
	st.HealthWarnings = parsed.Health
	if parsed.Self != nil {
		if parsed.Self.HostName != "" {
			st.Hostname = parsed.Self.HostName
		}
		st.DNSName = strings.TrimSuffix(parsed.Self.DNSName, ".")
		st.TailscaleIPs = parsed.Self.TailscaleIPs
		if parsed.Self.CurAddr != "" {
			st.TunnelMode = "Direto (" + parsed.Self.CurAddr + ")"
		} else if parsed.Self.Relay != "" {
			st.TunnelMode = "Relay DERP (" + parsed.Self.Relay + ")"
		}
	}
	st.Connected = st.BackendState == "Running" && len(st.TailscaleIPs) > 0
	st.NeedsReauth = st.BackendState == "NeedsLogin" || st.BackendState == "NeedsMachineAuth"
	return st
}

// PrimaryIP devolve o primeiro IPv4 do overlay (ou o primeiro IP disponivel).
func (s Status) PrimaryIP() string {
	for _, ip := range s.TailscaleIPs {
		if strings.Contains(ip, ".") {
			return ip
		}
	}
	if len(s.TailscaleIPs) > 0 {
		return s.TailscaleIPs[0]
	}
	return ""
}

// StateLabel devolve um rotulo simples e claro em portugues para a GUI.
func (s Status) StateLabel() string {
	switch {
	case !s.Installed:
		return "Motor nao instalado"
	case !s.ServiceRunning && s.BackendState != "Running":
		return "Servico parado"
	case s.Connected:
		return "Ligado"
	case s.NeedsReauth:
		return "Reativacao necessaria"
	case s.BackendState == "Starting":
		return "A ligar..."
	case s.BackendState == "Stopped":
		return "Desligado"
	case s.ServerURL == "":
		return "Nao configurado"
	default:
		return "Requer atencao (" + s.BackendState + ")"
	}
}

// Activate instala o motor se necessario, grava politicas Windows, autentica a
// maquina no Headscale do cliente e guarda a configuracao local (sem guardar a chave).
func (e *Engine) Activate(ctx context.Context, p activation.Payload, logFn func(string)) error {
	emit := func(msg string) {
		config.AppendLog("info", msg)
		if logFn != nil {
			logFn(msg)
		}
	}
	if err := p.Validate(); err != nil {
		return err
	}
	emit("A verificar o motor de rede...")
	if err := e.Sys.EnsureTailscaleInstalled(ctx, p.ServerURL, emit); err != nil {
		return fmt.Errorf("instalar motor: %w", err)
	}
	cli := e.Sys.FindTailscaleCLI()
	if cli == "" {
		return errors.New("motor de rede nao encontrado apos instalacao")
	}

	emit("A gravar configuracao permanente do sistema...")
	if err := e.Sys.WriteTailscalePolicy(p.ServerURL); err != nil {
		emit("Aviso ao gravar politica de sistema: " + err.Error())
	}

	_, running, _ := e.Sys.ServiceRunning(ctx)
	if !running {
		emit("A iniciar servico do motor de rede...")
		if err := e.Sys.RestartService(ctx); err != nil {
			return fmt.Errorf("iniciar servico do motor: %w", err)
		}
	}

	args := buildUpArgs(p.ServerURL, p.AuthKey, p.AdvertiseRoutes, p.Hostname,
		p.EffectiveAcceptRoutes(), p.EffectiveAcceptDNS(), true)
	emit("A autenticar maquina em " + p.ServerURL + "...")
	upCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	out, err := e.Run.Run(upCtx, cli, args...)
	if err != nil {
		clean := activation.Redact(strings.TrimSpace(out))
		if clean == "" {
			clean = activation.Redact(err.Error())
		}
		return fmt.Errorf("ativacao falhou: %s", clean)
	}

	now := time.Now().UTC()
	cfg, _ := config.Load()
	cfg.ServerURL = strings.TrimRight(strings.TrimSpace(p.ServerURL), "/")
	if strings.TrimSpace(p.DERPURL) != "" {
		cfg.DERPURL = strings.TrimSpace(p.DERPURL)
	}
	cfg.Hostname = strings.TrimSpace(p.Hostname)
	cfg.AdvertiseRoutes = strings.TrimSpace(p.AdvertiseRoutes)
	cfg.AcceptRoutes = p.EffectiveAcceptRoutes()
	cfg.AcceptDNS = p.EffectiveAcceptDNS()
	cfg.UserDisconnected = false
	cfg.ActivatedAt = &now
	cfg.ConsecutiveFailures = 0
	if err := config.Save(cfg); err != nil {
		emit("Aviso ao guardar config.json: " + err.Error())
	}
	emit("Maquina ativada e ligada a rede privada vextn.")
	return nil
}

// Connect liga usando a configuracao ja guardada.
func (e *Engine) Connect(ctx context.Context, logFn func(string)) error {
	emit := func(msg string) {
		config.AppendLog("info", msg)
		if logFn != nil {
			logFn(msg)
		}
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if strings.TrimSpace(cfg.ServerURL) == "" {
		return errors.New("maquina ainda nao ativada: cole o Codigo de Ativacao vextn")
	}
	cli := e.Sys.FindTailscaleCLI()
	if cli == "" {
		return errors.New("motor de rede nao instalado; execute Reparar ou Ativar")
	}
	args := buildUpArgs(cfg.ServerURL, "", cfg.AdvertiseRoutes, cfg.Hostname, cfg.AcceptRoutes, cfg.AcceptDNS, false)
	emit("A ligar a " + cfg.ServerURL + "...")
	upCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := e.Run.Run(upCtx, cli, args...)
	if err != nil {
		return fmt.Errorf("ligar falhou: %s", activation.Redact(firstNonEmpty(out, err.Error())))
	}
	cfg.UserDisconnected = false
	_ = config.Save(cfg)
	emit("Ligacao restabelecida.")
	return nil
}

// Disconnect desliga o tunel de forma limpa e marca pausa intencional para o watchdog.
func (e *Engine) Disconnect(ctx context.Context, logFn func(string)) error {
	emit := func(msg string) {
		config.AppendLog("info", msg)
		if logFn != nil {
			logFn(msg)
		}
	}
	cli := e.Sys.FindTailscaleCLI()
	if cli == "" {
		return errors.New("motor de rede nao instalado")
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := e.Run.Run(cmdCtx, cli, "down")
	if err != nil {
		return fmt.Errorf("desligar falhou: %s", firstNonEmpty(out, err.Error()))
	}
	cfg, _ := config.Load()
	cfg.UserDisconnected = true
	_ = config.Save(cfg)
	emit("Tunel desligado a pedido do utilizador.")
	return nil
}

// Repair executa o fluxo de recuperacao 1-clique:
// 1. Garante motor instalado
// 2. Regrava politicas de registo (LoginURL + UnattendedMode)
// 3. Reinicia servico Windows Tailscale
// 4. Limpa cache DNS do Windows
// 5. Reaplica tailscale up --unattended
func (e *Engine) Repair(ctx context.Context, logFn func(string)) error {
	emit := func(msg string) {
		config.AppendLog("info", msg)
		if logFn != nil {
			logFn(msg)
		}
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	emit("Inicio de reparacao automatica...")
	if err := e.Sys.EnsureTailscaleInstalled(ctx, cfg.ServerURL, emit); err != nil {
		return fmt.Errorf("verificar/instalar motor: %w", err)
	}
	if cfg.ServerURL != "" {
		emit("A reaplicar politicas do sistema...")
		if err := e.Sys.WriteTailscalePolicy(cfg.ServerURL); err != nil {
			emit("Aviso nas politicas do sistema: " + err.Error())
		}
	}
	emit("A reiniciar servico do motor de rede...")
	if err := e.Sys.RestartService(ctx); err != nil {
		return fmt.Errorf("reiniciar servico do motor: %w", err)
	}
	emit("A limpar cache DNS do sistema...")
	if err := e.Sys.FlushDNS(ctx); err != nil {
		emit("Aviso ao limpar cache DNS: " + err.Error())
	}

	if cfg.ServerURL == "" {
		emit("Servico recuperado. Cole um Codigo de Ativacao para registar esta maquina.")
		return nil
	}

	cli := e.Sys.FindTailscaleCLI()
	if cli == "" {
		return errors.New("motor de rede nao encontrado")
	}
	args := buildUpArgs(cfg.ServerURL, "", cfg.AdvertiseRoutes, cfg.Hostname, cfg.AcceptRoutes, cfg.AcceptDNS, false)
	emit("A reconectar ao plano de controlo " + cfg.ServerURL + "...")
	upCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	out, err := e.Run.Run(upCtx, cli, args...)
	if err != nil {
		clean := activation.Redact(firstNonEmpty(out, err.Error()))
		if strings.Contains(strings.ToLower(clean), "login") || strings.Contains(strings.ToLower(clean), "auth") {
			return fmt.Errorf("sessao expirada ou revogada — use 'Reativar maquina' com uma nova chave (%s)", clean)
		}
		return fmt.Errorf("reconexao falhou: %s", clean)
	}

	now := time.Now().UTC()
	cfg.UserDisconnected = false
	cfg.LastRepairAt = &now
	cfg.ConsecutiveFailures = 0
	_ = config.Save(cfg)
	emit("Reparacao concluida com sucesso.")
	return nil
}

// Netcheck recolhe o resumo de rede/DERP (sem segredos) para suporte.
func (e *Engine) Netcheck(ctx context.Context) string {
	cli := e.Sys.FindTailscaleCLI()
	if cli == "" {
		return "(motor de rede nao encontrado)"
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := e.Run.Run(cmdCtx, cli, "netcheck")
	if err != nil && strings.TrimSpace(out) == "" {
		return "erro netcheck: " + err.Error()
	}
	return strings.TrimSpace(out)
}

func buildUpArgs(serverURL, authKey, routes, hostname string, acceptRoutes, acceptDNS, forceReauth bool) []string {
	args := []string{"up"}
	if runtime.GOOS == "windows" {
		args = append(args, "--unattended")
	}
	args = append(args,
		"--login-server="+strings.TrimRight(strings.TrimSpace(serverURL), "/"),
		fmt.Sprintf("--accept-routes=%t", acceptRoutes),
		fmt.Sprintf("--accept-dns=%t", acceptDNS),
	)
	if strings.TrimSpace(routes) != "" {
		args = append(args, "--advertise-routes="+strings.TrimSpace(routes))
	}
	if strings.TrimSpace(hostname) != "" {
		args = append(args, "--hostname="+strings.TrimSpace(hostname))
	}
	if strings.TrimSpace(authKey) != "" {
		args = append(args, "--authkey="+strings.TrimSpace(authKey))
		if forceReauth {
			args = append(args, "--force-reauth", "--reset")
		}
	}
	return args
}

func firstNonEmpty(a, b string) string {
	if s := strings.TrimSpace(a); s != "" {
		return s
	}
	return strings.TrimSpace(b)
}
