#!/usr/bin/env bash
# Instalacao silenciosa e resiliente do vextn-connect em Linux (desktops e servidores).
# Uso:
#   curl -fsSL https://github.com/skitvandarken/vextn-connect/releases/latest/download/install-linux.sh | sudo bash
#   curl -fsSL https://github.com/skitvandarken/vextn-connect/releases/latest/download/install-linux.sh | sudo bash -s -- --code "vextn1:..."
set -euo pipefail

REPO="${VEXTN_REPO:-skitvandarken/vextn-connect}"
VERSION="${VEXTN_VERSION:-latest}"
CODE=""
SERVER=""
AUTHKEY=""
ROUTES=""
HOSTNAME_ARG=""

while [ $# -gt 0 ]; do
  case "$1" in
    --code) CODE="${2:-}"; shift 2 ;;
    --server) SERVER="${2:-}"; shift 2 ;;
    --authkey) AUTHKEY="${2:-}"; shift 2 ;;
    --routes) ROUTES="${2:-}"; shift 2 ;;
    --hostname) HOSTNAME_ARG="${2:-}"; shift 2 ;;
    --version) VERSION="${2:-latest}"; shift 2 ;;
    --repo) REPO="${2:-$REPO}"; shift 2 ;;
    *) echo "Opcao desconhecida: $1" >&2; exit 2 ;;
  esac
done

if [ "$(id -u)" -ne 0 ]; then
  echo "Execute como root (ex.: sudo bash install-linux.sh ...)." >&2
  exit 1
fi

ARCH_RAW="$(uname -m)"
case "$ARCH_RAW" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *) echo "Arquitetura Linux nao suportada: $ARCH_RAW" >&2; exit 1 ;;
esac

ASSET="vextn-connect-linux-$ARCH"
if [ "$VERSION" = "latest" ]; then
  BASE_URL="https://github.com/$REPO/releases/latest/download"
else
  BASE_URL="https://github.com/$REPO/releases/download/$VERSION"
fi

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

fetch() {
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL -o "$2" "$1"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "$2" "$1"
  else
    echo "Instale curl ou wget para continuar." >&2
    exit 1
  fi
}

echo "A transferir $ASSET ($VERSION)..."
fetch "$BASE_URL/$ASSET" "$TMP_DIR/$ASSET"
fetch "$BASE_URL/SHA256SUMS.txt" "$TMP_DIR/SHA256SUMS.txt"

EXPECTED="$(awk -v f="$ASSET" '$2 == f || $2 == "*"f { print $1; exit }' "$TMP_DIR/SHA256SUMS.txt")"
if [ -z "$EXPECTED" ]; then
  echo "Checksum para $ASSET nao encontrado em SHA256SUMS.txt" >&2
  exit 1
fi
ACTUAL="$(sha256sum "$TMP_DIR/$ASSET" | awk '{print $1}')"
if [ "$EXPECTED" != "$ACTUAL" ]; then
  echo "Falha de integridade SHA-256! Esperado $EXPECTED, obtido $ACTUAL" >&2
  exit 1
fi
echo "SHA-256 verificado: $ACTUAL"

install -m 0755 "$TMP_DIR/$ASSET" /usr/local/bin/vextn-connect

# Integracao desktop (se existir ambiente grafico / XDG)
install -d /usr/share/applications /usr/share/polkit-1/actions
cat >/usr/share/applications/vextn-connect.desktop <<'EOF'
[Desktop Entry]
Type=Application
Name=vextn Connect
GenericName=Rede Privada vextn
Comment=Ligar, diagnosticar e reparar a ligação privada vextn
Exec=/usr/local/bin/vextn-connect
Icon=network-vpn
Terminal=false
Categories=Network;Utility;
StartupWMClass=vextn-connect
EOF

cat >/usr/share/polkit-1/actions/com.vextn.connect.policy <<'EOF'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE policyconfig PUBLIC
 "-//freedesktop//DTD PolicyKit Policy Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/PolicyKit/1/policyconfig.dtd">
<policyconfig>
  <vendor>SpaceAll · vextn</vendor>
  <vendor_url>https://vextn.com</vendor_url>
  <action id="com.vextn.connect.admin-local">
    <description>Gerir ligação privada vextn</description>
    <message>Autenticação necessária para ativar ou reparar a rede privada vextn.</message>
    <defaults>
      <allow_any>auth_admin</allow_any>
      <allow_inactive>auth_admin</allow_inactive>
      <allow_active>auth_admin_keep</allow_active>
    </defaults>
    <annotate key="org.freedesktop.policykit.exec.path">/usr/local/bin/vextn-connect</annotate>
  </action>
</policyconfig>
EOF

# Motor de rede: instalado e iniciado AQUI, nao na ativacao, para que a ativacao nao fique presa.
echo "A instalar o motor de rede..."
/usr/local/bin/vextn-connect install-engine

if [ -n "$CODE" ]; then
  CODE_FILE="$TMP_DIR/code.tmp"
  umask 077
  printf '%s' "$CODE" >"$CODE_FILE"
  /usr/local/bin/vextn-connect activate --code-file "$CODE_FILE"
elif [ -n "$SERVER" ] && [ -n "$AUTHKEY" ]; then
  ARGS=(activate --server "$SERVER" --authkey "$AUTHKEY")
  [ -n "$ROUTES" ] && ARGS+=(--routes "$ROUTES")
  [ -n "$HOSTNAME_ARG" ] && ARGS+=(--hostname "$HOSTNAME_ARG")
  /usr/local/bin/vextn-connect "${ARGS[@]}"
else
  /usr/local/bin/vextn-connect install-watchdog || true
  echo "vextn-connect instalado em /usr/local/bin/vextn-connect."
  echo "Abra 'vextn Connect' no menu de aplicacoes ou execute: sudo vextn-connect activate --code \"vextn1:...\""
fi
