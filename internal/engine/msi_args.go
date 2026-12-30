package engine

import "strings"

// EngineMSIArgs devolve os argumentos do msiexec para uma instalacao totalmente
// silenciosa do motor de rede, sem ecras de login/arranque e com a interface do
// motor reduzida ao minimo (o utilizador usa apenas a GUI do vextn Connect).
//
// Referencia das propriedades: documentacao oficial MSI do fornecedor do motor.
func EngineMSIArgs(msiPath, serverURL string) []string {
	args := []string{
		"/i", msiPath, "/qn", "/norestart",
		"TS_NOLAUNCH=1",            // nao abrir o cliente no fim da instalacao
		"TS_WINUI=0",               // nao instalar a interface em janela (WinUI/Windows App SDK)
		"TS_UNATTENDEDMODE=always", // servico ativo sem sessao e sem opcao de desligar
		"TS_ALLOWINCOMINGCONNECTIONS=always",
		"TS_INSTALLUPDATES=never", // atualizacoes controladas pela vextn
		"TS_PREFERENCESMENU=hide",
		"TS_EXITNODEMENU=hide",
		"TS_NETWORKDEVICES=hide",
		"TS_ADMINCONSOLE=hide",
		"TS_UPDATEMENU=hide",
		"TS_TESTMENU=hide",
		"TS_ONBOARDING_FLOW=hide",
	}
	if s := strings.TrimRight(strings.TrimSpace(serverURL), "/"); s != "" {
		args = append(args, "TS_LOGINURL="+s)
	}
	return args
}
