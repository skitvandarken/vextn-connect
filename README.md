# vextn-connect (Windows)

Cliente leve, nativo e resiliente para máquinas Windows ligarem-se à rede privada **vextn** (Headscale multi-tenant), sem exigir conta no portal.

## O que faz
- **Motor oficial por baixo:** instala e gere o serviço Windows oficial do Tailscale/WinTun em modo `--unattended` (arranca antes do login do utilizador), fixando `LoginURL` e `UnattendedMode` no Registo (`HKLM\SOFTWARE\Tailscale IPN`).
- **Ativação em 1 passo:** aceita um **Código de Ativação vextn** (`vextn1:...`) ou um comando `tailscale up --login-server=... --authkey=...` colado diretamente do portal — ou campos individuais.
- **GUI nativa Windows + bandeja do sistema (System Tray):** sem dependências externas (0 DLLs, 0 CGO, binário único). Mostra estado, IP privado, modo de túnel e oferece ações de 1 clique:
  - **Ligar / Desligar**
  - **Diagnosticar (5 testes):** Internet, plano de controlo (`/health`), relay DERP, serviço Windows `Tailscale` e sessão/IP do túnel.
  - **Reparar ligação:** verifica/instala Tailscale, grava políticas de registo, reinicia o serviço `Tailscale`, limpa DNS (`ipconfig /flushdns`) e reaplica a ligação automaticamente.
  - **Reativar máquina:** aplica nova pre-auth key com `--force-reauth --reset` sem abrir terminal.
  - **Copiar relatório:** gera diagnóstico limpo (chaves e segredos ocultados automaticamente) para suporte.
- **Auto-recuperação (Watchdog):** tarefa agendada `vextn-watchdog` a correr como `SYSTEM` a cada 2 minutos com backoff para recuperar túneis parados após hibernação ou troca de rede.
- **Deploy silencioso:** suporta CLI (`activate`, `repair`, `diagnose`, `status`, `watchdog`) e bootstrap PowerShell (`installer/install-silent.ps1`) para GPO/RMM/servidores.

## Compilação local

```bash
make vet
make test
make build-all
```

## Subcomandos CLI

```powershell
# Ativação silenciosa com código vextn1:...
vextn-connect.exe activate --code "vextn1:..."

# Ativação silenciosa com parâmetros explícitos
vextn-connect.exe activate --server "https://acme.ctrl.vextn.com" --authkey "tskey-auth-..." --routes "10.10.0.0/24"

# Estado e diagnóstico em JSON
vextn-connect.exe status --json
vextn-connect.exe diagnose --json

# Reparação 1-passo e gestão do watchdog
vextn-connect.exe repair
vextn-connect.exe install-watchdog
vextn-connect.exe watchdog
```

## Releases & CI/CD
- **CI (`.github/workflows/ci.yml`):** corre `go vet`, `go test` em Linux e Windows, e verifica a compilação de `windows/amd64` e `windows/arm64` em `main` e `production`.
- **Release (`.github/workflows/release.yml`):** ao fazer push na branch **`production`** (ou publicar uma tag `v*.*.*` / *Run workflow*), incorpora ícone + manifest Windows via `go-winres`, compila executáveis `amd64`/`arm64`, gera o instalador Inno Setup (`vextn-connect-setup-amd64.exe`), o pacote `.zip`, e publica tudo automaticamente na secção **Releases** do GitHub com `SHA256SUMS.txt`.
