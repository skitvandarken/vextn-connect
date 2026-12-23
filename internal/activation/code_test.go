package activation

import (
	"strings"
	"testing"
)

func TestEncodeAndParseCode(t *testing.T) {
	ar := true
	ad := false
	orig := Payload{
		ServerURL:       "https://acme.ctrl.vextn.com/",
		AuthKey:         "tskey-auth-secret-12345",
		AdvertiseRoutes: "10.10.0.0/24,10.20.0.0/24",
		Hostname:        "lad-hq-srv01",
		AcceptRoutes:    &ar,
		AcceptDNS:       &ad,
	}
	code, err := Encode(orig)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !strings.HasPrefix(code, Prefix) {
		t.Fatalf("expected prefix %q, got %q", Prefix, code)
	}
	got, err := Parse(code)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got.ServerURL != "https://acme.ctrl.vextn.com" {
		t.Fatalf("ServerURL = %q", got.ServerURL)
	}
	if got.AuthKey != orig.AuthKey {
		t.Fatalf("AuthKey mismatch")
	}
	if got.AdvertiseRoutes != orig.AdvertiseRoutes || got.Hostname != orig.Hostname {
		t.Fatalf("fields mismatch: %+v", got)
	}
	if !got.EffectiveAcceptRoutes() || got.EffectiveAcceptDNS() {
		t.Fatalf("flags mismatch: ar=%v ad=%v", got.EffectiveAcceptRoutes(), got.EffectiveAcceptDNS())
	}
}

func TestParseTailscaleUpCommand(t *testing.T) {
	cmd := `tailscale up --login-server=https://banco.ctrl.vextn.com --authkey=vx_abc999 --advertise-routes=192.168.10.0/24 --hostname="srv-contab"`
	got, err := Parse(cmd)
	if err != nil {
		t.Fatalf("Parse cmd: %v", err)
	}
	if got.ServerURL != "https://banco.ctrl.vextn.com" || got.AuthKey != "vx_abc999" {
		t.Fatalf("unexpected payload: %+v", got)
	}
	if got.AdvertiseRoutes != "192.168.10.0/24" || got.Hostname != "srv-contab" {
		t.Fatalf("unexpected optional fields: %+v", got)
	}
}

func TestRedactSecrets(t *testing.T) {
	in := `cmd: tailscale up --login-server=https://a.ctrl.vextn.com --authkey=tskey-auth-supersecret code=vextn1:eyJzIjoiYSJ9 key=vx_token123`
	out := Redact(in)
	for _, secret := range []string{"supersecret", "eyJzIjoiYSJ9", "vx_token123"} {
		if strings.Contains(out, secret) {
			t.Fatalf("secret %q leaked in %q", secret, out)
		}
	}
}
