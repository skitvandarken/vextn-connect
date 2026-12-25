#!/bin/bash
# Rollout VEXTN para luanda03 - Bare metal Ubuntu + Xiaomi router lab
# Adaptado do Skill: deploy-do-portal-vextn e vextn-lxd-host-onboarding

set -euo pipefail

# === Configurações ===
POP="luanda03"
BASE_DIR="/opt/vextn"
LOG_DIR="/var/log/vextn"
USER="vextn"

# === Cores para output ===
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m' # No Color

log() {
    echo -e "${GREEN}[$(date '+%Y-%m-%d %H:%M:%S')]${NC} $1"
}

warn() {
    echo -e "${YELLOW}[$(date '+%Y-%m-%d %H:%M:%S')] AVISO:${NC} $1"
}

error() {
    echo -e "${RED}[$(date '+%Y-%m-%d %H:%M:%S')] ERRO:${NC} $1"
}

# === 1. Atualização do sistema ===
log "Atualizando sistema Ubuntu..."
apt-get update && apt-get upgrade -y && \
    apt-get install -y curl gnupg2 ca-certificates lsb-release

# === 2. Instalar dependências LXD ===
log "Instalando dependências LXD..."
apt-get install -y zfsutils-linux

# === 3. Inicializar LXD ===
log "Inicializando LXD para POP $POP..."
lxd init --auto --storage-backend=zfs --network=auto

# === 4. Criar grupo e usuário vextn ===
log "Criando usuário $USER..."
groupadd -f $USER
useradd -m -g $USER -s /bin/bash $USER
usermod -a -G sudo $USER

# === 5. Clonar repositório VEXTN (ou copiar do host principal) ===
log "Clonando/configurando arquivos VEXTN..."
if [ -d "$BASE_DIR" ]; then
    rm -rf $BASE_DIR
fi
git clone https://github.com/spaceall/vextn-deploy.git $BASE_DIR || \
    cp -r /caminho/para/seus/arquivos $BASE_DIR

# === 6. Configurar firewall para router Xiaomi ===
log "Configurando firewall para router Xiaomi..."
# Permitir tráfego VEXTN através do NAT/CGNAT do router
iptables -A INPUT -p udp --dport 51820 -j ACCEPT  # WireGuard
iptables -A FORWARD -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT
iptables -A FORWARD -s 10.64.0.0/14 -d 10.64.0.0/14 -j ACCEPT

# === 7. Inicializar plano de controlo VEXTN ===
log "Inicializando plano de controlo VEXTN para $POP..."
cd $BASE_DIR
bash setup-controle.sh $POP

# === 8. Criar container de teste ===
log "Criando container de teste hs-ctrl-$POP..."
lxc launch ubuntu:22.04 hs-ctrl-$POP -c limits.cpu=2 -c limits.memory=4GB
lxc exec hs-ctrl-$POP -- apt-get update && apt-get install -y vextn-client

# === 9. Validar conectividade ===
log "Validando conectividade entre containers..."
lxc exec hs-ctrl-$POP -- vextn-diag --pop $POP

# === 10. Instruções finais ===
log "=== Rollout concluído para $POP ==="
log "Acesse o portal: https://$POP.ctrl.vextn.com"
log "Siga o fluxo: Diagnóstico → Piloto de 14 dias → Contrato"
warn "Lembre-se: O router Xiaomi pode exigir port forwarding para ports 51820 (WireGuard) e 443 (Caddy)"
error "Se usar CGNAT, verifique as chaves pré-autenticadas no portal antes de iniciar túneis"

exit 0