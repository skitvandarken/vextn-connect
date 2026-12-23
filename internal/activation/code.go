package activation

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

const Prefix = "vextn1:"

// Payload representa os parametros necessarios para ligar uma maquina Windows
// a um plano de controlo Headscale da vextn.
type Payload struct {
	ServerURL       string `json:"s"`
	AuthKey         string `json:"k"`
	AdvertiseRoutes string `json:"r,omitempty"`
	Hostname        string `json:"h,omitempty"`
	DERPURL         string `json:"d,omitempty"`
	AcceptRoutes    *bool  `json:"ar,omitempty"`
	AcceptDNS       *bool  `json:"ad,omitempty"`
}

// EffectiveAcceptRoutes devolve true por omissao (maquinas cliente acedem a sub-redes).
func (p Payload) EffectiveAcceptRoutes() bool {
	if p.AcceptRoutes == nil {
		return true
	}
	return *p.AcceptRoutes
}

// EffectiveAcceptDNS devolve true por omissao (MagicDNS / DNS da organizacao).
func (p Payload) EffectiveAcceptDNS() bool {
	if p.AcceptDNS == nil {
		return true
	}
	return *p.AcceptDNS
}

// Encode gera um codigo compacto vextn1:<base64url(json)>.
func Encode(p Payload) (string, error) {
	if err := p.Validate(); err != nil {
		return "", err
	}
	p.ServerURL = strings.TrimRight(strings.TrimSpace(p.ServerURL), "/")
	p.AuthKey = strings.TrimSpace(p.AuthKey)
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	return Prefix + base64.RawURLEncoding.EncodeToString(raw), nil
}

// Parse aceita:
//  1. Codigo compacto vextn1:<base64url(json)>
//  2. Comando colado diretamente do portal: tailscale up --login-server=... --authkey=...
func Parse(input string) (Payload, error) {
	s := strings.TrimSpace(input)
	if s == "" {
		return Payload{}, errors.New("codigo de ativacao vazio")
	}
	if strings.HasPrefix(strings.ToLower(s), Prefix) {
		return parseCode(s[len(Prefix):])
	}
	if strings.Contains(s, "--login-server") || strings.Contains(s, "--authkey") {
		return parseTailscaleCmd(s)
	}
	return Payload{}, errors.New("formato invalido: cole um codigo vextn1:... ou um comando 'tailscale up --login-server=... --authkey=...'")
}

func parseCode(encoded string) (Payload, error) {
	encoded = strings.TrimSpace(encoded)
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		// Tolerar padding '=' caso copiado com base64 padrao.
		raw, err = base64.URLEncoding.DecodeString(encoded)
		if err != nil {
			return Payload{}, fmt.Errorf("codigo vextn1 corrompido: %w", err)
		}
	}
	var p Payload
	if err := json.Unmarshal(raw, &p); err != nil {
		return Payload{}, fmt.Errorf("conteudo do codigo invalido: %w", err)
	}
	p.ServerURL = strings.TrimRight(strings.TrimSpace(p.ServerURL), "/")
	p.AuthKey = strings.TrimSpace(p.AuthKey)
	if err := p.Validate(); err != nil {
		return Payload{}, err
	}
	return p, nil
}

func parseTailscaleCmd(cmd string) (Payload, error) {
	tokens := splitShellArgs(cmd)
	var p Payload
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		key, val, hasEq := strings.Cut(tok, "=")
		nextVal := func() string {
			if hasEq {
				return strings.Trim(val, `"'`)
			}
			if i+1 < len(tokens) {
				i++
				return strings.Trim(tokens[i], `"'`)
			}
			return ""
		}
		switch key {
		case "--login-server":
			p.ServerURL = strings.TrimRight(strings.TrimSpace(nextVal()), "/")
		case "--authkey", "--auth-key":
			p.AuthKey = strings.TrimSpace(nextVal())
		case "--advertise-routes":
			p.AdvertiseRoutes = strings.TrimSpace(nextVal())
		case "--hostname":
			p.Hostname = strings.TrimSpace(nextVal())
		case "--accept-routes":
			b := true
			if hasEq {
				b = strings.EqualFold(val, "true") || val == "1"
			}
			p.AcceptRoutes = &b
		case "--accept-dns":
			b := true
			if hasEq {
				b = strings.EqualFold(val, "true") || val == "1"
			}
			p.AcceptDNS = &b
		}
	}
	if err := p.Validate(); err != nil {
		return Payload{}, err
	}
	return p, nil
}

func (p Payload) Validate() error {
	srv := strings.TrimSpace(p.ServerURL)
	if srv == "" {
		return errors.New("URL do plano de controlo em falta")
	}
	u, err := url.Parse(srv)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf("URL do plano de controlo invalido: %q", srv)
	}
	if strings.TrimSpace(p.AuthKey) == "" {
		return errors.New("chave de ativacao (pre-auth key) em falta")
	}
	return nil
}

func splitShellArgs(s string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

var (
	reAuthKeyFlag = regexp.MustCompile(`(--auth-?key[=\s]+)([^\s"']+)`)
	reCodeToken   = regexp.MustCompile(`vextn1:[A-Za-z0-9_\-=]+`)
	reKnownKeys   = regexp.MustCompile(`\b(tskey-[A-Za-z0-9_\-]+|hskey-[A-Za-z0-9_\-]+|vx_[A-Za-z0-9_\-]+)\b`)
)

// Redact oculta chaves e codigos de ativacao antes de gravar logs ou relatorios.
func Redact(s string) string {
	s = reAuthKeyFlag.ReplaceAllString(s, `${1}[REDACTED]`)
	s = reCodeToken.ReplaceAllString(s, "vextn1:[REDACTED]")
	s = reKnownKeys.ReplaceAllString(s, "[REDACTED]")
	return s
}
