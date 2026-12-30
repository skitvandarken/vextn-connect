# vextn-connect (Windows & Linux)

Cliente leve, nativo e resiliente para máquinas **Windows** e **Linux** ligarem-se à rede privada **vextn** (Headscale multi-tenant), sem exigir conta no portal.

## O que faz
- **Motor de rede incluído:** o instalador traz o motor (MSI embutido no Windows, instalação offline; pacote oficial no Linux) e instala-o **durante a instalação**, em modo silencioso, sem ecrãs de login/arranque e sem expor a interface própria do motor ao utilizador. A ativação só regista a máquina.
- **Ativação em 1 passo:** aceita um **Código de Ativação vextn** (`vextn1:...`) ou o comando de ativação gerado no portal — ou campos individuais.
- **GUI nativa Windows & Linux (0 CGO, binário único):** mesma identidade visual Brand Book v1.0 e mesma UX em ambos os sistemas (Win32 + System Tray em Windows; janela dedicada em modo app + elevação gráfica PolicyKit/`pkexec` + `.desktop` em Linux):
  - **Ligar / Desligar**
  - **Diagnosticar (5 testes):** Internet, plano de controlo (`/health`), relay DERP, serviço do motor de rede e sessão/IP do túnel.
  - **Reparar ligação:** verifica/instala o motor, reaplica políticas, reinicia o serviço, limpa DNS e reconecta automaticamente.
  - **Reativar máquina:** aplica nova pre-auth key com `--force-reauth --reset` sem abrir terminal.
  - **Copiar relatório:** gera diagnóstico limpo (chaves e segredos ocultados automaticamente) para suporte.
- **Auto-recuperação (Watchdog):** tarefa agendada `vextn-watchdog` como `SYSTEM` (Windows) ou timer systemd `vextn-watchdog.timer` (Linux) a cada 2 minutos com backoff.
- **Deploy silencioso:** suporta CLI (`activate`, `repair`, `diagnose`, `status`, `watchdog`), PowerShell (`installer/install-silent.ps1`), pacotes `.deb` (`amd64`/`arm64`) e script Linux (`installer/install-linux.sh`).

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

# Estado e diagnóstico em JSON (usar o executável de consola; o .exe gráfico não mostra saída no PowerShell)
vextn-connect-cli.exe status --json
vextn-connect-cli.exe diagnose --json
# Alternativa sem o executável de consola:
# & "C:\Program Files\vextn\vextn-connect.exe" status --json | Out-String

# Reparação 1-passo e gestão do watchdog
vextn-connect.exe repair
vextn-connect.exe install-watchdog
vextn-connect.exe watchdog
```

## Releases & CI/CD
- **CI (`.github/workflows/ci.yml`):** corre `go vet`, `go test` em Linux e Windows, e verifica a compilação de `windows/amd64` e `windows/arm64` em `main` e `production`.
- **Release (`.github/workflows/release.yml`):** ao fazer push na branch **`production`** (ou publicar uma tag `v*.*.*` / *Run workflow*), incorpora ícone + manifest Windows via `go-winres`, compila executáveis `amd64`/`arm64`, gera o instalador Inno Setup (`vextn-connect-setup-amd64.exe`), o pacote `.zip`, e publica tudo automaticamente na secção **Releases** do GitHub com `SHA256SUMS.txt`.

## Motor de rede (nota de conformidade)

O motor é o cliente oficial do Tailscale (licença BSD-3). Mantém-se a referência a este componente de terceiros apenas aqui, nas políticas do sistema e nos avisos legais. A GUI e as mensagens usam apenas "motor de rede".

- Versão embutida fixada no `release.yml` (SHA-256 + assinatura Authenticode verificadas no build e na instalação).
- Windows: `msiexec /qn TS_NOLAUNCH=1 TS_WINUI=0 TS_UNATTENDEDMODE=always` + políticas que escondem os menus; `vextn-connect install-engine` remove o atalho de arranque, termina o cliente gráfico e nega a sua execução a utilizadores; o watchdog repõe isto.
- Instalação 100% silenciosa: `vextn-connect-setup-X.Y.Z-amd64.exe /VERYSILENT /SUPPRESSMSGBOXES /NORESTART` ou `install-silent.ps1` (com `-EngineMsi` para offline).
- Para atualizar o motor: alterar `ENGINE_VERSION` e os SHA-256 no `release.yml`.
