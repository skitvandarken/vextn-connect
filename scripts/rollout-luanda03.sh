#!/usr/bin/env bash
# rollout-luanda03.sh - Prepara o luanda03 (Ubuntu bare metal, laboratorio com
# router Xiaomi) como host LXD para os contentores de controlo da VEXTN.
#
# O que faz (tudo idempotente, seguro para repetir):
#   1. Instala o LXD (snap; apt como alternativa) e espera pelo daemon.
#   2. Inicializa o LXD apenas se ainda nao existir storage/perfis.
#   3. Cria o projeto restrito vextn-customers usado pelo portal.
#   4. Ativa o listener HTTPS do LXD em :8443 (sem alterar se ja existir).
#   5. Importa a imagem base debian/12 como alias local.
#   6. Cria, testa e apaga um contentor de teste no projeto restrito.
#   7. (Opcional) Confia o certificado do portal: PORTAL_CERT=/caminho/portal-vextn.crt
#
# O que NAO faz (de proposito):
#   - nao mexe em interfaces, bridges, rotas nem iptables do host;
#   - nao mexe no router Xiaomi (NAT/port-forward configura-se na consola do router);
#   - nao instala contentores de clientes: isso e feito pelo portal.
#
# Uso:
#   sudo bash rollout-luanda03.sh
#   sudo STORAGE_BACKEND=zfs STORAGE_DEVICE=/dev/sdX bash rollout-luanda03.sh
#   sudo PORTAL_CERT=/home/vextn/portal-vextn.crt bash rollout-luanda03.sh
#
# Variaveis opcionais:
#   STORAGE_BACKEND  dir (omissao) | zfs | lvm | btrfs
#   STORAGE_DEVICE   disco vazio dedicado ao LXD (so com zfs/lvm); e APAGADO
#   STORAGE_LOOP     tamanho em GiB do loop ZFS quando nao ha STORAGE_DEVICE (omissao 15)
#   PORTAL_CERT      certificado publico .crt do portal a confiar neste host
#   PROJECT          projeto LXD restrito (omissao vextn-customers)
#   IMAGE_ALIAS      alias local da imagem base (omissao debian/12)
#   IMAGE_SOURCE     origem da imagem (omissao images:debian/12)

set -Eeuo pipefail

POP="${POP:-luanda03}"
PROJECT="${PROJECT:-vextn-customers}"
IMAGE_ALIAS="${IMAGE_ALIAS:-debian/12}"
IMAGE_SOURCE="${IMAGE_SOURCE:-images:debian/12}"
SMOKE_NAME="vextn-smoke"
STORAGE_BACKEND="${STORAGE_BACKEND:-dir}"
STORAGE_DEVICE="${STORAGE_DEVICE:-}"
STORAGE_LOOP="${STORAGE_LOOP:-15}"
PORTAL_CERT="${PORTAL_CERT:-}"
LOG_DIR="/var/log/vextn"
LOG_FILE="$LOG_DIR/rollout-$POP.log"

export PATH="$PATH:/snap/bin"
export DEBIAN_FRONTEND=noninteractive

RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m'

log()  { echo -e "${GREEN}[$(date '+%Y-%m-%d %H:%M:%S')]${NC} $*"; }
warn() { echo -e "${YELLOW}[$(date '+%Y-%m-%d %H:%M:%S')] AVISO:${NC} $*"; }
die()  { echo -e "${RED}[$(date '+%Y-%m-%d %H:%M:%S')] ERRO:${NC} $*" >&2; exit 1; }

if [[ "${EUID}" -ne 0 ]]; then
    echo "Execute com sudo: sudo bash $0" >&2
    exit 1
fi

mkdir -p "$LOG_DIR"
touch "$LOG_FILE"
exec > >(tee -a "$LOG_FILE") 2>&1

SMOKE_CREATED=0
cleanup() {
    if [[ "$SMOKE_CREATED" -eq 1 ]]; then
        lxc delete --force "$SMOKE_NAME" --project "$PROJECT" >/dev/null 2>&1 \
            || warn "Nao consegui remover o contentor de teste '$SMOKE_NAME'; remova-o a mao."
    fi
}
trap cleanup EXIT
trap 'echo -e "${RED}[$(date "+%Y-%m-%d %H:%M:%S")] ERRO:${NC} falhou na linha $LINENO: $BASH_COMMAND" >&2' ERR

# === 0. Preflight ===
if [[ -r /etc/os-release ]]; then
    # shellcheck disable=SC1091
    . /etc/os-release
    log "Sistema: ${PRETTY_NAME:-desconhecido}"
    if [[ "${ID:-}" != "ubuntu" && "${ID_LIKE:-}" != *debian* ]]; then
        warn "Script testado em Ubuntu; a continuar mesmo assim."
    fi
fi

# === 1. Dependencias basicas ===
log "A atualizar indices de pacotes e a instalar pre-requisitos..."
apt-get update -qq
apt-get install -y -qq --no-install-recommends ca-certificates curl openssl

if [[ "$STORAGE_BACKEND" == "zfs" ]] && ! command -v zfs >/dev/null 2>&1; then
    log "A instalar utilitarios ZFS..."
    apt-get install -y -qq --no-install-recommends zfsutils-linux
fi

# === 2. Instalar LXD se faltar ===
if ! command -v lxc >/dev/null 2>&1; then
    log "LXD nao encontrado; a instalar..."
    if command -v snap >/dev/null 2>&1; then
        snap wait system seed.loaded 2>/dev/null || true
        snap install lxd
    else
        apt-get install -y -qq --no-install-recommends lxd
    fi
fi
lxd waitready --timeout 180

# === 3. Inicializar LXD (so se ainda nao tiver sido inicializado) ===
storage_list="$(lxc storage list --format csv 2>/dev/null || true)"
profile_list="$(lxc profile list --format csv 2>/dev/null || true)"
if [[ -n "$storage_list" && -n "$profile_list" ]]; then
    log "LXD ja inicializado; nao altero storage, perfis nem rede."
else
    init_args=(--auto --storage-backend="$STORAGE_BACKEND")
    case "$STORAGE_BACKEND" in
        zfs|lvm)
            if [[ -n "$STORAGE_DEVICE" ]]; then
                [[ -b "$STORAGE_DEVICE" ]] || die "STORAGE_DEVICE=$STORAGE_DEVICE nao e um dispositivo de bloco."
                if blkid "$STORAGE_DEVICE" >/dev/null 2>&1; then
                    die "STORAGE_DEVICE=$STORAGE_DEVICE ja contem dados ou sistema de ficheiros. Escolha um disco vazio ou limpe-o manualmente."
                fi
                init_args+=(--storage-create-device="$STORAGE_DEVICE")
            elif [[ "$STORAGE_BACKEND" == "zfs" ]]; then
                init_args+=(--storage-create-loop="$STORAGE_LOOP")
            fi
            ;;
        dir|btrfs)
            ;;
        *)
            die "STORAGE_BACKEND invalido: '$STORAGE_BACKEND' (use dir, zfs, lvm ou btrfs)."
            ;;
    esac
    log "A inicializar LXD (storage: $STORAGE_BACKEND)..."
    lxd init "${init_args[@]}"
fi

# === 4. Projeto restrito do portal ===
if lxc project show "$PROJECT" >/dev/null 2>&1; then
    log "Projeto LXD '$PROJECT' ja existe."
    if [[ "$(lxc project get "$PROJECT" restricted 2>/dev/null || true)" != "true" ]]; then
        warn "O projeto '$PROJECT' existe mas nao esta restrito; corrija-o antes de o usar com o portal."
    fi
else
    log "A criar projeto LXD restrito '$PROJECT'..."
    lxc project create "$PROJECT" -c features.images=false -c restricted=true
fi

# === 5. Listener HTTPS do LXD (sem alterar listeners existentes) ===
current_https="$(lxc config get core.https_address 2>/dev/null || true)"
case "$current_https" in
    "")
        log "A ativar HTTPS do LXD em :8443..."
        lxc config set core.https_address :8443
        current_https=":8443"
        ;;
    ":8443"|"0.0.0.0:8443"|"[::]:8443")
        log "HTTPS do LXD ja ativo em $current_https."
        ;;
    *)
        warn "core.https_address ja esta '$current_https'; mantenho esse valor e nao altero o listener."
        ;;
esac

# === 6. Imagem base local ===
if lxc image info "$IMAGE_ALIAS" >/dev/null 2>&1; then
    log "Imagem base '$IMAGE_ALIAS' ja existe localmente."
else
    remotes="$(lxc remote list --format csv 2>/dev/null || true)"
    if ! grep -q '^images,' <<<"$remotes"; then
        log "A adicionar remote publico 'images'..."
        lxc remote add images https://images.linuxcontainers.org --protocol=simplestreams --public --accept-certificate
    fi
    log "A importar $IMAGE_SOURCE como alias local '$IMAGE_ALIAS' (pode demorar alguns minutos)..."
    lxc image copy "$IMAGE_SOURCE" local: --alias "$IMAGE_ALIAS" --auto-update
fi

# === 7. Contentor de teste no projeto restrito ===
if lxc info "$SMOKE_NAME" --project "$PROJECT" >/dev/null 2>&1; then
    warn "Contentor de teste '$SMOKE_NAME' ja existe; a remove-lo antes do teste."
    lxc delete --force "$SMOKE_NAME" --project "$PROJECT"
fi
log "A criar contentor de teste '$SMOKE_NAME' no projeto '$PROJECT'..."
SMOKE_CREATED=1
lxc launch "$IMAGE_ALIAS" "$SMOKE_NAME" --project "$PROJECT" \
    -c limits.cpu=1 -c limits.memory=512MiB

smoke_ok=0
for _ in $(seq 1 30); do
    if [[ "$(lxc exec "$SMOKE_NAME" --project "$PROJECT" -- echo ok 2>/dev/null | tr -d '\r')" == "ok" ]]; then
        smoke_ok=1
        break
    fi
    sleep 2
done
[[ "$smoke_ok" -eq 1 ]] || die "O contentor de teste nao executou comandos dentro do prazo."

log "A remover contentor de teste '$SMOKE_NAME'..."
lxc delete --force "$SMOKE_NAME" --project "$PROJECT"
SMOKE_CREATED=0

# === 8. Certificado do portal (opcional) ===
if [[ -n "$PORTAL_CERT" ]]; then
    log "A validar certificado do portal..."
    [[ -r "$PORTAL_CERT" ]] || die "PORTAL_CERT nao e legivel: $PORTAL_CERT"
    openssl x509 -in "$PORTAL_CERT" -noout >/dev/null 2>&1 \
        || die "PORTAL_CERT nao e um certificado X.509 valido: $PORTAL_CERT"
    abs_cert="$(realpath "$PORTAL_CERT")"
    rc=0
    out="$(lxc config trust add --force-local "$abs_cert" --name portal-vextn --restricted --projects "$PROJECT" 2>&1)" || rc=$?
    if [[ "$rc" -eq 0 ]]; then
        log "Certificado do portal confiado (restrito ao projeto '$PROJECT')."
    elif grep -qi "already" <<<"$out"; then
        log "Certificado do portal ja estava confiado."
    else
        die "Falha ao confiar o certificado do portal: $out"
    fi
else
    log "PORTAL_CERT nao definido; certificado do portal nao foi adicionado (opcional)."
fi

# === 9. Resumo e proximos passos ===
log "=== Rollout de $POP concluido ==="
log "Projeto LXD: $PROJECT (restrito) | HTTPS LXD: $current_https | Imagem: $IMAGE_ALIAS"
warn "Router Xiaomi (laboratorio): o host esta atras de NAT. Para o host navegar/instalar contentores nao e preciso configurar nada no router."
warn "So se o portal tiver de chegar ao LXD deste host: no router, crie uma reserva DHCP para o host e um port-forward TCP 8443 -> <IP-LAN-do-host>:8443."
warn "Se o WAN do Xiaomi estiver em CGNAT, o port-forward nao sera alcancavel da internet; nesse caso use tunel/VPN ou um PoP com IP publico."
warn "Nunca ative DMZ nem exponha a 8443 a 0.0.0.0/0; limite o acesso ao IP publico fixo do portal."
log "No portal: usar PORTAL_LXD_IMAGE=$IMAGE_ALIAS neste PoP (e, se aplicavel, confiar o certificado do portal com PORTAL_CERT=...)."
log "Nao e preciso abrir a 51820 no host: o trafego WireGuard dos clientes e peer-to-peer; o controlo Headscale e servido por HTTPS via portal/Caddy."
