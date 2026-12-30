package engine

import (
	"regexp"
	"strconv"
	"strings"
)

var reProductGUID = regexp.MustCompile(`\{[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}\}`)

// ParseEngineVersion extrai e normaliza uma versao numerica (ex.: "1.98.8", "1.106.6")
// da saida de `tailscale version` ou do campo DisplayVersion do registo Windows.
func ParseEngineVersion(raw string) string {
	for _, line := range strings.Split(raw, "\n") {
		s := strings.TrimSpace(line)
		if s == "" {
			continue
		}
		s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
		if idx := strings.IndexAny(s, " \t-+"); idx >= 0 {
			s = s[:idx]
		}
		parts := strings.Split(s, ".")
		if len(parts) < 2 {
			return ""
		}
		for _, p := range parts {
			if p == "" {
				return ""
			}
			for _, r := range p {
				if r < '0' || r > '9' {
					return ""
				}
			}
		}
		return strings.Join(parts, ".")
	}
	return ""
}

// CompareSemVer compara duas versoes numericas separadas por ponto.
// Devolve (-1, true) se a < b, (0, true) se a == b, (1, true) se a > b,
// ou (0, false) se alguma versao for invalida.
func CompareSemVer(a, b string) (int, bool) {
	pa := ParseEngineVersion(a)
	pb := ParseEngineVersion(b)
	if pa == "" || pb == "" {
		return 0, false
	}
	as := strings.Split(pa, ".")
	bs := strings.Split(pb, ".")
	n := len(as)
	if len(bs) > n {
		n = len(bs)
	}
	for i := 0; i < n; i++ {
		var ai, bi int
		if i < len(as) {
			ai, _ = strconv.Atoi(as[i])
		}
		if i < len(bs) {
			bi, _ = strconv.Atoi(bs[i])
		}
		if ai < bi {
			return -1, true
		}
		if ai > bi {
			return 1, true
		}
	}
	return 0, true
}

// ShouldReplaceEngine decide se o motor instalado deve ser substituido pela
// versao target aprovada e se e necessario desinstalar primeiro (downgrade).
func ShouldReplaceEngine(installed, target string) (replace bool, needsUninstall bool) {
	t := ParseEngineVersion(target)
	inst := ParseEngineVersion(installed)
	if inst == "" {
		return true, false
	}
	if t == "" {
		return false, false
	}
	cmp, ok := CompareSemVer(inst, t)
	if !ok {
		return true, true
	}
	if cmp == 0 {
		return false, false
	}
	if cmp < 0 {
		return true, false
	}
	return true, true
}

// ExtractProductGUID devolve o primeiro GUID MSI {XXXXXXXX-...} encontrado em s.
func ExtractProductGUID(s string) string {
	return reProductGUID.FindString(s)
}
