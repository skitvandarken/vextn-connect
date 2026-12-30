package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/skitvandarken/vextn-connect/internal/activation"
	"github.com/skitvandarken/vextn-connect/internal/config"
	"github.com/skitvandarken/vextn-connect/internal/diag"
	"github.com/skitvandarken/vextn-connect/internal/engine"
	"github.com/skitvandarken/vextn-connect/internal/gui"
	"github.com/skitvandarken/vextn-connect/internal/version"
	"github.com/skitvandarken/vextn-connect/internal/watchdog"
)

func main() {
	eng := engine.New()
	if len(os.Args) <= 1 {
		if err := gui.Run(eng); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	sub := strings.ToLower(strings.TrimSpace(os.Args[1]))
	args := os.Args[2:]
	ctx := context.Background()

	var err error
	switch sub {
	case "gui":
		err = gui.Run(eng)
	case "activate":
		err = cmdActivate(ctx, eng, args)
	case "connect":
		err = eng.Connect(ctx, logStdout)
	case "disconnect":
		err = eng.Disconnect(ctx, logStdout)
	case "repair":
		err = eng.Repair(ctx, logStdout)
	case "status":
		err = cmdStatus(ctx, eng, args)
	case "diagnose":
		err = cmdDiagnose(ctx, eng, args)
	case "watchdog":
		res := watchdog.RunOnce(ctx, eng)
		printJSON(res)
		if res.Action == "failed" {
			os.Exit(1)
		}
	case "install-engine":
		err = cmdInstallEngine(ctx, eng, args)
	case "install-watchdog":
		exe, e := os.Executable()
		if e != nil {
			err = e
		} else {
			err = eng.Sys.InstallWatchdogTask(ctx, exe)
		}
		if err == nil {
			logStdout("Auto-recuperacao vextn-watchdog instalada (a cada 2 minutos).")
		}
	case "uninstall-watchdog":
		err = eng.Sys.UninstallWatchdogTask(ctx)
		if err == nil {
			logStdout("Auto-recuperacao vextn-watchdog removida.")
		}
	case "encode-code":
		err = cmdEncodeCode(args)
	case "version", "--version", "-v":
		fmt.Println("vextn-connect", version.Full())
	case "help", "--help", "-h":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "subcomando desconhecido: %q\n\n", sub)
		printUsage()
		os.Exit(2)
	}

	if err != nil {
		config.AppendLog("error", sub+": "+err.Error())
		fmt.Fprintln(os.Stderr, "erro:", activation.Redact(err.Error()))
		os.Exit(1)
	}
}

func cmdActivate(ctx context.Context, eng *engine.Engine, args []string) error {
	fs := flag.NewFlagSet("activate", flag.ContinueOnError)
	code := fs.String("code", "", "Codigo de ativacao vextn1:... ou comando de ativacao gerado no portal")
	codeFile := fs.String("code-file", "", "Ficheiro temporario contendo o codigo (apagado apos leitura)")
	server := fs.String("server", "", "URL do plano de controlo (ex.: https://acme.ctrl.vextn.com)")
	authKey := fs.String("authkey", "", "Pre-auth key emitida pelo portal")
	routes := fs.String("routes", "", "Sub-redes LAN a anunciar (ex.: 10.10.0.0/24)")
	hostname := fs.String("hostname", "", "Nome opcional da maquina")
	derp := fs.String("derp", "", "URL do relay DERP")
	acceptRoutes := fs.Bool("accept-routes", true, "Aceitar rotas anunciadas por outros sites")
	acceptDNS := fs.Bool("accept-dns", true, "Aceitar DNS da organizacao (MagicDNS)")
	withWatchdog := fs.Bool("watchdog", true, "Instalar tarefa agendada de auto-recuperacao")
	if err := fs.Parse(args); err != nil {
		return err
	}

	rawCode := strings.TrimSpace(*code)
	if *codeFile != "" {
		b, err := os.ReadFile(*codeFile)
		_ = os.Remove(*codeFile)
		if err != nil {
			return fmt.Errorf("ler ficheiro de codigo: %w", err)
		}
		rawCode = strings.TrimSpace(string(b))
	}

	var p activation.Payload
	if rawCode != "" {
		var err error
		p, err = activation.Parse(rawCode)
		if err != nil {
			return err
		}
	} else {
		p = activation.Payload{
			ServerURL:       strings.TrimSpace(*server),
			AuthKey:         strings.TrimSpace(*authKey),
			AdvertiseRoutes: strings.TrimSpace(*routes),
			Hostname:        strings.TrimSpace(*hostname),
			DERPURL:         strings.TrimSpace(*derp),
			AcceptRoutes:    acceptRoutes,
			AcceptDNS:       acceptDNS,
		}
	}
	if err := eng.Activate(ctx, p, logStdout); err != nil {
		return err
	}
	if *withWatchdog {
		if exe, err := os.Executable(); err == nil {
			if err := eng.Sys.InstallWatchdogTask(ctx, exe); err != nil {
				logStdout("Aviso ao registar watchdog: " + err.Error())
			}
		}
	}
	return nil
}

func cmdStatus(ctx context.Context, eng *engine.Engine, args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "Saida em JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	st := eng.Status(ctx)
	if *asJSON {
		printJSON(st)
		return nil
	}
	fmt.Printf("Estado:   %s (%s)\n", st.StateLabel(), st.BackendState)
	fmt.Printf("Servidor: %s\n", st.ServerURL)
	fmt.Printf("Maquina:  %s\n", st.Hostname)
	fmt.Printf("IPs:      %s\n", strings.Join(st.TailscaleIPs, ", "))
	if st.TunnelMode != "" {
		fmt.Printf("Tunel:    %s\n", st.TunnelMode)
	}
	return nil
}

func cmdDiagnose(ctx context.Context, eng *engine.Engine, args []string) error {
	fs := flag.NewFlagSet("diagnose", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "Saida em JSON")
	netcheck := fs.Bool("netcheck", true, "Incluir netcheck")
	if err := fs.Parse(args); err != nil {
		return err
	}
	rep := diag.New(eng).Run(ctx, *netcheck)
	if *asJSON {
		printJSON(rep)
		return nil
	}
	fmt.Print(diag.FormatReport(rep))
	return nil
}

func cmdEncodeCode(args []string) error {
	fs := flag.NewFlagSet("encode-code", flag.ContinueOnError)
	server := fs.String("server", "", "URL do plano de controlo")
	authKey := fs.String("authkey", "", "Pre-auth key")
	routes := fs.String("routes", "", "Sub-redes LAN")
	hostname := fs.String("hostname", "", "Hostname opcional")
	if err := fs.Parse(args); err != nil {
		return err
	}
	code, err := activation.Encode(activation.Payload{
		ServerURL:       *server,
		AuthKey:         *authKey,
		AdvertiseRoutes: *routes,
		Hostname:        *hostname,
	})
	if err != nil {
		return err
	}
	fmt.Println(code)
	return nil
}

func logStdout(msg string) {
	fmt.Println(activation.Redact(msg))
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func printUsage() {
	fmt.Print(`vextn-connect — Cliente Windows para rede privada vextn

Uso:
  vextn-connect.exe                     Abre a interface grafica (e bandeja do sistema)
  vextn-connect.exe activate [opcoes]   Ativa a maquina silenciosamente (--code ou --server + --authkey)
  vextn-connect.exe status [--json]     Mostra o estado atual do tunel
  vextn-connect.exe diagnose [--json]   Executa os 5 testes de diagnostico
  vextn-connect.exe repair              Repara servico, politicas, DNS e reconecta
  vextn-connect.exe connect             Liga usando a configuracao guardada
  vextn-connect.exe disconnect          Desliga o tunel (pausa o watchdog)
  vextn-connect.exe install-engine      Instala o motor de rede em modo silencioso (sem janelas)
  vextn-connect.exe watchdog            Executa uma passagem de auto-recuperacao
  vextn-connect.exe install-watchdog    Regista tarefa agendada de auto-recuperacao (SYSTEM)
  vextn-connect.exe uninstall-watchdog  Remove tarefa agendada de auto-recuperacao
  vextn-connect.exe encode-code         Gera um codigo compacto vextn1:...
  vextn-connect.exe version             Mostra versao do binario
`)
}

// cmdInstallEngine instala o motor de rede em modo silencioso (usado pelos
// instaladores, antes da ativacao), esconde a interface propria do motor e
// garante que o servico esta a correr.
func cmdInstallEngine(ctx context.Context, eng *engine.Engine, args []string) error {
	fs := flag.NewFlagSet("install-engine", flag.ContinueOnError)
	server := fs.String("server", "", "URL do plano de controlo (opcional)")
	msi := fs.String("msi", "", "Caminho do MSI do motor (Windows; por omissao usa o embutido)")
	keepEngine := fs.Bool("keep-engine", false, "Nao substituir o motor se ja existir outra versao instalada")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *msi != "" {
		os.Setenv("VEXTN_ENGINE_MSI", *msi)
	}
	if *keepEngine {
		os.Setenv("VEXTN_KEEP_ENGINE", "1")
	}
	if err := eng.Sys.EnsureTailscaleInstalled(ctx, *server, logStdout); err != nil {
		return fmt.Errorf("instalar motor: %w", err)
	}
	if err := eng.Sys.HardenEngineUI(ctx); err != nil {
		logStdout("Aviso ao ocultar interface do motor: " + err.Error())
	}
	if _, running, _ := eng.Sys.ServiceRunning(ctx); !running {
		if err := eng.Sys.RestartService(ctx); err != nil {
			return fmt.Errorf("iniciar servico do motor: %w", err)
		}
	}
	logStdout("Motor de rede instalado e ativo.")
	return nil
}
