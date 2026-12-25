package watchdog

import (
	"context"
	"fmt"
	"time"

	"github.com/skitvandarken/vextn-connect/internal/config"
	"github.com/skitvandarken/vextn-connect/internal/engine"
)

// Result descreve a acao tomada numa passagem do watchdog.
type Result struct {
	Action string `json:"action"` // noop | healthy | paused | needs_reauth | cooldown | repaired | failed
	Detail string `json:"detail"`
}

// RunOnce verifica a saude do tunel e recupera automaticamente quando necessario,
// respeitando pausa manual do utilizador, sessao expirada e backoff exponencial.
func RunOnce(ctx context.Context, eng *engine.Engine) Result {
	cfg, err := config.Load()
	if err != nil {
		return Result{Action: "failed", Detail: err.Error()}
	}
	if cfg.ServerURL == "" {
		return Result{Action: "noop", Detail: "maquina ainda nao ativada"}
	}
	// Atualizacoes do motor podem recriar atalhos/arranque da interface propria.
	_ = eng.Sys.HardenEngineUI(ctx)
	if cfg.UserDisconnected {
		return Result{Action: "paused", Detail: "tunel desligado manualmente pelo utilizador"}
	}

	st := eng.Status(ctx)
	now := time.Now().UTC()
	if st.Connected {
		cfg.LastHealthyAt = &now
		cfg.ConsecutiveFailures = 0
		_ = config.Save(cfg)
		return Result{Action: "healthy", Detail: "ligado (" + st.PrimaryIP() + ")"}
	}
	if st.NeedsReauth {
		config.AppendLog("warn", "watchdog: sessao expirada/revogada — requer nova chave na GUI")
		return Result{Action: "needs_reauth", Detail: "sessao requer reativacao com nova chave"}
	}

	// Backoff simples para nao reiniciar em loop quando o PC esta sem Internet.
	if cfg.LastRepairAt != nil {
		wait := cooldownFor(cfg.ConsecutiveFailures)
		if rem := wait - now.Sub(*cfg.LastRepairAt); rem > 0 {
			return Result{
				Action: "cooldown",
				Detail: fmt.Sprintf("em espera de backoff (%s restantes)", rem.Truncate(time.Second)),
			}
		}
	}

	config.AppendLog("warn", fmt.Sprintf("watchdog: estado degradado (%s), a iniciar recuperacao", st.BackendState))
	if err := eng.Repair(ctx, nil); err != nil {
		cfg.ConsecutiveFailures++
		cfg.LastRepairAt = &now
		_ = config.Save(cfg)
		config.AppendLog("error", "watchdog: reparacao falhou: "+err.Error())
		return Result{Action: "failed", Detail: err.Error()}
	}
	return Result{Action: "repaired", Detail: "ligacao recuperada automaticamente"}
}

func cooldownFor(failures int) time.Duration {
	switch {
	case failures <= 0:
		return 0
	case failures == 1:
		return 2 * time.Minute
	case failures == 2:
		return 5 * time.Minute
	default:
		return 15 * time.Minute
	}
}
