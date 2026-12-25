#!/usr/bin/env bash
# Constroi pacotes .deb (amd64 / arm64) para Ubuntu/Debian com binario,
# atalho de aplicacao (.desktop), icone Brand Book, politica PolicyKit e
# timer systemd de auto-recuperacao (vextn-watchdog).
set -euo pipefail

VERSION="${1:?uso: build-deb.sh <versao> <arch> <binario> <saida.deb>}"
ARCH="${2:?arch obrigatorio (amd64|arm64)}"
BIN="${3:?caminho do binario obrigatorio}"
OUT="${4:?caminho do .deb de saida obrigatorio}"

PKG_VER="${VERSION#v}"
STAGE="$(mktemp -d)"
trap 'rm -rf "$STAGE"' EXIT

mkdir -p \
  "$STAGE/DEBIAN" \
  "$STAGE/usr/bin" \
  "$STAGE/usr/share/applications" \
  "$STAGE/usr/share/icons/hicolor/256x256/apps" \
  "$STAGE/usr/share/polkit-1/actions"

install -m 0755 "$BIN" "$STAGE/usr/bin/vextn-connect"
install -m 0644 installer/linux/vextn-connect.desktop "$STAGE/usr/share/applications/vextn-connect.desktop"
install -m 0644 winres/vextn.png "$STAGE/usr/share/icons/hicolor/256x256/apps/vextn-connect.png"
install -m 0644 installer/linux/com.vextn.connect.policy "$STAGE/usr/share/polkit-1/actions/com.vextn.connect.policy"

cat >"$STAGE/DEBIAN/control" <<EOF
Package: vextn-connect
Version: ${PKG_VER}
Section: net
Priority: optional
Architecture: ${ARCH}
Maintainer: SpaceAll vextn <ops@vextn.com>
Depends: systemd | policykit-1 | pkexec, curl | wget
Recommends: xdg-utils
Homepage: https://vextn.com
Description: Cliente Linux para a rede privada vextn
 Aplicacao grafica e CLI para ligar, diagnosticar e reparar maquinas Linux
 na rede privada vextn com motor de rede incluido e auto-recuperacao systemd.
EOF

cat >"$STAGE/DEBIAN/postinst" <<'EOF'
#!/bin/sh
set -e
if command -v update-desktop-database >/dev/null 2>&1; then
  update-desktop-database -q /usr/share/applications || true
fi
if command -v gtk-update-icon-cache >/dev/null 2>&1; then
  gtk-update-icon-cache -q -t -f /usr/share/icons/hicolor || true
fi
# Motor de rede: instalado na instalacao (melhor esforco; a ativacao tenta de novo se falhar).
/usr/bin/vextn-connect install-engine >/dev/null 2>&1 || true
if [ -d /run/systemd/system ]; then
  /usr/bin/vextn-connect install-watchdog >/dev/null 2>&1 || true
fi
exit 0
EOF

cat >"$STAGE/DEBIAN/prerm" <<'EOF'
#!/bin/sh
set -e
if [ "$1" = "remove" ] && [ -d /run/systemd/system ]; then
  /usr/bin/vextn-connect uninstall-watchdog >/dev/null 2>&1 || true
fi
exit 0
EOF

chmod 0755 "$STAGE/DEBIAN" "$STAGE/DEBIAN/postinst" "$STAGE/DEBIAN/prerm"
chmod 0644 "$STAGE/DEBIAN/control"
mkdir -p "$(dirname "$OUT")"
dpkg-deb --build --root-owner-group "$STAGE" "$OUT"
