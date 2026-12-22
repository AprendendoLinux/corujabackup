# Instalação

## Requisitos
- Docker 24+ com Compose v2 no servidor do **Server**. Nos **agentes**, Docker (imagem), o pacote `.deb`/`.rpm`, sem Docker (veja [Agente sem Docker](#agente-sem-docker-pacote-deb-ou-rpm)), ou o **instalador para Windows** (veja [Agente no Windows](#agente-no-windows)).
- O Server precisa de um MySQL 8.x (o compose já traz um). O **Server precisa alcançar cada agente** na porta dele (padrão `23847`).
- Arquiteturas: `amd64` e `arm64`.

## 1. Server

```bash
curl -fsSLO https://raw.githubusercontent.com/AprendendoLinux/corujabackup/main/deploy/docker-compose.server.yml
# edite o arquivo: troque COLOQUE_UMA_SENHA_FORTE (nos dois lugares)
docker compose -f docker-compose.server.yml up -d
```

O compose usa a rede Docker externa `echelon`; crie-a (`docker network create echelon`) ou troque o nome no arquivo.

Os dados ficam em **pastas do servidor**, não em volumes do Docker: `/srv/coruja-server/mysql` (banco) e `/srv/coruja-server/data` (certificado do canal dos agentes e chave de criptografia; faça backup dela). As pastas são criadas na primeira subida; o serviço `permissoes` do compose acerta o dono da pasta do Server (usuário `10001`) e termina.

> **Atualizando uma instalação anterior à 0.0.31** (que usava os volumes `db-data` e `server-data`)? Copie os dados para as pastas antes de subir o compose novo, com tudo parado:
> ```bash
> docker compose -f docker-compose.server.yml down               # ainda com o compose ANTIGO
> docker volume ls | grep -E 'db-data|server-data'               # ex.: coruja_db-data e coruja_server-data
> sudo mkdir -p /srv/coruja-server/mysql /srv/coruja-server/data
> docker run --rm -v coruja_db-data:/de -v /srv/coruja-server/mysql:/para alpine cp -a /de/. /para/
> docker run --rm -v coruja_server-data:/de -v /srv/coruja-server/data:/para alpine cp -a /de/. /para/
> ```
> Depois suba o compose **novo** e confira (login, agentes online). Só então apague os volumes antigos. Sem a pasta `/data` antiga, os agentes não reconhecem o Server e os tokens de nuvem não abrem.

### Primeiro acesso: `admin` / `admin`
1. Abra `http://IP_DO_SERVER:8080` e entre com o usuário **`admin`** e a senha **`admin`**.
2. O sistema pede **uma senha nova** (mínimo de 10 caracteres, diferente da atual) antes de liberar qualquer tela. Até a troca, a API recusa
   todo o resto. A senha padrão deixa de valer na hora.
3. Em **Minha conta**, ajuste o nome, ative o **2FA** e, em **Segurança**, considere exigi-lo dos administradores. Crie usuários nominais
   para as outras pessoas em **Usuários**.

> **Faça o primeiro acesso logo após subir o Server**, de preferência antes de liberar a porta `8080` na rede: enquanto a senha padrão não é
> trocada, qualquer um que alcance a interface pode entrar como `admin`. O usuário padrão só é criado quando o banco não tem nenhum usuário
> (a primeira subida); numa instalação existente, nada muda. Perdeu a senha? `docker exec -it corujabackup-server coruja-server admin reset-password -user admin` (veja docs/OPERACAO.md).

### Portas
| Porta | Para quê | Quem deve alcançar |
| :--- | :--- | :--- |
| `8080` | Interface web e API | Administradores (de preferência atrás de HTTPS) |
| `23847` (na máquina de cada **agente**) | Canal gRPC/TLS: o Server conecta no agente | Só o IP do Server |

### HTTPS
Escolha **uma** opção:

**A) Proxy reverso (recomendado).** Aponte o proxy para `corujabackup-server:8080` e defina `CORUJA_TRUST_PROXY: "true"` no Server (ativa HSTS e cookie `Secure`).
O proxy precisa **acrescentar** o IP do cliente a `X-Forwarded-For` e enviar `X-Forwarded-Proto: https`. Exemplo (nginx):

```nginx
location / {
    proxy_pass http://corujabackup-server:8080;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_buffering off;              # necessário para o log ao vivo (SSE)
    proxy_read_timeout 1h;
}
```
O canal dos agentes não passa pelo proxy HTTP: o Server conecta direto em cada agente, com TLS próprio fixado por impressão digital.

**B) HTTPS direto no Server.** Monte um certificado e uma chave PEM e defina `CORUJA_TLS_CERT` e `CORUJA_TLS_KEY`.

### Banco em outro servidor
Defina `CORUJA_DB_HOST`, `CORUJA_DB_NAME`, `CORUJA_DB_USER`, `CORUJA_DB_PASSWORD` e, se não estiver na mesma rede Docker, `CORUJA_DB_TLS=true` (ou `skip-verify`).

### Agente da própria máquina do Server
O compose do Server já traz o serviço **`agent`**: o agente da máquina do Server, para ela fazer backup **dela mesma**.
- Ele se **matricula sozinho**: na subida, o Server cria o agente `coruja-server` (nome em `CORUJA_LOCAL_AGENT_NAME`) e grava um token de
  uso único em `/srv/coruja-server/matricula`, pasta que só os dois contêineres montam. O agente lê o token, o Server conecta nele pela
  rede interna do Docker (o agente **não publica porta**) e o arquivo é apagado assim que a matrícula termina. Em segundos ele aparece
  **online** em Agentes, sem nada para copiar e colar.
  Se o Server reiniciar antes de a matrícula terminar, ele grava um token novo na mesma pasta e o agente passa a usá-lo sozinho,
  sem precisar ser reiniciado (desde a 0.0.35).
- **O que vale salvar dele:** a pasta `/srv/coruja-server/data` (certificado e chave de criptografia, essenciais para restaurar o Server) e
  o **banco**, com um job de banco de dados em modo **rede**: servidor `corujabackup-db`, porta 3306, usuário `corujabackup` com a senha
  do compose e **ignorar verificação do certificado** ligado (o MySQL sobe com certificado autoassinado). Copiar a pasta do MySQL
  com o banco rodando não é um backup confiável: use o job de banco. Envie os dois para um storage **fora** desta máquina.
- **Não quer o agente local?** Remova o serviço `agent` e a variável `CORUJA_LOCAL_AGENT` do Server.
- **Excluiu o agente `coruja-server` na interface?** A próxima subida do Server gera outro token. Para o agente aceitar, apague também a
  pasta `/srv/coruja-server/agente` (a credencial antiga) e recrie o contêiner do agente.

- **Matricular um agente de novo:** veja [Matricular o agente de novo](#matricular-o-agente-de-novo), no fim deste guia.

## 2. Agente
Na interface: **Agentes > Novo agente** pede o nome, o **IP e a porta** da máquina do agente e gera a stack pronta (com o token de uso único). Depois que o agente sobe, o Server conecta nele sozinho. Em resumo:

```bash
docker run -d --name corujabackup-agent --restart always -p 23847:23847 \
  -e CORUJA_TOKEN=cb1.... -e CORUJA_HOST_ROOT=/host \
  -v /srv/coruja-agente:/var/lib/coruja-agent -v /:/host:ro -v /:/host-rw -v /srv/coruja-backups:/backups \
  ghcr.io/aprendendolinux/corujabackup-agent:latest
```

- `/srv/coruja-agente` guarda a credencial do agente, a agenda local e a fila de resultados (o agente a deixa fora dos backups). Numa instalação anterior à 0.0.31, com o volume `coruja-agent-data` (ou `<projeto>_agent-data`), copie o conteúdo dele para a pasta antes de trocar: `docker run --rm -v coruja-agent-data:/de -v /srv/coruja-agente:/para alpine cp -a /de/. /para/`. Sem isso, o agente precisa ser matriculado de novo.
- `/host` (somente leitura) é o que o agente pode salvar: por padrão, o `/` inteiro. Os caminhos dos jobs são os do **servidor** (ex.: `/etc`).
- `/host-rw` permite escolher no painel a **pasta do backup local** em qualquer disco do servidor, vendo o espaço livre. Ele dá ao agente permissão de gravação no servidor (veja [Segurança](SEGURANCA.md)). `/backups` é a pasta padrão do agente.
- **Docker socket** (`-v /var/run/docker.sock:/var/run/docker.sock`): **obrigatório no contêiner** desde a 0.0.33; sem ele o agente da imagem não sobe (no pacote `.deb`/`.rpm` ele é opcional). Permite o dump dentro dos contêineres de banco e o teste de restauração em contêineres descartáveis. Dá ao agente controle total do Docker do servidor: restrinja com `CORUJA_ALLOWED_CONTAINERS`.
- **Restrinja o agente** (recomendado): `CORUJA_ALLOWED_PATHS=/etc,/srv,/home` e `CORUJA_ALLOWED_CONTAINERS=db-*,mongo`.
- **Firewall:** libere a porta publicada (`23847` no exemplo) no firewall da máquina (e no redirecionamento de portas, se houver). A conexão é protegida pela matrícula e pela criptografia (TLS 1.3 com o certificado do Server fixado no token).
- O arquivo `deploy/docker-compose.agent.yml` traz tudo isso, com `cap_drop: ALL` e só as capacidades necessárias.

### Agente sem Docker (pacote .deb ou .rpm)
Para máquinas sem Docker (0.0.36+). O mesmo agente, como serviço do systemd (`coruja-agent`). Em **Agentes > Novo agente**, escolha **pacote .deb** ou **pacote .rpm**: o painel mostra os comandos com o token. Em resumo:

```bash
# Debian, Ubuntu, Mint e derivados: repositório APT assinado
curl -fsSL https://aprendendolinux.github.io/corujabackup/coruja-backup.gpg | sudo tee /usr/share/keyrings/coruja-backup.gpg >/dev/null
echo "deb [signed-by=/usr/share/keyrings/coruja-backup.gpg] https://aprendendolinux.github.io/corujabackup/apt stable main" | sudo tee /etc/apt/sources.list.d/coruja-backup.list >/dev/null
sudo apt-get update && sudo apt-get install -y coruja-agent

# Oracle Linux, AlmaLinux, Rocky, CentOS, RHEL e derivados: repositório YUM assinado
sudo curl -fsSLo /etc/yum.repos.d/coruja-backup.repo https://aprendendolinux.github.io/corujabackup/coruja-backup.repo
sudo yum install -y coruja-agent

# nos dois: o token gerado no painel e a porta vão para /etc/coruja-agent/coruja-agent.conf
sudo sed -i -e 's|^TOKEN=.*|TOKEN=cb1....|' -e 's|^PORTA=.*|PORTA=23847|' /etc/coruja-agent/coruja-agent.conf
sudo systemctl restart coruja-agent
```

- **Repositório** (0.0.37): `https://aprendendolinux.github.io/corujabackup/`, no GitHub Pages, com as 3 versões mais novas, para `amd64`/`arm64` (`x86_64`/`aarch64`). O `Release` do APT e o `repomd.xml` do YUM são assinados, e os `.rpm` também (chave RSA 4096; impressão digital na página do repositório). Atualizar: `sudo apt-get update && sudo apt-get upgrade` / `sudo yum update coruja-agent`. Ele é montado e publicado pelo workflow **Repositório** depois de cada release (`scripts/build-repo.sh`).
- **Sem o repositório**, dá para instalar o pacote direto da release: `curl -fLo /tmp/coruja-agent.deb https://github.com/AprendendoLinux/corujabackup/releases/latest/download/coruja-agent_$(dpkg --print-architecture).deb && sudo apt-get install -y /tmp/coruja-agent.deb`, ou `sudo yum install -y https://github.com/AprendendoLinux/corujabackup/releases/latest/download/coruja-agent.$(uname -m).rpm`.

- **Distribuições testadas:** instalação, subida do agente e remoção em Debian 10, 11, 12 e 13; Ubuntu 18.04, 20.04, 22.04 e 24.04; Linux Mint 22; CentOS 7; Oracle Linux 7, 8 e 9; Rocky Linux 8 e 9; AlmaLinux 8, 9 e 10. O ciclo completo com systemd (matrícula, backup full e incremental, restauração, banco pela rede, atualização do pacote) foi testado em AlmaLinux 9 e Debian 12. Precisa do **systemd** e de kernel **3.2+** (o CentOS/RHEL 6 e mais antigos ficam de fora). `amd64` e `arm64`. O binário é estático: o pacote não instala dependências.
- **Firewall** (0.0.91): na instalação, o pacote **libera a porta** do agente (a do `PORTA`, padrão `23847`) no **firewalld** ou no **ufw**, se um deles estiver ativo, para qualquer origem. Com outro firewall (ou um redirecionamento de portas no caminho), libere-a nele. Mudou a porta depois? firewalld: `sudo firewall-cmd --permanent --add-port=PORTA/tcp && sudo firewall-cmd --reload`; ufw: `sudo ufw allow PORTA/tcp`. Para restringir a quem pode conectar, troque por uma regra só para o IP de saída do Server.
- **Configuração:** `/etc/coruja-agent/coruja-agent.conf`, no formato `CHAVE=valor`: `TOKEN` (o token de matrícula gerado no painel) e `PORTA` (onde o agente espera o Server; padrão `23847`, a mesma cadastrada no painel), mais as opções avançadas com os nomes da tabela abaixo (pastas e restrições). Depois de editar: `sudo systemctl restart coruja-agent`. Enquanto o agente não está matriculado, ele relê o arquivo e usa o token assim que ele aparecer. O arquivo é só do root (`600`); uma variável definida no ambiente vale mais que o arquivo. Log: `sudo journalctl -u coruja-agent -f`.
- **Pastas:** credencial e fila em `/var/lib/coruja-agent`; backups locais em `/var/backups/coruja-agent` (ou na pasta escolhida no job). O agente roda como **root** e enxerga a máquina inteira (como o `/host` da imagem).
- **Bancos:** sem Docker, bancos **em contêiner** e o **teste de restauração real** ficam indisponíveis (use o modo **rede** e a conferência estrutural). O modo rede usa os clientes instalados na máquina: `mysqldump`/`mariadb-dump` (pacote `mariadb-client`, `default-mysql-client` ou `mysql`), `pg_dump` (`postgresql-client`) e `mongodump` (`mongodb-database-tools`). Sem o cliente, a execução diz qual instalar. Com o Docker instalado na máquina, o agente o usa normalmente.
- **SELinux** (RHEL e derivados): o serviço roda sem confinamento próprio (`unconfined_service_t`, o padrão dos serviços instalados por pacote), então não deve precisar de ajustes; ainda não foi testado numa máquina com SELinux em `enforcing`.
- **Atualizar:** pelo gerenciador de pacotes (com o repositório: `sudo apt-get update && sudo apt-get install --only-upgrade -y coruja-agent` ou `sudo yum clean expire-cache && sudo yum update -y coruja-agent`) ou rodando de novo a instalação do pacote. O `.repo` publicado renova a lista de pacotes a cada 5 minutos; um baixado antes de 3/12/2026 usa o cache padrão do `yum` (de 6 a 48 horas), então baixe-o de novo uma vez com o `curl` acima. o serviço reinicia na versão nova e continua matriculado. **Remover:** `sudo apt remove coruja-agent` / `sudo yum remove coruja-agent`. Os backups **nunca** são apagados; `sudo apt purge coruja-agent` apaga também a configuração e a credencial (o agente precisa ser matriculado de novo).
- **Gerar os pacotes** a partir do código: `scripts/build-packages.sh 0.0.36` (em contêineres; saem em `dist/`).

### Agente no Windows
Para computadores e servidores Windows (0.0.91): **Windows 10, 11 e Windows Server 2016 ou mais novo**, 64 bits. Em **Agentes > Novo agente**, escolha **Windows**: o painel mostra o link do instalador e o token.

1. Baixe o instalador `coruja-agent-setup.exe` (link fixo da versão mais nova: `https://github.com/AprendendoLinux/corujabackup/releases/latest/download/coruja-agent-setup.exe`) e abra como administrador. Ele ainda não é assinado digitalmente: se o Windows avisar que o aplicativo não é reconhecido, clique em **Mais informações › Executar assim mesmo**.
2. No assistente: boas-vindas, licença, **token de matrícula** e **porta** (a mesma cadastrada no painel; padrão `23847`), **Firewall do Windows** (a caixa já vem marcada e cria a regra "Coruja Backup - Agente" liberando a porta para qualquer origem), pasta de instalação e pronto.
3. O agente já fica rodando como o serviço **Coruja Backup - Agente** (`CorujaBackupAgente`, Sistema Local, início automático; se cair, o Windows o sobe de novo). O Server conecta sozinho.

Instalar sem perguntas (PowerShell como administrador, para várias máquinas):

```powershell
Invoke-WebRequest https://github.com/AprendendoLinux/corujabackup/releases/latest/download/coruja-agent-setup.exe -OutFile $env:TEMP\coruja-agent-setup.exe
& $env:TEMP\coruja-agent-setup.exe /VERYSILENT /SUPPRESSMSGBOXES /TOKEN=cb1.... /PORTA=23847
```

`/SEMFIREWALL` não cria a regra do firewall. Numa atualização, basta `/VERYSILENT` (token, porta e matrícula ficam).

- **O que ele salva:** pastas e arquivos de qualquer unidade (`C:`, `D:`...), bancos de dados instalados na máquina (0.0.92: **SQL Server**, MySQL, MariaDB, PostgreSQL e MongoDB) e roteadores MikroTik da rede. Veja [Bancos de dados no Windows](#bancos-de-dados-no-windows-0092).
- **Arquivos abertos:** no início de cada backup de pastas, o agente cria uma **cópia de sombra (VSS)** de cada unidade das origens e lê tudo dela, como estava naquele instante. Assim entram inteiros arquivos em uso (o `.pst` do Outlook, planilhas abertas, bancos de aplicativos). No fim, a cópia é apagada (e, se o agente cair no meio, ele a apaga quando voltar). Sem a cópia de sombra (serviço VSS desativado, unidade FAT/exFAT, sem espaço para ela), o backup segue lendo direto do disco, com aviso no log: um arquivo travado fica de fora, com o motivo. `CORUJA_VSS=0` na configuração desliga a cópia de sombra.
- **Caminhos:** no painel, os caminhos aparecem como no Windows (`C:\Users\ana`); a raiz da árvore são as unidades. Os padrões de exclusão aceitam `C:\Users\*\AppData\Local\Temp\` e `*.tmp`, sem diferenciar maiúsculas de minúsculas, como o próprio Windows. Ficam de fora sozinhos: `pagefile.sys`, `hiberfil.sys`, `swapfile.sys`, `System Volume Information`, `$Recycle.Bin` e os atalhos de pasta (junções) e arquivos só na nuvem (OneDrive "sob demanda"). Dentro do backup, `C:\Users\ana` fica como `C/Users/ana`.
- **Pasta do backup local:** qualquer pasta de qualquer unidade, menos `C:\Windows` e `C:\Program Files`. Restaurar no local original continua valendo para elas.
- **Incremental:** igual ao Linux; o arquivo é identificado pelo tamanho, pela data de modificação e pela data de criação (o Windows não tem inode).
- **Pastas:** o programa fica em `C:\Program Files\Coruja Backup\Agente`; a configuração (`coruja-agent.conf`, com `TOKEN` e `PORTA`, no mesmo formato do pacote Linux), a credencial, os backups locais e o log (`logs\coruja-agent.log`, até 10 MiB, com uma cópia anterior) ficam em `C:\ProgramData\Coruja Backup\Agente`, que só o Sistema e os Administradores abrem.
- **Ícone perto do relógio:** a coruja na bandeja do Windows mostra o estado do agente: **verde** (conectado ao Server), **azul** (backup ou restauração em andamento), **amarelo** (rodando, esperando o Server) e **vermelho** (parado). O menu abre o log e a pasta do agente e reinicia o serviço (pedindo a confirmação de administrador). Ele abre no login de cada usuário e volta sozinho depois de uma atualização; fechar o ícone não para o agente.
- **Comandos** (PowerShell como administrador, em `C:\Program Files\Coruja Backup\Agente`): `.\coruja-agent.exe servico iniciar|parar|reiniciar`, `.\coruja-agent.exe configurar <token> [porta]` (grava o token novo; não precisa reiniciar) e `.\coruja-agent.exe firewall liberar <porta> [origens]` (com origens, só elas entram: IPs ou redes separados por vírgula).
- **Atualizar:** rode o instalador novo por cima (ou `/VERYSILENT`). Com backup ou restauração em andamento, ele espera terminar antes de trocar o agente.
- **Remover:** em **Configurações › Aplicativos** (ou Painel de Controle), **Coruja Backup - Agente**. O serviço, a regra do firewall e o ícone saem; o desinstalador pergunta se apaga também a configuração, a matrícula, o log e os backups locais (sem perguntar, como no `/VERYSILENT`, eles ficam).
- **Restaurar de Linux para Windows (e o contrário):** escolha uma pasta do agente de destino; o local original só vale entre máquinas do mesmo sistema.

### Bancos de dados no Windows (0.0.92)

Com o agente Windows na 0.0.92 ou mais novo, os jobs de banco (e as etapas de banco de um job com várias etapas) funcionam na própria máquina, sem Docker.

**SQL Server** (2012 a 2025; Express, Standard, Enterprise ou Developer). No job, escolha o tipo **SQL Server** e informe:

- **Instância:** só o nome, como em `.\SQLEXPRESS` → `SQLEXPRESS`. Vazio = a instância padrão (`MSSQLSERVER`). O **Testar conexão** lista as instâncias da máquina. Uma instância de outra máquina não vale: o `.bak` é gravado pelo serviço do SQL Server no disco dele, e o agente precisa estar na mesma máquina.
- **Porta TCP (opcional):** vazio = memória compartilhada, sem rede e sem certificado (recomendado). Com a porta, o agente conecta por `127.0.0.1` com criptografia e aceita o certificado autoassinado do SQL Server.
- **Usuário e senha:** vazios = **login do Windows** com a conta do agente (Sistema Local, que o SQL Server chama de `AUTORIDADE NT\SISTEMA` no Windows em português e `NT AUTHORITY\SYSTEM` em inglês). Ou um **login SQL**, como o `sa`, com a autenticação mista ligada na instância.

O login precisa ser **sysadmin**, ou ter **db_backupoperator** em cada banco salvo e **dbcreator** para o teste de restauração e as restaurações. Para o login do Windows do agente, como administrador, no SQL Server Management Studio ou no `sqlcmd -S .\SQLEXPRESS -E`:

```sql
IF SUSER_ID(N'AUTORIDADE NT\SISTEMA') IS NULL CREATE LOGIN [AUTORIDADE NT\SISTEMA] FROM WINDOWS;
ALTER SERVER ROLE sysadmin ADD MEMBER [AUTORIDADE NT\SISTEMA];
```

(Num Windows em inglês, troque por `NT AUTHORITY\SYSTEM`. O Testar conexão mostra o nome certo quando falta a permissão.)

O backup é o nativo (`BACKUP DATABASE ... WITH COPY_ONLY, CHECKSUM`): não interfere em planos de manutenção nem na sequência de backups de log da instância. O teste de restauração real restaura cada banco num banco temporário `coruja_teste_...` da própria instância e o apaga; ele precisa de espaço livre do tamanho do maior banco. Com **Só estrutura**, só o `.bak` é conferido.

**MySQL, MariaDB, PostgreSQL e MongoDB** instalados no Windows: use o modo **rede**, com o endereço `localhost` (ou o de outra máquina), usuário e senha, como no Linux. O agente encontra sozinho os programas do banco (`mysqldump`, `mariadb-dump`, `pg_dump`, `pg_restore`, `psql`, `mongodump`, `mongorestore`) em `C:\Program Files` (MySQL Server, MariaDB, PostgreSQL, MongoDB Tools e Server), no XAMPP, no WampServer e no Laragon, sempre a versão mais nova, ou no `PATH`. No MongoDB, instale também as [MongoDB Database Tools](https://www.mongodb.com/try/download/database-tools). O teste de restauração real usa um banco temporário na própria instância, como no SQL Server.

O modo contêiner e "Num banco novo (contêiner)", na restauração, não existem no Windows.

## 3. Primeiros passos
1. **Nuvem** (opcional): no **Google Drive** das imagens oficiais não há nada a registrar: escolha o provedor, abra o link e digite o código (o aplicativo padrão do Coruja só acessa os arquivos que ele mesmo cria). Para OneDrive, ou para usar o seu próprio aplicativo do Google, registre um aplicativo no provedor e informe o Client ID (a tela explica o passo a passo).
2. **Jobs**: pastas/arquivos ou banco de dados; escolha a agenda, as cópias locais e o destino de nuvem.
3. **Sistema** (Administração): informe o **endereço público** do Coruja (ex.: `https://backup.suaempresa.com.br`). Ele aparece nos links dos e-mails e é de onde sai o endereço de retorno do login federado no modo botão (o modo usuário e senha não precisa dele).
4. **Notificações**: em **Remetentes**, configure o e-mail (SMTP) e/ou o bot do Telegram e mande um teste; em **Destinatários**, cadastre quem recebe (e-mails e/ou IDs do Telegram de cada pessoa, equipe ou grupo); marque os **responsáveis** por cada máquina no sino em **Agentes** (recebem o aviso de offline e de volta), escolha quem recebe o aviso de cada execução no editor de cada job e crie os resumos em **Resumos**.
5. **Usuários** (opcional): crie os usuários locais, ou ligue o login pelo **Active Directory** ou por um provedor **OAuth / OpenID Connect** (AD FS, Entra ID, Google, Keycloak; as pessoas digitam o usuário e a senha da empresa na própria tela de login) e dê os perfis por grupo. Detalhes em [Segurança](SEGURANCA.md).
6. **Aparência**: nome, logo e tema da sua marca (vale também para os e-mails e os PDFs).

## Referência de variáveis

### Server
| Variável | Padrão | Descrição |
| :--- | :--- | :--- |
| `CORUJA_DB_PASSWORD` | — (**obrigatória**) | Senha do MySQL |
| `CORUJA_DB_HOST` / `PORT` / `NAME` / `USER` | `db` / `3306` / `corujabackup` / `corujabackup` | Conexão com o MySQL |
| `CORUJA_DB_TLS` | vazio | `true`, `skip-verify` ou `preferred` (TLS com o MySQL) |
| `CORUJA_LISTEN` | `:8080` | Interface web/API |
| `CORUJA_DATA_DIR` | `/data` | Certificado do canal dos agentes e chave de criptografia |
| `CORUJA_TRUST_PROXY` | `false` | Confiar em `X-Forwarded-*` (só atrás de proxy confiável) |
| `CORUJA_TLS_CERT` / `CORUJA_TLS_KEY` | vazio | HTTPS direto na interface |

### Agente
| Variável | Padrão | Descrição |
| :--- | :--- | :--- |
| `CORUJA_LISTEN` | `:23847` | Porta onde o agente espera a conexão do Server (publique-a na stack) |
| `CORUJA_TOKEN` | — | Token de matrícula (uso único; depois o agente guarda a própria credencial) |
| `CORUJA_TOKEN_FILE` | — | Arquivo de onde ler o token (o agente espera ele aparecer; usado pelo agente local do Server) |
| `CORUJA_CONFIG` | `/etc/coruja-agent/coruja-agent.conf` (se existir) | Arquivo de configuração `CHAVE=valor` (`TOKEN`, `PORTA` e as variáveis desta tabela) |
| `CORUJA_HOST_ROOT` | `/` | Onde o servidor está montado dentro do contêiner |
| `CORUJA_BACKUP_DIR` | `/backups` | Onde os arquivos de backup são gravados (no pacote: `/var/backups/coruja-agent`) |
| `CORUJA_DATA_DIR` | `/var/lib/coruja-agent` | Credencial, agenda local e fila de resultados |
| `CORUJA_ALLOWED_PATHS` | vazio (tudo) | Pastas permitidas (lista separada por vírgula) |
| `CORUJA_BACKUP_ROOTS` | vazio (tudo) | Onde o backup local pode ser gravado quando escolhido no painel |
| `CORUJA_HOST_WRITE` | `/host-rw` | Raiz gravável do servidor, como o agente a enxerga (fora de contêiner: `/`) |
| `CORUJA_ALLOWED_CONTAINERS` | vazio (todos) | Contêineres de banco permitidos (padrões `*` e `?`) |
| `CORUJA_THREADS` | metade dos núcleos (de 1 a 8) | Núcleos usados na compressão e na conferência dos backups (0.0.48); aumente numa máquina dedicada, diminua num servidor apertado |
| `CORUJA_DOCKER_SOCKET` | `/var/run/docker.sock` | Caminho do socket do Docker |

## Matricular o agente de novo

Na matrícula, o agente grava em `agent.json` (na pasta de dados dele) a credencial e a impressão digital do certificado do Server. É preciso matricular de novo quando:

- o agente foi excluído no painel e cadastrado de novo;
- o Server foi reinstalado sem a pasta `/data` antiga (o certificado mudou);
- o agente foi matriculado antes em outro Server (um ambiente de testes, por exemplo).

### Automático (0.0.59)
Gere o agente de novo em **Agentes › Novo agente** (mesmo nome e endereço, se quiser) e entregue o token novo ao agente:

```bash
# agente em Docker: troque o CORUJA_TOKEN da stack pelo token novo e recrie o contêiner
docker compose up -d

# agente por pacote (.deb/.rpm): troque o TOKEN; o agente relê o arquivo a cada conexão, sem reiniciar
sudo sed -i 's|^TOKEN=.*|TOKEN=cb1....|' /etc/coruja-agent/coruja-agent.conf
```

Em poucos segundos o Server conecta, o agente troca a matrícula antiga pela nova e aparece online. No log do agente:

```
matriculado de novo com o token novo: a matrícula anterior foi substituída agente_anterior=3 agente=7
```

Como o agente decide:

| Situação | O que o agente faz |
| :--- | :--- |
| Quem conecta tem o certificado do token novo, e não o da matrícula (Server reinstalado, ou outro Server) | Matricula de novo na hora |
| É o mesmo Server da matrícula | Usa a credencial que tem; só quando o Server a recusa (agente excluído ou revogado) usa o token novo, na conexão seguinte |
| O token é o mesmo da matrícula atual | Nada: é o token que já foi usado (pode continuar na stack) |
| O Server recusa o token (já usado, expirado ou cancelado) | Avisa no log, não tenta de novo esse token e continua com a matrícula atual |

Um token antigo esquecido na stack nunca mexe num agente que está funcionando, e um agente revogado só volta com um token novo. A rematrícula depois de **excluir o agente** precisa do Server e do agente na 0.0.59 (é o Server que avisa o agente que a credencial não vale mais); com o **Server reinstalado**, basta o agente na 0.0.59.

### Manual (agentes anteriores à 0.0.59)
Agentes antigos ignoram o token novo enquanto o `agent.json` existir. No log aparece `conexão recusada: não é o Server deste agente (ou o certificado do Server mudou)` quando o certificado é outro, ou o Server mostra que o agente não concluiu a autenticação quando a credencial foi apagada. Atualize o agente (recomendado) ou apague só o `agent.json` e suba o agente com o token novo:

```bash
# agente em Docker
docker stop corujabackup-agent
sudo rm /srv/coruja-agente/agent.json
# troque o CORUJA_TOKEN da stack pelo token novo
docker compose up -d

# agente por pacote (.deb/.rpm)
sudo systemctl stop coruja-agent
sudo rm /var/lib/coruja-agent/agent.json
sudo sed -i 's|^TOKEN=.*|TOKEN=cb1....|' /etc/coruja-agent/coruja-agent.conf
sudo systemctl start coruja-agent
```

Nos dois jeitos, o resto da pasta de dados (fila local e catálogos) pode ficar, o token é de uso único (gaste-o numa tentativa que falhou e gere outro) e a porta do agente precisa ser a mesma cadastrada no painel.
