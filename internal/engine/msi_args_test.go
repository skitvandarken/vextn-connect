package engine

import (
	"strings"
	"testing"
)

func TestEngineMSIArgsSilentAndLocked(t *testing.T) {
	args := strings.Join(EngineMSIArgs(`C:\x\e.msi`, "https://a.ctrl.vextn.com/"), " ")
	for _, want := range []string{"/qn", "/norestart", "TS_NOLAUNCH=1", "TS_WINUI=0", "TS_UNATTENDEDMODE=always", "TS_ALLOWINCOMINGCONNECTIONS=always", "TS_PREFERENCESMENU=hide", "TS_LOGINURL=https://a.ctrl.vextn.com"} {
		if !strings.Contains(args, want) {
			t.Errorf("falta %q em %s", want, args)
		}
	}
	if strings.Contains(args, "TS_ALLOWINCOMINGCONNECTIONS=never") {
		t.Error("TS_ALLOWINCOMINGCONNECTIONS=never ativa Shields Up e bloqueia trafego entrante")
	}
	if strings.Contains(args, "TS_LOGINURL=https://a.ctrl.vextn.com/") {
		t.Error("barra final nao removida")
	}
	if strings.Contains(strings.Join(EngineMSIArgs("m.msi", ""), " "), "TS_LOGINURL") {
		t.Error("TS_LOGINURL nao deve existir sem servidor")
	}
}
