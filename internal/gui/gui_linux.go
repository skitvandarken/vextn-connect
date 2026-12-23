//go:build linux

package gui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/skitvandarken/vextn-connect/internal/activation"
	"github.com/skitvandarken/vextn-connect/internal/assets"
	"github.com/skitvandarken/vextn-connect/internal/diag"
	"github.com/skitvandarken/vextn-connect/internal/engine"
	"github.com/skitvandarken/vextn-connect/internal/version"
)

type linuxUI struct {
	eng      *engine.Engine
	diag     *diag.Runner
	token    string
	quitCh   chan struct{}
	quitOnce sync.Once
	opMu     sync.Mutex
}

func newLinuxUI(eng *engine.Engine, token string) *linuxUI {
	return &linuxUI{
		eng:    eng,
		diag:   diag.New(eng),
		token:  token,
		quitCh: make(chan struct{}),
	}
}

func (u *linuxUI) signalQuit() {
	u.quitOnce.Do(func() { close(u.quitCh) })
}

// Run abre a interface grafica do vextn-connect em Linux (janela dedicada em
// modo app via browser instalado ou xdg-open, ligada apenas em 127.0.0.1 com
// token de sessao criptografico). Em servidores sem ambiente grafico informa
// os comandos CLI equivalentes.
func Run(eng *engine.Engine) error {
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" && os.Getenv("VEXTN_GUI_HEADLESS") == "" {
		return errors.New("sem ambiente grafico (DISPLAY/WAYLAND_DISPLAY); em servidor Linux use: vextn-connect activate --code \"vextn1:...\" | status | diagnose | repair")
	}

	tokBytes := make([]byte, 24)
	if _, err := rand.Read(tokBytes); err != nil {
		return err
	}
	token := hex.EncodeToString(tokBytes)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("iniciar servidor local da GUI: %w", err)
	}
	defer ln.Close()

	ui := newLinuxUI(eng, token)
	srv := &http.Server{
		Handler:           ui.routes(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		_ = srv.Serve(ln)
	}()

	url := fmt.Sprintf("http://%s/?t=%s", ln.Addr().String(), token)
	appCmd, tmpProfile, launchedApp := launchDesktopWindow(url)
	if tmpProfile != "" {
		defer os.RemoveAll(tmpProfile)
	}

	// Se lancou uma janela app dedicada (Chromium/Chrome/Brave/Edge), termina
	// automaticamente quando o utilizador fecha a janela.
	if launchedApp && appCmd != nil {
		go func() {
			_ = appCmd.Wait()
			ui.signalQuit()
		}()
	}

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	select {
	case <-ui.quitCh:
	case <-sigCh:
	}

	shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutCtx)
	return nil
}

func launchDesktopWindow(url string) (*exec.Cmd, string, bool) {
	// Preferir janela dedicada (--app) sem barra de separadores/enderecos para
	// UX igual a aplicacao desktop nativa.
	appBrowsers := []string{
		"google-chrome",
		"google-chrome-stable",
		"chromium",
		"chromium-browser",
		"brave-browser",
		"microsoft-edge",
		"microsoft-edge-stable",
	}
	for _, bin := range appBrowsers {
		p, err := exec.LookPath(bin)
		if err != nil {
			continue
		}
		prof, err := os.MkdirTemp("", "vextn-gui-*")
		if err != nil {
			continue
		}
		cmd := exec.Command(p,
			"--app="+url,
			"--user-data-dir="+prof,
			"--no-first-run",
			"--no-default-browser-check",
			"--class=vextn-connect",
			"--window-size=780,740",
		)
		if err := cmd.Start(); err == nil {
			return cmd, prof, true
		}
		_ = os.RemoveAll(prof)
	}
	if p, err := exec.LookPath("xdg-open"); err == nil {
		cmd := exec.Command(p, url)
		_ = cmd.Start()
		return nil, "", false
	}
	fmt.Printf("vextn Connect GUI disponivel em: %s\n", url)
	return nil, "", false
}

func (u *linuxUI) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", u.handleIndex)
	mux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/x-icon")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		_, _ = w.Write(assets.IconICO)
	})
	mux.HandleFunc("/api/status", u.requireToken(u.handleStatus))
	mux.HandleFunc("/api/diagnose", u.requireToken(u.handleDiagnose))
	mux.HandleFunc("/api/connect", u.requireToken(u.handleConnect))
	mux.HandleFunc("/api/disconnect", u.requireToken(u.handleDisconnect))
	mux.HandleFunc("/api/repair", u.requireToken(u.handleRepair))
	mux.HandleFunc("/api/activate", u.requireToken(u.handleActivate))
	mux.HandleFunc("/api/report", u.requireToken(u.handleReport))
	mux.HandleFunc("/api/quit", u.requireToken(u.handleQuit))
	return mux
}

func (u *linuxUI) validToken(got string) bool {
	if got == "" || u.token == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(u.token)) == 1
}

func (u *linuxUI) requireToken(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := r.Header.Get("X-Vextn-Token")
		if tok == "" {
			tok = r.URL.Query().Get("t")
		}
		if !u.validToken(tok) {
			writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "sessao invalida"})
			return
		}
		next(w, r)
	}
}

func (u *linuxUI) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if !u.validToken(r.URL.Query().Get("t")) {
		http.Error(w, "Acesso negado (abra a partir do icone vextn Connect).", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	html := strings.ReplaceAll(linuxGUIHTML, "__TOKEN__", u.token)
	html = strings.ReplaceAll(html, "__VERSION__", version.Version)
	_, _ = w.Write([]byte(html))
}

func (u *linuxUI) handleStatus(w http.ResponseWriter, r *http.Request) {
	st := u.eng.Status(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"status":     st,
		"stateLabel": st.StateLabel(),
		"primaryIp":  st.PrimaryIP(),
		"isAdmin":    u.eng.Sys.IsAdmin(),
	})
}

func (u *linuxUI) handleDiagnose(w http.ResponseWriter, r *http.Request) {
	u.opMu.Lock()
	defer u.opMu.Unlock()
	rep := u.diag.Run(r.Context(), true)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"report":     rep,
		"reportText": diag.FormatReport(rep),
		"stateLabel": rep.Status.StateLabel(),
		"primaryIp":  rep.Status.PrimaryIP(),
	})
}

func (u *linuxUI) handleReport(w http.ResponseWriter, r *http.Request) {
	u.opMu.Lock()
	defer u.opMu.Unlock()
	rep := u.diag.Run(r.Context(), true)
	txt := diag.FormatReport(rep)
	_ = engine.CopyToClipboard(txt)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"report":     rep,
		"reportText": txt,
		"stateLabel": rep.Status.StateLabel(),
		"primaryIp":  rep.Status.PrimaryIP(),
	})
}

func (u *linuxUI) handleConnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	u.opMu.Lock()
	defer u.opMu.Unlock()
	var logs []string
	var err error
	if u.eng.Sys.IsAdmin() {
		err = u.eng.Connect(r.Context(), func(s string) { logs = append(logs, s) })
	} else {
		var out string
		out, err = engine.ElevateSelfOutput(r.Context(), []string{"connect"})
		if strings.TrimSpace(out) != "" {
			logs = append(logs, strings.TrimSpace(out))
		}
	}
	u.respondAction(w, r.Context(), logs, err)
}

func (u *linuxUI) handleDisconnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	u.opMu.Lock()
	defer u.opMu.Unlock()
	var logs []string
	var err error
	if u.eng.Sys.IsAdmin() {
		err = u.eng.Disconnect(r.Context(), func(s string) { logs = append(logs, s) })
	} else {
		var out string
		out, err = engine.ElevateSelfOutput(r.Context(), []string{"disconnect"})
		if strings.TrimSpace(out) != "" {
			logs = append(logs, strings.TrimSpace(out))
		}
	}
	u.respondAction(w, r.Context(), logs, err)
}

func (u *linuxUI) handleRepair(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	u.opMu.Lock()
	defer u.opMu.Unlock()
	var logs []string
	var err error
	if u.eng.Sys.IsAdmin() {
		err = u.eng.Repair(r.Context(), func(s string) { logs = append(logs, s) })
	} else {
		logs = append(logs, "A solicitar autorizacao de administrador (PolicyKit/pkexec)...")
		var out string
		out, err = engine.ElevateSelfOutput(r.Context(), []string{"repair"})
		if strings.TrimSpace(out) != "" {
			logs = append(logs, strings.TrimSpace(out))
		}
	}
	u.respondAction(w, r.Context(), logs, err)
}

func (u *linuxUI) handleActivate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "pedido invalido"})
		return
	}
	raw := strings.TrimSpace(body.Code)
	payload, err := activation.Parse(raw)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	u.opMu.Lock()
	defer u.opMu.Unlock()
	var logs []string
	if u.eng.Sys.IsAdmin() {
		err = u.eng.Activate(r.Context(), payload, func(s string) { logs = append(logs, s) })
		if err == nil {
			if exe, e := os.Executable(); e == nil {
				if werr := u.eng.Sys.InstallWatchdogTask(r.Context(), exe); werr != nil {
					logs = append(logs, "Aviso watchdog: "+werr.Error())
				} else {
					logs = append(logs, "Watchdog systemd ativado (a cada 2 min).")
				}
			}
		}
	} else {
		// Passa codigo via ficheiro temporario 0600 (nunca na linha de comandos).
		tmpPath := filepath.Join(os.TempDir(), fmt.Sprintf("vextn-code-%d.tmp", time.Now().UnixNano()))
		if werr := os.WriteFile(tmpPath, []byte(raw), 0o600); werr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": werr.Error()})
			return
		}
		defer os.Remove(tmpPath)
		logs = append(logs, "A solicitar autorizacao de administrador (PolicyKit/pkexec)...")
		var out string
		out, err = engine.ElevateSelfOutput(r.Context(), []string{"activate", "--code-file", tmpPath})
		if strings.TrimSpace(out) != "" {
			logs = append(logs, strings.TrimSpace(out))
		}
	}
	u.respondAction(w, r.Context(), logs, err)
}

func (u *linuxUI) respondAction(w http.ResponseWriter, ctx context.Context, logs []string, actionErr error) {
	rep := u.diag.Run(ctx, false)
	resp := map[string]any{
		"ok":         actionErr == nil,
		"logs":       activation.Redact(strings.Join(logs, "\n")),
		"report":     rep,
		"reportText": diag.FormatReport(rep),
		"status":     rep.Status,
		"stateLabel": rep.Status.StateLabel(),
		"primaryIp":  rep.Status.PrimaryIP(),
	}
	if actionErr != nil {
		resp["error"] = activation.Redact(actionErr.Error())
		writeJSON(w, http.StatusOK, resp)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (u *linuxUI) handleQuit(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	go func() {
		time.Sleep(150 * time.Millisecond)
		u.signalQuit()
	}()
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

const linuxGUIHTML = `<!doctype html>
<html lang="pt">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width,initial-scale=1" />
<title>vextn Connect — Rede Privada</title>
<link rel="icon" href="/favicon.ico" />
<style>
  :root {
    --void: #0A0E0B;
    --bg-soft: #101612;
    --panel: #1A211C;
    --panel-2: #212A24;
    --line: #29352C;
    --text: #F2F5EF;
    --muted: #8B978E;
    --verde: #7ED856;
    --floresta: #14532D;
    --warn: #F5B83D;
    --danger: #E5484D;
    --mono: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
    --sans: "Inter", system-ui, -apple-system, "Segoe UI", Roboto, sans-serif;
  }
  * { box-sizing: border-box; }
  body {
    margin: 0;
    background: var(--void);
    color: var(--text);
    font: 14px/1.5 var(--sans);
    padding: 18px;
  }
  .wrap { max-width: 740px; margin: 0 auto; display: grid; gap: 14px; }
  .head { display: flex; justify-content: space-between; align-items: center; gap: 12px; }
  .brand { display: flex; align-items: center; gap: 10px; font-weight: 700; font-size: 16px; letter-spacing: -0.02em; }
  .mark {
    width: 28px; height: 28px; border-radius: 7px; background: var(--panel); border: 1px solid var(--line);
    display: grid; place-items: center; color: var(--verde); font-family: var(--mono); font-weight: 700;
  }
  .card {
    background: var(--panel);
    border: 1px solid var(--line);
    border-radius: 12px;
    padding: 16px;
    display: grid;
    gap: 12px;
  }
  .card-title { font-size: 12px; text-transform: uppercase; letter-spacing: 0.06em; color: var(--muted); font-family: var(--mono); }
  .status-row { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; }
  .status-big { display: flex; align-items: center; gap: 10px; font-size: 20px; font-weight: 700; }
  .dot { width: 11px; height: 11px; border-radius: 50%; background: var(--muted); }
  .dot.ok { background: var(--verde); box-shadow: 0 0 0 4px rgba(126,216,86,.18); }
  .dot.warn { background: var(--warn); box-shadow: 0 0 0 4px rgba(245,184,61,.18); }
  .dot.err { background: var(--danger); box-shadow: 0 0 0 4px rgba(229,72,77,.18); }
  .meta-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(160px, 1fr)); gap: 10px; }
  .kv-k { font-size: 11.5px; color: var(--muted); }
  .kv-v { font-family: var(--mono); font-size: 12.5px; word-break: break-all; }
  .row { display: flex; gap: 8px; flex-wrap: wrap; align-items: center; }
  button {
    border: 1px solid var(--line);
    background: var(--panel-2);
    color: var(--text);
    border-radius: 10px;
    padding: 8px 14px;
    font: 500 13px/1.2 var(--sans);
    cursor: pointer;
  }
  button:hover:not(:disabled) { border-color: #3d4f42; background: #28342c; }
  button:disabled { opacity: 0.45; cursor: not-allowed; }
  .btn-primary { background: var(--verde); border-color: var(--verde); color: var(--void); font-weight: 600; }
  .btn-primary:hover:not(:disabled) { background: #8ee268; border-color: #8ee268; }
  .btn-ghost { background: transparent; }
  input {
    flex: 1;
    min-width: 240px;
    padding: 9px 11px;
    border-radius: 10px;
    border: 1px solid var(--line);
    background: #0e1410;
    color: var(--text);
    font: 12.5px var(--mono);
    outline: none;
  }
  input:focus { border-color: var(--verde); box-shadow: 0 0 0 3px rgba(126,216,86,.16); }
  .checks { display: grid; gap: 6px; }
  .chk {
    display: flex; justify-content: space-between; align-items: flex-start; gap: 10px;
    padding: 8px 10px; border-radius: 9px; background: var(--bg-soft); border: 1px solid var(--line);
  }
  .badge {
    font-family: var(--mono); font-size: 11px; padding: 2px 8px; border-radius: 999px;
    border: 1px solid var(--line); color: var(--muted); white-space: nowrap;
  }
  .badge.ok { color: var(--verde); border-color: var(--floresta); background: rgba(126,216,86,.1); }
  .badge.fail { color: #ff9da0; border-color: #5e2629; background: rgba(229,72,77,.12); }
  .small { font-size: 12px; color: var(--muted); }
  pre {
    margin: 0; padding: 10px 12px; border-radius: 10px; background: #0e1410; border: 1px solid var(--line);
    font: 12px/1.45 var(--mono); color: #d7e2d9; max-height: 180px; overflow: auto; white-space: pre-wrap;
  }
  .banner { padding: 9px 12px; border-radius: 10px; font-size: 12.5px; border: 1px solid var(--line); }
  .banner.ok { border-color: var(--floresta); background: rgba(126,216,86,.1); color: #c4f0b0; }
  .banner.err { border-color: #5e2629; background: rgba(229,72,77,.1); color: #ffb3b5; }
  .foot { display: flex; justify-content: space-between; align-items: center; font-size: 12px; color: var(--muted); }
</style>
</head>
<body>
<div class="wrap">
  <div class="head">
    <div class="brand">
      <div class="mark">V</div>
      <span>vextn Connect</span>
      <span class="badge">Linux · __VERSION__</span>
    </div>
    <div class="row">
      <button class="btn-ghost" id="btnRefresh" type="button" onclick="refreshStatus()">↻ Atualizar</button>
      <button class="btn-ghost" type="button" onclick="quitApp()">Sair</button>
    </div>
  </div>

  <div id="banner" style="display:none"></div>

  <div class="card">
    <div class="card-title">Estado da ligação</div>
    <div class="status-row">
      <div class="status-big">
        <span class="dot" id="dot"></span>
        <span id="stateLabel">A verificar…</span>
      </div>
      <span class="small" id="adminTag"></span>
    </div>
    <div class="meta-grid">
      <div><div class="kv-k">Plano de controlo</div><div class="kv-v" id="mServer">—</div></div>
      <div><div class="kv-k">Máquina</div><div class="kv-v" id="mHost">—</div></div>
      <div><div class="kv-k">IP privado</div><div class="kv-v" id="mIP">—</div></div>
      <div><div class="kv-k">Túnel</div><div class="kv-v" id="mTunnel">—</div></div>
    </div>
    <div class="row">
      <button type="button" data-act onclick="runPost('/api/connect', 'A ligar…')">Ligar</button>
      <button type="button" data-act onclick="runPost('/api/disconnect', 'A desligar…')">Desligar</button>
      <button type="button" data-act onclick="runDiag()">Diagnosticar (5 testes)</button>
      <button class="btn-primary" type="button" data-act onclick="runPost('/api/repair', 'A reparar ligação…')">Reparar ligação</button>
      <button type="button" data-act onclick="copyReport()">Copiar relatório</button>
    </div>
  </div>

  <div class="card">
    <div class="card-title">Ativar ou reativar máquina (sem conta no portal)</div>
    <div class="small">Cole o Código de Ativação vextn (<code>vextn1:…</code>) ou o comando <code>tailscale up</code> gerado na aba Chaves:</div>
    <div class="row">
      <input id="codeInput" type="text" placeholder="vextn1:... ou tailscale up --login-server=... --authkey=..." autocomplete="off" />
      <button class="btn-primary" type="button" data-act onclick="runActivate()">Ativar / Reativar</button>
    </div>
    <div class="small">A chave de ativação é usada apenas uma vez e nunca é guardada no disco.</div>
  </div>

  <div class="card">
    <div class="card-title">Diagnóstico (5 verificações) e registo de ações</div>
    <div class="checks" id="checksList">
      <div class="small">Clique em <strong>Diagnosticar (5 testes)</strong> para verificar Internet, plano de controlo, relay DERP, serviço Linux e sessão.</div>
    </div>
    <pre id="logBox">Pronto.</pre>
  </div>

  <div class="foot">
    <span>vextn Connect Linux · Auto-recuperação via systemd timer (vextn-watchdog)</span>
    <span id="lastCheck">—</span>
  </div>
</div>

<script>
const TOKEN = "__TOKEN__";
let busy = false;

function setBusy(v, msg) {
  busy = v;
  document.querySelectorAll('[data-act], #btnRefresh').forEach(b => b.disabled = v);
  if (msg) document.getElementById('logBox').textContent = msg;
}

function showBanner(kind, text) {
  const el = document.getElementById('banner');
  if (!text) { el.style.display = 'none'; return; }
  el.className = 'banner ' + kind;
  el.textContent = text;
  el.style.display = 'block';
}

function renderStatus(st, label, ip, isAdmin) {
  document.getElementById('stateLabel').textContent = label || st.backendState || 'Desconhecido';
  document.getElementById('mServer').textContent = st.serverUrl || 'Não configurado';
  document.getElementById('mHost').textContent = st.hostname || '—';
  document.getElementById('mIP').textContent = ip || '—';
  document.getElementById('mTunnel').textContent = st.tunnelMode || '—';
  const dot = document.getElementById('dot');
  dot.className = 'dot ' + (st.connected ? 'ok' : (st.needsReauth || (!st.serviceRunning && st.installed) ? 'err' : 'warn'));
  if (typeof isAdmin === 'boolean') {
    document.getElementById('adminTag').textContent = isAdmin ? 'Modo root' : 'Elevação gráfica (pkexec) sob demanda';
  }
  document.getElementById('lastCheck').textContent = 'Atualizado ' + new Date().toLocaleTimeString();
}

function renderChecks(checks) {
  const box = document.getElementById('checksList');
  if (!checks || !checks.length) return;
  box.innerHTML = '';
  for (const c of checks) {
    const row = document.createElement('div');
    row.className = 'chk';
    const left = document.createElement('div');
    const title = document.createElement('div');
    title.style.fontWeight = '600';
    title.textContent = c.title;
    const det = document.createElement('div');
    det.className = 'small';
    det.textContent = c.detail + (c.latencyMs ? ' (' + c.latencyMs + ' ms)' : '');
    left.appendChild(title);
    left.appendChild(det);
    if (!c.ok && c.suggestion) {
      const sug = document.createElement('div');
      sug.className = 'small';
      sug.style.color = '#f6d58b';
      sug.textContent = '→ ' + c.suggestion;
      left.appendChild(sug);
    }
    const badge = document.createElement('span');
    badge.className = 'badge ' + (c.ok ? 'ok' : 'fail');
    badge.textContent = c.ok ? 'OK' : 'FALHA';
    row.appendChild(left);
    row.appendChild(badge);
    box.appendChild(row);
  }
}

async function api(path, opts = {}) {
  const res = await fetch(path, {
    ...opts,
    headers: { 'X-Vextn-Token': TOKEN, 'Content-Type': 'application/json', ...(opts.headers || {}) },
  });
  return res.json();
}

async function refreshStatus() {
  if (busy) return;
  try {
    const d = await api('/api/status');
    if (d.status) renderStatus(d.status, d.stateLabel, d.primaryIp, d.isAdmin);
  } catch (e) {
    showBanner('err', 'Erro ao consultar estado: ' + e);
  }
}

async function runDiag() {
  if (busy) return;
  setBusy(true, 'A executar 5 verificações de diagnóstico…');
  showBanner('', '');
  try {
    const d = await api('/api/diagnose');
    if (d.report) {
      renderStatus(d.report.status, d.stateLabel, d.primaryIp);
      renderChecks(d.report.checks);
    }
    document.getElementById('logBox').textContent = d.reportText || 'Concluído.';
  } catch (e) {
    showBanner('err', 'Falha no diagnóstico: ' + e);
  } finally {
    setBusy(false);
  }
}

async function runPost(path, msg, bodyObj) {
  if (busy) return;
  setBusy(true, msg);
  showBanner('', '');
  try {
    const d = await api(path, { method: 'POST', body: bodyObj ? JSON.stringify(bodyObj) : '{}' });
    if (d.status) renderStatus(d.status, d.stateLabel, d.primaryIp);
    if (d.report && d.report.checks) renderChecks(d.report.checks);
    const out = [d.logs, d.error ? ('ERRO: ' + d.error) : '', d.reportText].filter(Boolean).join('\n\n');
    document.getElementById('logBox').textContent = out || 'Concluído.';
    if (d.ok) showBanner('ok', 'Operação concluída com sucesso.');
    else showBanner('err', d.error || 'A operação falhou.');
  } catch (e) {
    showBanner('err', 'Erro de comunicação: ' + e);
  } finally {
    setBusy(false);
  }
}

async function runActivate() {
  const inp = document.getElementById('codeInput');
  const code = inp.value.trim();
  if (!code) { showBanner('err', 'Cole um Código de Ativação vextn1:... ou comando tailscale up.'); return; }
  inp.value = '';
  await runPost('/api/activate', 'A ativar máquina na rede privada vextn…', { code });
}

async function copyReport() {
  if (busy) return;
  setBusy(true, 'A gerar relatório de diagnóstico (sem segredos)…');
  try {
    const d = await api('/api/report');
    if (d.report) {
      renderStatus(d.report.status, d.stateLabel, d.primaryIp);
      renderChecks(d.report.checks);
    }
    document.getElementById('logBox').textContent = d.reportText || '';
    if (navigator.clipboard && d.reportText) {
      await navigator.clipboard.writeText(d.reportText).catch(() => {});
    }
    showBanner('ok', 'Relatório de diagnóstico (sem segredos) copiado para a área de transferência.');
  } catch (e) {
    showBanner('err', 'Não foi possível gerar o relatório: ' + e);
  } finally {
    setBusy(false);
  }
}

async function quitApp() {
  try { await api('/api/quit', { method: 'POST' }); } catch {}
  window.close();
}

window.addEventListener('beforeunload', () => {
  try { navigator.sendBeacon('/api/quit?t=' + encodeURIComponent(TOKEN)); } catch {}
});

refreshStatus();
setInterval(refreshStatus, 10000);
</script>
</body>
</html>`
