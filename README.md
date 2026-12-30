<p align="center"><a href="https://corujabackup.com.br"><img src="docs/img/coruja-backup-banner.png" alt="Coruja Backup: backups conferidos, do jeito que você precisa. Arquivos, bancos de dados, MikroTik, nuvem e rede." width="100%"></a></p>

# 🦉 Coruja Backup

Sistema de backup **centralizado**, em Docker, gerenciado por **interface web**. Um **Server** orquestra tudo; **Agentes** leves rodam
nos servidores de destino e se conectam a ele informando só **IP:porta + token**.

> **Versão 0.0.89** · [Changelog](CHANGELOG.md) · [Instalação](docs/INSTALACAO.md) · [Operação](docs/OPERACAO.md) · [Segurança](docs/SEGURANCA.md) · [FAQ](docs/FAQ.md)

## O que faz

| Área | Recursos |
| :--- | :--- |
| **Agentes** | Em contêiner (imagem multi-arquitetura), **no Windows** (10, 11 e Server 2016+: instalador `.exe` com assistente, serviço, cópia de sombra para arquivos abertos e ícone de estado perto do relógio) ou **sem Docker**, em pacote **.deb/.rpm** com serviço systemd, pelo repositório APT/YUM assinado (`apt-get install coruja-agent` / `yum install coruja-agent`, guia em [/instalacao](https://corujabackup.com.br/instalacao)) (Debian, Ubuntu, Mint, Oracle Linux, AlmaLinux, Rocky, CentOS 7 em diante; `amd64` e `arm64`). Token e porta em `/etc/coruja-agent/coruja-agent.conf`; o Server conecta em cada agente pelo IP e pela porta escolhida. Backups com nome `<agente>_<job>_AAAA-MM-DD_HHh-MMm-SSs`. Depois de uma queda de rede, o Server volta a conectar sozinho em segundos; com um token novo, o agente troca a matrícula sozinho. A atualização do pacote espera o backup em andamento terminar. Um agente pode ser **pausado** (máquina em manutenção: sem backups automáticos, sem "perdidos" e sem alarmes) ou ficar sem aviso de offline (máquina desligada de propósito). |
| **Backups** | Pastas/arquivos (`.tar.gz` com exclusões, ou **pasta com os arquivos abertos** na pasta do agente e nos storages de rede, com links físicos nos incrementais), **full + incrementais** (full no dia escolhido, só o que mudou nos outros), **bancos de dados** (MySQL, MariaDB, PostgreSQL, MongoDB e, no agente Windows, SQL Server) e **roteadores MikroTik** (`.rsc` e `.backup` por SSH), sozinhos ou num **job com várias etapas** (cada etapa no seu storage, ou todas no mesmo). Feito para **volumes grandes**: compressão em paralelo e um retrato compacto dos arquivos (1 milhão de arquivos ≈ 450 MB de memória no agente). Um backup em pasta interrompido **continua de onde parou**, aproveitando o que já está no storage. Agenda por cliques com fuso; o **agente agenda sozinho** e roda mesmo com o Server fora do ar. |
| **Storages de rede** | **SFTP**, **FTP/FTPS**, **SMB/CIFS**, **NFS** (cliente embutido, sem montar nada) e **pasta local** (qualquer disco do agente): o agente envia, confere relendo o arquivo e aplica a retenção; opção de **gravar direto no storage**, sem arquivo no agente. Cada storage mostra a **ocupação** (usado, total e livre), medida pelos agentes, com aviso de storage quase cheio. |
| **Confiança** | Cada arquivo é conferido (SHA-256, gzip, estrutura) e há **teste de restauração real** de bancos num servidor descartável (inclusive com views, triggers e rotinas de outros usuários). A retenção só roda depois de verificar. Horários perdidos viram alerta. |
| **Nuvem** | **Amazon S3** e compatíveis (Wasabi, Backblaze B2, Cloudflare R2, MinIO), com envio direto do agente em partes conferidas pelo próprio S3; **Google Drive**, **OneDrive** e **Dropbox**, conectados com um clique (login por popup): o agente envia **direto** (envio retomável), conferência por hash do agente **e** do Server, retenção por quantidade/dias, exclusão definitiva (sem lixeira). |
| **Vários storages** | O mesmo backup em até **3 storages além do principal** (regra 3-2-1: o NAS da empresa e uma nuvem ou um bucket S3, por exemplo), cada um conferido e com a **própria retenção**; num job com várias etapas, cada cópia escolhe as etapas que leva. Cópia com falha vira aviso (com **Reenviar à cópia**) e o arquivo do agente fica guardado até todos o terem; a restauração e o download buscam na cópia quando o principal não tem o arquivo. |
| **Restauração** | Navegação instantânea pelas pastas do backup, mesmo com milhões de arquivos; restaurar itens escolhidos lendo só os blocos necessários (no agente, na nuvem ou no storage), baixar pelo navegador, restaurar bancos por cima do original ou **como cópia com outro nome**, extrair no agente (extração segura) e guia manual por tipo de backup. **Servidor perdido:** outro servidor lê os backups no storage e restaura os arquivos nele (até nos mesmos caminhos do original); bancos em outro servidor de banco, num contêiner novo criado na hora ou só o dump, para baixar. **MikroTik direto no equipamento** (`.backup` ou `.rsc`). Cada restauração fica no Histórico, com barra de andamento e log. |
| **Avisos e relatórios** | **Vários remetentes** de **e-mail (SMTP)** e **bots do Telegram**; cada **destinatário** tem e-mail e/ou Telegram no mesmo cadastro e escolhe por qual remetente recebe. O aviso **de cada execução** é escolhido em cada job (quem recebe falhas, avisos e/ou sucessos, com o PDF da execução e o log anexados); cada máquina tem os seus **responsáveis**, que recebem o aviso de **agente offline** e de que ele **voltou**; e os **resumos consolidados** (diário, semanal ou mensal) chegam a cada destinatário **só com as máquinas de que ele é responsável**, com o detalhe de cada backup, **PDF completo** e os **logs em `.zip`**; o e-mail e o PDF são feitos para o cliente final (o que foi garantido, cada banco de dados, gráficos). No Telegram, mensagens curtas com as falhas em destaque. |
| **Acesso** | Usuários locais com perfis (Administrador, Operador, Somente leitura), **login pelo Active Directory** (perfil por grupo do AD, grupos aninhados) e **login federado OAuth / OpenID Connect** (**AD FS**, **Microsoft Entra ID**, **Google**, **Keycloak** ou outro provedor), com usuário e senha na própria tela de login (ou botão pelo site do provedor) e perfil por grupo, usuário ou domínio. **2FA** por aplicativo ou **por e-mail**, política de sessão e auditoria. |
| **Interface** | Painel, agentes, jobs, histórico (backups e restaurações, com o detalhe preenchido em tempo real e **log ao vivo**), restauração, nuvem, notificações e página **Sistema** (endereço público e retorno do login das nuvens), **white-label** (nome, logo, temas e **pacotes de tema `.zip`** valendo para a interface, os e-mails e o PDF), tudo adaptado ao celular. |
| **Operação** | Métricas Prometheus, CLI de recuperação de acesso, política de 2FA/sessão, imagens endurecidas e multi-arquitetura. |

## Como funciona

```
 ┌────────────┐  gRPC/TLS 1.3 (server → agente)   ┌───────────────────────┐   MySQL   ┌────────┐
 │  Agente    │ ◀──────────────────────────────── │  Server (UI + API)    │ ────────▶ │ mysql  │
 │ (cada host)│   IP:porta do agente + token      │  agenda, orquestra    │           └────────┘
 └─────┬──────┘                                   └──────────┬────────────┘
       │ envio direto (sessão emitida pelo Server)            │ credenciais da nuvem ficam só aqui (cifradas)
       ▼                                                      ▼
   Drive · OneDrive · Dropbox · S3                    e-mail · Telegram · Prometheus
```

- O **Server** guarda configuração, histórico e credenciais (cifradas), expõe só a interface/API (`8080`) e **conecta em cada agente** pelo IP e pela porta cadastrados na interface.
- O **Agente** escuta numa porta (padrão `23847`), só aceita a conexão de quem prova ser o seu Server (certificado fixado no token) e executa apenas o que a política local permitir.
- Tudo é configurado pela interface; as variáveis de ambiente dos compose são mínimas.

## Instalação rápida

```bash
# Server + MySQL (troque COLOQUE_UMA_SENHA_FORTE nos dois lugares do arquivo)
curl -fsSLO https://raw.githubusercontent.com/AprendendoLinux/corujabackup/main/deploy/docker-compose.server.yml
docker compose -f docker-compose.server.yml up -d
# abra http://IP_DO_SERVER:8080 e entre com usuário admin e senha admin (o sistema pede uma senha nova no primeiro login)
# depois: Agentes > Novo agente
```

> **Acesso padrão:** usuário **`admin`**, senha **`admin`**. Ele só existe na primeira subida (banco sem usuários) e, no primeiro login, o sistema **obriga a trocar a senha** antes de liberar qualquer tela. Troque logo após instalar e não deixe a porta 8080 aberta para a internet antes disso.

O guia completo (HTTPS, proxy reverso, firewall, agentes, nuvem) está em [docs/INSTALACAO.md](docs/INSTALACAO.md).

## Documentação

- [Instalação](docs/INSTALACAO.md) — Server, agentes, HTTPS/proxy, primeiros passos e referência de variáveis.
- [Operação](docs/OPERACAO.md) — backup do próprio Server, atualização, recuperação de acesso, remetentes, avisos e resumos, monitoramento, solução de problemas.
- [Segurança](docs/SEGURANCA.md) — modelo de ameaças, o que protege, checklist de endurecimento, Active Directory, login federado (OAuth / OpenID Connect) e 2FA por e-mail.
- [Storages de rede](docs/DESTINOS.md) — SFTP, FTP/FTPS, SMB, NFS, pasta local e S3; gravação direta; cópias em vários storages.
- [MikroTik](docs/MIKROTIK.md) — backup de roteadores RouterOS e como restaurar.
- [Temas](docs/TEMAS.md) — pacotes `.zip` de identidade visual (interface, e-mail e PDF).
- [Arquitetura](docs/ARQUITETURA.md) e [Roadmap](docs/ROADMAP.md) — decisões técnicas e fases.
- [FAQ](docs/FAQ.md) · [Contribuindo](CONTRIBUTING.md) · [Política de segurança](SECURITY.md)

## Desenvolvimento

```bash
cp docker-compose.dev.example.yml docker-compose.dev.yml     # ajuste a senha (arquivo ignorado pelo git)
docker compose -f docker-compose.dev.yml up -d --build        # http://localhost:8081
# testes (Go 1.26 em contêiner; os de integração APAGAM as tabelas do banco indicado: use um banco descartável)
docker run --rm --network SUA_REDE -e CORUJA_TEST_DSN='usuario:senha@tcp(db:3306)/banco_de_teste?parseTime=true&loc=UTC' \
  -v "$PWD":/src -w /src golang:1.26-alpine go test -p 1 ./...
# testes com contêineres reais de bancos (baixa imagens): adicione -e CORUJA_TEST_DOCKER=1 -v /var/run/docker.sock:/var/run/docker.sock
./scripts/gen-proto.sh                                        # regenera internal/pb (só se mudar o .proto)
```

---
Coruja Backup - Versão 0.0.100 - Desenvolvido por [Henrique Fagundes](https://henrique.tec.br) · Licença MIT
