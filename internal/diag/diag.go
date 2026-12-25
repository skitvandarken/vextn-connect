package diag

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"

	"github.com/skitvandarken/vextn-connect/internal/activation"
	"github.com/skitvandarken/vextn-connect/internal/config"
	"github.com/skitvandarken/vextn-connect/internal/engine"
	"github.com/skitvandarken/vextn-connect/internal/version"
)

// Check representa um dos 5 testes claros de diagnostico exibidos na GUI.
type Check struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	OK         bool   `json:"ok"`
	Detail     string `json:"detail"`
	LatencyMs  int64  `json:"latencyMs,omitempty"`
	Suggestion string `json:"suggestion,omitempty"`
}

// Report agrega o estado atual, os 5 testes, o netcheck e os ultimos logs.
type Report struct {
	GeneratedAt time.Time     `json:"generatedAt"`
	AppVersion  string        `json:"appVersion"`
	OS          string        `json:"os"`
	Arch        string        `json:"arch"`
	Config      config.Config `json:"config"`
	Status      engine.Status `json:"status"`
	Checks      []Check       `json:"checks"`
	Netcheck    string        `json:"netcheck,omitempty"`
	RecentLogs  []string      `json:"recentLogs,omitempty"`
}

type Runner struct {
	Engine     *engine.Engine
	HTTPClient *http.Client
	InternetFn func(ctx context.Context) error
}

func New(eng *engine.Engine) *Runner {
	return &Runner{
		Engine: eng,
		HTTPClient: &http.Client{
			Timeout: 5 * time.Second,
		},
	}
}

// Run executa os 5 testes de diagnostico de ponta a ponta.
func (r *Runner) Run(ctx context.Context, includeNetcheck bool) Report {
	cfg, _ := config.Load()
	st := r.Engine.Status(ctx)

	checks := []Check{
		r.checkInternet(ctx),
		r.checkControlPlane(ctx, cfg.ServerURL),
		r.checkDERP(ctx, cfg.DERPURL),
		checkService(st),
		checkSession(st),
	}

	rep := Report{
		GeneratedAt: time.Now().UTC(),
		AppVersion:  version.Full(),
		OS:          runtime.GOOS,
		Arch:        runtime.GOARCH,
		Config:      cfg,
		Status:      st,
		Checks:      checks,
		RecentLogs:  config.TailLog(25),
	}
	if includeNetcheck && st.Installed {
		rep.Netcheck = activation.Redact(r.Engine.Netcheck(ctx))
	}
	return rep
}

func (r *Runner) checkInternet(ctx context.Context) Check {
	start := time.Now()
	if r.InternetFn != nil {
		err := r.InternetFn(ctx)
		ms := time.Since(start).Milliseconds()
		if err != nil {
			return Check{
				ID:         "internet",
				Title:      "Acesso a Internet",
				OK:         false,
				Detail:     err.Error(),
				LatencyMs:  ms,
				Suggestion: "Verifique a ligacao Wi-Fi/cabo e o router local.",
			}
		}
		return Check{ID: "internet", Title: "Acesso a Internet", OK: true, Detail: "Ligacao ativa", LatencyMs: ms}
	}

	d := net.Dialer{Timeout: 4 * time.Second}
	for _, target := range []string{"1.1.1.1:443", "8.8.8.8:443"} {
		conn, err := d.DialContext(ctx, "tcp", target)
		if err == nil {
			_ = conn.Close()
			return Check{
				ID:        "internet",
				Title:     "Acesso a Internet",
				OK:        true,
				Detail:    "Conectividade TCP/443 ativa",
				LatencyMs: time.Since(start).Milliseconds(),
			}
		}
	}
	return Check{
		ID:         "internet",
		Title:      "Acesso a Internet",
		OK:         false,
		Detail:     "Sem alcance externo na porta 443",
		LatencyMs:  time.Since(start).Milliseconds(),
		Suggestion: "Verifique o cabo de rede, Wi-Fi, proxy ou firewall local.",
	}
}

func (r *Runner) checkControlPlane(ctx context.Context, serverURL string) Check {
	if strings.TrimSpace(serverURL) == "" {
		return Check{
			ID:         "control_plane",
			Title:      "Plano de controlo",
			OK:         false,
			Detail:     "Nao configurado",
			Suggestion: "Cole o Codigo de Ativacao vextn fornecido pelo administrador.",
		}
	}
	target := strings.TrimRight(serverURL, "/") + "/health"
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return Check{ID: "control_plane", Title: "Plano de controlo", OK: false, Detail: err.Error()}
	}
	resp, err := r.httpClient().Do(req)
	ms := time.Since(start).Milliseconds()
	if err != nil {
		return Check{
			ID:         "control_plane",
			Title:      "Plano de controlo",
			OK:         false,
			Detail:     fmt.Sprintf("Inacessivel (%s): %v", serverURL, err),
			LatencyMs:  ms,
			Suggestion: "Verifique se a firewall permite HTTPS (TCP 443) para *.ctrl.vextn.com.",
		}
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 500 {
		return Check{
			ID:        "control_plane",
			Title:     "Plano de controlo",
			OK:        true,
			Detail:    fmt.Sprintf("%s (HTTP %d)", serverURL, resp.StatusCode),
			LatencyMs: ms,
		}
	}
	return Check{
		ID:         "control_plane",
		Title:      "Plano de controlo",
		OK:         false,
		Detail:     fmt.Sprintf("%s devolveu HTTP %d", serverURL, resp.StatusCode),
		LatencyMs:  ms,
		Suggestion: "Contacte o administrador de rede para verificar o estado da instancia.",
	}
}

func (r *Runner) checkDERP(ctx context.Context, derpURL string) Check {
	if strings.TrimSpace(derpURL) == "" {
		derpURL = config.DefaultDERPURL
	}
	u, err := url.Parse(derpURL)
	if err != nil || u.Host == "" {
		return Check{ID: "derp", Title: "Relay DERP", OK: false, Detail: "URL DERP invalido"}
	}
	host := u.Host
	if !strings.Contains(host, ":") {
		host += ":443"
	}
	start := time.Now()
	d := net.Dialer{Timeout: 4 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", host)
	ms := time.Since(start).Milliseconds()
	if err != nil {
		return Check{
			ID:         "derp",
			Title:      "Relay DERP",
			OK:         false,
			Detail:     fmt.Sprintf("%s inacessivel: %v", host, err),
			LatencyMs:  ms,
			Suggestion: "Libere saida TCP 443 e UDP 3478 para " + u.Hostname() + ".",
		}
	}
	_ = conn.Close()
	return Check{
		ID:        "derp",
		Title:     "Relay DERP",
		OK:        true,
		Detail:    fmt.Sprintf("%s acessivel", u.Hostname()),
		LatencyMs: ms,
	}
}

func checkService(st engine.Status) Check {
	title := "Servico do motor de rede"
	switch runtime.GOOS {
	case "windows":
		title = "Servico Windows do motor de rede"
	case "linux":
		title = "Servico Linux do motor de rede"
	}
	if !st.Installed {
		return Check{
			ID:         "service",
			Title:      title,
			OK:         false,
			Detail:     "Motor nao instalado",
			Suggestion: "Clique em 'Reparar ligacao' ou 'Ativar maquina' para instalar automaticamente.",
		}
	}
	if !st.ServiceRunning && st.BackendState != "Running" {
		return Check{
			ID:         "service",
			Title:      title,
			OK:         false,
			Detail:     "Servico parado (" + st.ServiceDetail + ")",
			Suggestion: "Clique em 'Reparar ligacao' para reiniciar o servico automaticamente.",
		}
	}
	return Check{
		ID:     "service",
		Title:  title,
		OK:     true,
		Detail: "Em execucao (" + st.Version + ")",
	}
}

func checkSession(st engine.Status) Check {
	if st.Connected {
		detail := "Ligado · IP " + st.PrimaryIP()
		if st.TunnelMode != "" {
			detail += " · " + st.TunnelMode
		}
		return Check{ID: "session", Title: "Tunel e sessao", OK: true, Detail: detail}
	}
	if st.NeedsReauth {
		return Check{
			ID:         "session",
			Title:      "Tunel e sessao",
			OK:         false,
			Detail:     "Autenticacao expirada ou revogada (" + st.BackendState + ")",
			Suggestion: "Peca uma nova chave ao Net Admin e clique em 'Ativar / Reativar maquina'.",
		}
	}
	if st.UserDisconnected {
		return Check{
			ID:         "session",
			Title:      "Tunel e sessao",
			OK:         false,
			Detail:     "Desligado manualmente",
			Suggestion: "Clique em 'Ligar' para reativar a ligacao.",
		}
	}
	return Check{
		ID:         "session",
		Title:      "Tunel e sessao",
		OK:         false,
		Detail:     "Sem tunel ativo (" + st.BackendState + ")",
		Suggestion: "Clique em 'Reparar ligacao' para restabelecer o tunel.",
	}
}

func (r *Runner) httpClient() *http.Client {
	if r.HTTPClient != nil {
		return r.HTTPClient
	}
	return &http.Client{Timeout: 5 * time.Second}
}

// FormatReport produz um relatorio legivel em texto simples (sem segredos)
// pronto a colar num ticket ou mensagem ao Net Admin.
func FormatReport(rep Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "=== Relatorio de Diagnostico vextn-connect ===\r\n")
	fmt.Fprintf(&b, "Data (UTC): %s\r\n", rep.GeneratedAt.Format(time.RFC3339))
	fmt.Fprintf(&b, "Versao:     %s (%s/%s)\r\n", rep.AppVersion, rep.OS, rep.Arch)
	fmt.Fprintf(&b, "Estado:     %s (%s)\r\n", rep.Status.StateLabel(), rep.Status.BackendState)
	fmt.Fprintf(&b, "Servidor:   %s\r\n", fallback(rep.Config.ServerURL, "nao configurado"))
	fmt.Fprintf(&b, "Maquina:    %s\r\n", fallback(rep.Status.Hostname, "-"))
	fmt.Fprintf(&b, "IPs:        %s\r\n", fallback(strings.Join(rep.Status.TailscaleIPs, ", "), "-"))
	if rep.Status.TunnelMode != "" {
		fmt.Fprintf(&b, "Tunel:      %s\r\n", rep.Status.TunnelMode)
	}
	fmt.Fprintf(&b, "\r\n--- Verificacoes (5) ---\r\n")
	for _, c := range rep.Checks {
		mark := "OK   "
		if !c.OK {
			mark = "FALHA"
		}
		if c.LatencyMs > 0 {
			fmt.Fprintf(&b, "[%s] %s: %s (%d ms)\r\n", mark, c.Title, c.Detail, c.LatencyMs)
		} else {
			fmt.Fprintf(&b, "[%s] %s: %s\r\n", mark, c.Title, c.Detail)
		}
		if !c.OK && c.Suggestion != "" {
			fmt.Fprintf(&b, "        -> %s\r\n", c.Suggestion)
		}
	}
	if len(rep.Status.HealthWarnings) > 0 {
		fmt.Fprintf(&b, "\r\n--- Avisos do motor ---\r\n")
		for _, w := range rep.Status.HealthWarnings {
			fmt.Fprintf(&b, "- %s\r\n", activation.Redact(w))
		}
	}
	if rep.Netcheck != "" {
		fmt.Fprintf(&b, "\r\n--- Netcheck ---\r\n%s\r\n", rep.Netcheck)
	}
	if len(rep.RecentLogs) > 0 {
		fmt.Fprintf(&b, "\r\n--- Ultimos eventos ---\r\n")
		for _, line := range rep.RecentLogs {
			fmt.Fprintf(&b, "%s\r\n", activation.Redact(line))
		}
	}
	return b.String()
}

func fallback(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}
