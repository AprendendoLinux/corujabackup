# Arquitetura e decisões

| Tema | Decisão | Motivo |
| :--- | :--- | :--- |
| Linguagem (Server e Agente) | Go, um módulo só | binário estático (~15 MB), pouca RAM no agente, concorrência nativa, fácil imagem mínima |
| Comunicação | gRPC em stream bidirecional sobre TLS; **o Server abre a conexão TCP** com cada agente (IP:porta cadastrados na interface) e, sobre ela, continua sendo o lado servidor do TLS e do gRPC | toda a configuração fica na interface; a stack do agente só publica a porta e leva o token. O agente confere a impressão digital do Server antes de qualquer coisa; comandos e progresso tipados; um canal por agente |
| Portas | Server: `8080` (interface + API REST, atrás de proxy reverso/HTTPS). Agente: `23847` (padrão), alcançável só pelo Server | o canal tem TLS próprio e fixado por impressão digital; o Server não expõe porta para os agentes |
| Interface | React + TypeScript + Vite + Tailwind, embutida (`go:embed`) | sem contêiner extra; temas = variáveis CSS; logo por upload |
| Banco do Server | MySQL (`mysql:latest`; recomendado fixar `8.4`) | pedido do projeto; `db` no compose de produção, `db-server` no desenvolvimento |
| Caminho dos dados | **agente → nuvem direto**, com sessão de upload emitida pelo Server | credenciais ficam só no Server; o tráfego pesado não passa por ele |
| Nuvem | interface `Provider` por pacote (OneDrive/Graph e Google Drive/Drive v3 primeiro) | extensível; verificação por `quickXorHash` (OneDrive) e `md5` (Drive) |
| Bancos | drivers (`mysqldump`, `pg_dump`, `mongodump`…), também via `docker exec` | mesma interface para qualquer SGBD |
| Docker no agente | `docker.sock` **obrigatório no contêiner** (desde a 0.0.33); **opcional** no pacote `.deb`/`.rpm` (0.0.36) | dumps dentro dos contêineres de banco e teste de restauração; sem ele, o agente da imagem não sobe e o do pacote fica sem esses dois recursos |
| Distribuição | GitHub (código, releases e imagens em Packages/ghcr.io) | sem Docker Hub neste projeto |

## Regras aprendidas (da versão anterior em Bash)
- A retenção na nuvem só roda **depois** do envio verificado por hash.
- O agente mantém fila local quando o Server está fora e nunca executa o mesmo job em duplicidade.
- Relatório/alerta só dispara dentro da janela configurada, nunca por "ciclo antigo" (evita o falso alerta).
- Segredos nunca em logs; credenciais da nuvem criptografadas no banco (Fase 3).

## Segurança do canal dos agentes (Fase 1)
- O token de matrícula (`cb1.<impressão digital>.<segredo>`) é de **uso único** e expira; o Server guarda só o SHA-256 do segredo.
- O agente fixa (pinning) a impressão digital do certificado do Server, vinda do próprio token. Não há "confiar no primeiro uso".
- Após a matrícula, o agente usa uma credencial própria (`id.segredo`), guardada como hash; revogar derruba o canal na hora.
- Tentativas de matrícula/autenticação são limitadas por IP; o login por IP e por usuário.

## Execução de jobs (Fase 2)
- **Quem agenda:** o Server guarda os jobs e envia o conjunto completo ao agente (`SyncJobs`); o **agente agenda sozinho**
  (cron com fuso) e persiste jobs e "último horário disparado" no disco. Assim o backup roda mesmo com o Server offline.
- **Resultados:** cada execução tem um UUID. O agente grava o relatório final (com o log completo) na fila local e só
  apaga quando recebe `ReportAck`; o Server faz *upsert* por UUID, então reenvios nunca duplicam.
- **Perdidos:** o Server marca como `missed` o horário previsto sem execução (após 15 min de tolerância). Se o agente
  recuperar o atraso depois, a linha é adotada pela execução real.
- **Segurança:** o destino é sempre uma subpasta relativa dentro de `CORUJA_BACKUP_DIR` (o agente recusa `..` e caminhos
  absolutos); as origens são lidas via `CORUJA_HOST_ROOT` (o host montado somente leitura).
- **Destinos:** nesta fase o destino é local (no agente). Os conectores de nuvem (Fase 3) enviam esse mesmo arquivo.

## Nuvem (Fase 3)
- **Credenciais só no Server**, cifradas (AES-256-GCM; chave em `/data/secrets/secret.key`). O agente recebe apenas a URL de uma
  sessão de upload já autenticada, que expira.
- **Fluxo:** agente `UploadRequest` -> Server abre a sessão no provedor -> agente envia os blocos direto à nuvem e confere os
  hashes devolvidos -> `UploadDone` -> o Server consulta a nuvem (Stat), confere e **só então** aplica a retenção -> `UploadVerdict`.
- **Nome dos backups (0.0.36):** `<agente>_<job>_AAAA-MM-DD_HHh-MMm-SSs` (ex.: `clubenaval337_site_2026-11-28_17h-30m-05s.tar.gz`), com `_inc` nos incrementais e `_manual` no full pedido à mão; o backup em pasta é o mesmo nome, sem extensão. `<agente>` é o **nome do agente no painel** e `<job>` o do job, os dois sem acentos, em minúsculas, só letras, números e hífens; o `_` separa as partes (nunca aparece dentro delas). O Server calcula esse prefixo e o envia ao agente no `JobSpec` (`file_prefix`); um Server antigo não envia e o agente segue no formato antigo, `<job>-AAAAMMDD-HHMMSS[-inc|-manual]`. **Os dois formatos convivem:** a restauração, as cadeias e a retenção (local, storage e nuvem) reconhecem os nomes antigos do mesmo job pelo carimbo, então a cadeia atravessa a atualização sem virar full. O agente no nome evita que dois agentes com jobs de mesmo nome apaguem os backups um do outro numa pasta compartilhada; o job no nome faz o mesmo entre os jobs de uma máquina. **Renomear o agente ou o job** muda o prefixo: o próximo backup é **full** (abre uma cadeia com o nome novo, porque a restauração monta a cadeia pelo prefixo **gravado no nome** de cada backup) e os backups antigos continuam restauráveis. A retenção passa a cuidar só dos nomes novos: os do nome anterior ficam até serem apagados à mão.
- **Nomes controlados:** o Server só aceita nomes no padrão `<agente>_<job>_AAAA-MM-DD_HHh-MMm-SSs.tar.gz` (e o formato antigo, `<agente>_<job>_AAAA-MM-DD_HHh-MMm-MSS.tar.gz`) e pastas validadas
  (sem `..`); a retenção só toca arquivos com esse padrão.
- **Verificação:** OneDrive Business: quickXorHash (implementação própria, validada contra o rclone); OneDrive pessoal: SHA-1;
  Google Drive: MD5; sem hash disponível, cai para o tamanho (registrado no histórico).
- **Falhas:** envio falhou => execução `failed`, arquivo local preservado, nuvem intacta. Conta com token revogado fica em
  estado de erro até ser reautorizada.
- **Provedores futuros:** basta implementar `cloud.Provider` e registrar em `cloudmgr`.

## Bancos de dados (Fase 4)
- **Um job de banco gera o mesmo tipo de arquivo** (`<agente>_<job>_AAAA-MM-DD_HHh-MMm-SSs.tar.gz`), então verificação, nuvem e retenção são
  exatamente os dos jobs de arquivos. Dentro: `<slug>/<banco>.sql|.dump|.archive.gz` e `<slug>/manifest.json`.
- **Docker Engine API sem o binário `docker`:** o agente fala com `/var/run/docker.sock` (exec com entrada/saída por streaming).
  Credenciais vão no corpo da chamada (variáveis de ambiente do exec), não na linha de comando.
- **Marcadores de sucesso:** o código de saída do `mysqldump` engana (cliente MariaDB x servidor MySQL novo); vale o
  `-- Dump completed`. Códigos diferentes de zero com marcador viram aviso.
- **Teste de restauração:** contêiner descartável (`NetworkMode: none`, memória limitada, apagado ao final), espera a prontidão
  por TCP (o servidor temporário de inicialização só escuta no socket), restaura cada banco e compara nº de tabelas/coleções.
- **Limites conhecidos:** PostgreSQL em modo rede exige cliente igual ou mais novo que o servidor (o agente traz o 17; use o modo
  contêiner para versões mais novas). MongoDB em modo rede não lista bancos (não há `mongosh` no agente): informe-os no job.

## Interface completa (Fase 5)
- **Log ao vivo:** o agente manda `PROGRESS` com as linhas novas a cada 2 s (o `INSERT IGNORE` por `(run, seq)` torna o relatório final
  idempotente); o Server expõe `GET /api/runs/{id}/stream` (SSE) consultando o banco 1x/s por conexão e encerra após o fim.
- **Ações pós-execução** (`AgentAction` -> `ActionLog`): reenvio à nuvem e extração rodam no agente em segundo plano; o Server numera
  as linhas de log delas a partir de 10000 (não colidem com as do backup) e só aceita ações do agente dono da execução.
- **Download:** `Provider.Open`; no OneDrive o redirecionamento do `/content` é seguido sem o token.
- **Branding:** configurações em `settings` (nome, tema padrão, temas JSON, logo em base64); `GET /api/branding` e `/logo` são
  públicos (a tela de login precisa deles); alterar exige administrador.

## Notificações e relatórios (Fase 6)
- **Eventos -> fila -> envio:** `ApplyReportX` informa quando uma execução *termina de verdade* (relatórios repetidos da fila local do
  agente não disparam de novo); o detector de perdidos também notifica. Regras casam por evento e job; o par (regra, canal, evento)
  é único, então nada é enviado duas vezes. O despachante roda a cada 15 s; os agendamentos (relatório diário, agente offline) a cada minuto.
- **Relatório diário:** só sai dentro de 6 h do horário configurado (um Server que voltou tarde não manda relatório velho).
- **PDF nativo (go-pdf/fpdf):** fonte Inter embutida em UTF-8 desde a 0.0.57 (antes, a fonte padrão do PDF em cp1252); logo PNG/JPEG/GIF (SVG/WebP caem para o nome).
- **Segurança:** configuração dos canais cifrada (AES-GCM); a senha SMTP só é enviada após TLS (ou sem TLS se escolhido); erros passam por
  um filtro que remove senha/token.

## Full + incrementais (0.0.21)

- **Modo do job:** `full` (cada execução é completa, o padrão) ou `incremental` (full num dia da semana escolhido, no fuso do job; incrementais nos outros dias). Jobs de banco são sempre completos.
- **Detecção de mudança:** o agente guarda, por job, o retrato do último backup que terminou bem (`<dados do agente>/snapshots/<job>.json.gz`, permissão 600): tamanho, data de modificação, ctime, inode e dispositivo de cada item. Entra no incremental o que é novo ou tem qualquer um desses valores diferente (como o GNU tar e o rsync). Os arquivos sem mudança ficam de fora, mas continuam no retrato. No **backup em pasta** (0.0.99), um arquivo que mudou só nos metadados (ctime e permissões diferentes, mas tamanho, data de modificação e inode iguais, como depois de um `chmod`/`chown` em massa) é lido na origem e, com o SHA-256 igual ao do backup anterior, vira link físico em vez de cópia; as permissões e o dono novos ficam no catálogo. Com o conteúdo diferente (trocado com a data de modificação antiga), é copiado.
- **Quando é full:** sem retrato; origens ou exclusões alteradas; no dia marcado (uma vez por dia); se o último full tem 7 dias ou mais (o do dia marcado não rodou); ou a pedido (**Executar agora › Full**). **Executar agora › Incremental** pula a regra do dia do full e dos 7 dias, mas vira full se não houver base válida (sem retrato ou origens alteradas).
- **O dia do full precisa estar na agenda (0.0.82):** num job de "dias da semana", o dia do full é um dos dias em que o job roda. A tela só oferece esses dias e, ao mudar a agenda, move o full para o primeiro dia da semana em que o job roda, com um aviso. O Server recusa salvar a combinação, inclusive pela API. Até a 0.0.81, dava para marcar "seg a sex" com full no domingo: o full nunca caía no dia escolhido e só vinha pela regra dos 7 dias, num dia qualquer. Numa agenda por dias do mês, o dia da semana varia: o dia do full não se aplica, e vale só a regra dos 7 dias (e a primeira execução).
- **Storage de rede = equipamento + acessos (0.0.39):** `cloud_accounts.config` guarda só o equipamento (`netdest.Config` sem credenciais nem local); as credenciais ficam em `dest_accesses` (cifradas, uma linha por acesso, com rótulo e resumo sem segredos) e o local em `jobs.dest_access_id`, `jobs.dest_share` (compartilhamento SMB ou exportação NFS) e `jobs.dest_base` (pasta base). O Server junta as três partes (`netdest.Join`, `cloudmgr.JobDest`) antes de mandar o `DestSpec` ao agente, que continua recebendo a configuração completa de antes. O RPC `dest_access_test` (agente 0.0.39) entra no equipamento com um acesso e lista compartilhamentos (SMB, `NetrShareEnum`, só os de disco e não administrativos) ou exportações (NFS, `MOUNTPROC3_EXPORT` no cliente embutido). Os storages antigos são convertidos na subida (`ConvertLegacyDestinations`, marcados por `cloud_accounts.dest_layout`), numa transação por equipamento, mantendo o caminho final de cada job idêntico.
- **Restaurar confere o que existe (0.0.37):** `GET /api/jobs/{id}/presence` pergunta ao agente (RPC `backup_files`: pasta do backup local e storage de rede) e lista a nuvem pelo Server, e cruza com o histórico: cada execução fica `ok`, `missing` (o arquivo sumiu) ou `broken` (falta uma peça da cadeia antes dela, ou o full nem está no histórico). Sem resposta de algum lugar, nada é marcado ("não achei" não prova "não existe").
- **Cadeia conferida antes de cada incremental (0.0.36):** o agente confere se o full e os incrementais da cadeia ainda existem onde o job guarda os backups: no storage de rede (listando a pasta), na nuvem (o Server tenta ler 1 byte de cada arquivo e responde `NotFound` se ele sumiu) ou, sem destino, na pasta do backup local. Faltando qualquer peça (apagada à mão, disco perdido, storage zerado), o backup vira **full** e a execução termina com **aviso**, para notificar. Se não der para conferir (storage fora do ar, Server desconectado ou antigo), segue o incremental com um aviso no log. No backup em pasta não há cadeia: cada pasta é completa e a falta da anterior já faz a nova começar completa.
- **O retrato só é gravado quando a execução termina bem** (arquivo conferido e, se houver, storage conferido). Se algo falhar, o próximo incremental parte do retrato anterior e leva de novo tudo o que mudou desde ele. Arquivos ilegíveis ou que mudaram durante a leitura ficam fora do retrato e vão no próximo backup.
- **Formato:** o incremental continua sendo um `.tar.gz` comum (`<agente>_<job>_AAAA-MM-DD_HHh-MMm-SSs_inc.tar.gz`; o full não tem `_inc`), com os itens alterados e um `.coruja-manifest.json` na raiz: tipo, full da cadeia, backup base e a lista `deleted` do que foi apagado desde o anterior.
- **Full manual:** o full pedido à mão recebe o nome `<agente>_<job>_AAAA-MM-DD_HHh-MMm-SSs_manual.tar.gz`. Para a **restauração** ele é um full como outro qualquer (abre uma cadeia; os incrementais seguintes dependem só dele). Para a **retenção** ele entra na semana do full agendado anterior, então "manter N semanas" continua valendo N semanas de calendário; a semana sai inteira (o full agendado, o manual e todos os incrementais), sem cortar nenhuma cadeia.
- **Cadeia:** um full e os incrementais seguintes. A retenção (local, nuvem e storages) conta **cadeias** ("semanas"): apaga cadeias inteiras, nunca um pedaço do meio, e nunca a mais recente; por dias, uma cadeia sai quando o arquivo mais novo dela passa do prazo. Num job só de fulls, cada arquivo é uma cadeia: o comportamento antigo não muda.
- **Restauração:** "Extrair no agente" de um incremental aplica, em ordem, o full e os incrementais até ele, removendo o que o manifesto marca como apagado. O que não estiver no agente é trazido do storage de rede (conferido pelo SHA-256) e apagado depois da extração. Nas nuvens, a cadeia precisa estar no agente.

## Backup em pasta (0.0.29)

- **Formato do job:** `tar` (padrão, um `.tar.gz`) ou `dir` (campo `format` do job e do `JobSpec`). `dir` só vale para jobs de arquivos sem nuvem: na pasta do agente ou num storage de rede, sempre gravando direto (sem cópia no agente).
- **Gravação:** a mesma varredura do `.tar.gz` (exclusões, pastas do agente, sistemas virtuais), mas cada item vai para `<pasta do job>/<agente>_<job>_AAAA-MM-DD_HHh-MMm-MSS.coruja-part/<caminho>`; no fim vão o catálogo `.coruja-catalogo.json.gz` (o retrato do backup, com SHA-256, dono e link de cada item) e o rename para o nome final. O SHA-256 da execução é o do catálogo. Pasta local, NFS e SFTP gravam 4 arquivos ao mesmo tempo; FTP e SMB, um por vez (uma conexão só).
- **Incremental:** o retrato anterior decide o que mudou (como no `.tar.gz`); o que não mudou vira link físico (`os.Root.Link`, `LINK` do NFSv3, `hardlink@openssh.com`) para o arquivo da pasta anterior, com o SHA-256 dela. Sem link físico (SMB, FTP, ou se o link falhar), o arquivo é copiado e a execução conta como full. Não há cadeia: cada pasta é completa, e a retenção (`bkname.Retention`) trata cada uma como uma cadeia de um item.
- **Leitura:** `eachSelected` trata a pasta como mais um tipo de pacote: cada arquivo marcado é aberto no agente (`os.Root`, sem escapar da pasta) ou no storage e passa pelo mesmo `verifiedBlocks` dos blocos do `.tar.gz` (um bloco do tamanho do arquivo, com o SHA-256 do catálogo), então nada adulterado chega a ser gravado. Restauração, download e "Copiar a pasta" (a ação `extract`, que vira um `restore_files` de `/`) usam esse caminho.

## Jobs com várias etapas (0.0.34)

- **Modelo:** o job principal (`kind = group`) guarda nome, agente, agenda, storage e retenção. Cada etapa (pastas e arquivos, banco de dados em contêiner ou na rede, MikroTik) é um **job filho** (`jobs.parent_id`, `step_label`, `step_pos`) que herda tudo isso e não tem agenda própria (`enabled = 0`). Assim cada etapa usa o código dos jobs simples: o próprio arquivo (`<job>-<etapa>-AAAAMMDD-HHMMSS…`), cadeia de incrementais, catálogo, retenção e restauração.
- **Gravação:** salvar o principal reconcilia as etapas (cria, atualiza, apaga as que saíram, com o histórico delas); tudo é validado antes de gravar. Etapas não são editadas, executadas nem apagadas por conta própria. Apagar o principal leva as etapas junto (chave estrangeira em cascata).
- **Execução:** o agente recebe no `JobSpec` do principal a lista `steps` e, quando ele dispara (agenda ou "Executar agora"), roda as etapas em sequência. Cada etapa tem a própria execução, com `group_uid` = execução do principal; o principal recebe o pior estado, a soma dos tamanhos e um resumo por etapa. Uma etapa que falha não impede as outras; cancelar o principal interrompe a etapa em andamento e pula as seguintes. Full/incremental pedido à mão vale para as etapas de arquivos; bancos e roteadores são sempre completos.
- **Storage por etapa (0.0.58):** `jobs.own_storage` (migração 025). Sem ele, a etapa herda o storage do principal a cada gravação (`stepJobIn`); com ele, guarda o próprio (`stepIn.storage`: `own`, conta, pasta, retenção, acesso, local; conta 0 = nenhum). Uma etapa reenviada sem `storage` mantém o que tinha, então trocar o storage do principal só arrasta as etapas no padrão. A pasta automática de uma etapa com storage próprio é a do principal (`autoCloudFolder(agente, job)`).
- **Cópias por etapa (0.0.58):** `job_copies.steps` (JSON com os ids das etapas; vazio = todas, inclusive as futuras). A API recebe os **nomes** das etapas (`copyIn.steps`), porque etapas novas ainda não têm id; `buildCopies` valida cada cópia contra o storage das etapas que ela leva (`copyStepOK`: com storage, `.tar.gz`, sem gravação direta; `sameStorage` com a etapa), e `saveGroup` troca os nomes pelos ids depois de gravar as etapas. Marcar todas as etapas grava "todas". `Store.CopiesOf(etapa)` devolve só as cópias que valem para ela (`JobCopy.ForStep`), e é isso que vai no `JobSpec` de cada etapa: o agente não muda.
- **Histórico, Painel e notificações:** contam só a execução do principal (as das etapas ficam dentro dela); só o principal notifica. A tela Restaurar lista as etapas (`Job - Etapa`) como jobs, com a mesma restauração de sempre.

## Execuções perdidas e etapas (0.0.62)

- **Reconexão:** no `Hello`, o agente lista as execuções ativas, **incluindo a etapa em andamento** de um job com várias etapas. O Server (`FailStaleRuns`) só dá como perdida (`LostRunError`) uma execução com mais de 90 s que não está na lista **e** cujo job principal (`group_uid`) também não está.
- **Resultado tardio:** um relatório final de uma execução dada como perdida substitui a falha (andamento atrasado não a reabre).
- **Etapa com falha = job com falha:** ao gravar o resultado final do principal, o Server confere as etapas (`group_uid`); havendo alguma com falha, o principal termina `failed`, nomeando a etapa e o motivo.
- **UTF-8:** o protobuf recusa texto inválido; o agente passa toda mensagem por `pb.FixUTF8` (no canal, no download e na fila local) antes de enviar, trocando bytes inválidos por "�". Os nomes dentro do backup ficam como estão no disco.

## Andamento, diagnóstico e bancos independentes (0.0.60)

- **Andamento:** o agente leva um `Meter` (`agentcore/progress.go`) no `context` da execução. Cada fase chama `Phase(fase, detalhe, unidade, total)` e conta com `Add`/`Set` ou com os leitores/escritores contadores (`Reader`/`Writer`). O medidor envia no máximo um `RunReport` `PROGRESS` por segundo (e na hora, na troca de fase), com `progress_done/total/unit`, `phase_detail`, a velocidade (média dos últimos ~15 s), o tempo restante e `step_index/step_count` (jobs com etapas). Fases: `archiving`, `verifying`, `uploading`, `remote_check`, `copying`, `copy_check`, `dumping`, `restore_test`, `packing`, `exporting`. O total da compactação é medido por uma varredura paralela das origens, que só termina antes do commit. O `netdest` informa o envio e a releitura por `Job.Progress(stage, done, total)`.
- **Server:** o andamento vai para `runs.progress` (JSON, migração 026), exposto como `progress` só enquanto a execução roda; o SSE do histórico inclui o andamento na assinatura de mudança. Agentes antigos continuam mandando só `progress_pct` do envio.
- **Diagnóstico:** `internal/diagnose.Hint(erro)` reconhece padrões conhecidos (por trecho: etapas separadas por `‖`, bancos por `|`) e devolve uma orientação por motivo, uma por linha. Fica no Server, para as dicas melhorarem sem atualizar agentes; vai em `Run.hint` (falhas e avisos), na tela, no e-mail, no Telegram e no PDF.
- **Bancos independentes:** `dbdump.Run` salva cada banco por conta própria (`Output.Failed`); só falha se nenhum foi salvo. No MySQL/MariaDB, um erro de objeto (`objectErrRE`: 1049, 1146, 1356, 1449, `SHOW CREATE`…) faz o dump daquele banco ser refeito com `--force`; com o marcador final presente, o banco é aceito com aviso e a contagem passa a ser a dos objetos do arquivo (`countDumpObjects`). O agente vê o resultado parcial (`Result.Partial`) e termina com falha, mas envia e registra o que foi salvo.
- **Teste de restauração:** várias passadas; o que falhou é tentado de novo depois dos outros (dependências entre bancos), com `DROP DATABASE` antes. Divergência de contagem não é repetida. A linha `SET @@GLOBAL.GTID_PURGED` é sempre descartada ao restaurar (`renameMySQLDump`).
- **NFS:** o cliente NFSv3 próprio (`internal/nfs3`) usa o `rtmax`/`wtmax` do servidor e lê com até 16 requisições `READ` em voo (fila ordenada). Cancelar uma requisição descarta só a resposta dela, sem derrubar a conexão.
- **Pastas do agente no seletor:** `fs_list` da área `host` devolve `own_paths` e marca as entradas `own`/`has_own`. Os caminhos vêm de `/proc/self/mountinfo` (`ownHostPaths`): para cada pasta do agente acha o dispositivo e a pasta de origem da montagem e procura a mesma pasta dentro da raiz da máquina (`CORUJA_HOST_ROOT`), conferindo por dispositivo e inode. `ownDirs()` inclui também a pasta de backups padrão.

## Rematrícula automática (0.0.59)

- **Credencial:** `agent.json` guarda, além da credencial e da impressão digital do Server, o `token_hash` do token usado na matrícula. Um token cujo hash é outro é um token **novo** (`plan`: `fresh`). Matrículas antigas não têm `token_hash`; para elas, qualquer token conta como novo, mas a regra abaixo impede que o token já gasto atrapalhe.
- **TLS:** o agente aceita o certificado da matrícula e, com um token novo, também o do token (`tlsutil.PinnedConfig(fps...)`); depois do handshake, a impressão digital de quem conectou decide o caminho (`enrollNow`):
  - certificado só do token (Server reinstalado, outro Server): `Enroll` na hora;
  - certificado da matrícula: sessão com a credencial; se o Server a recusa (`Unauthenticated`, `PermissionDenied` ou a mensagem `Revoked`), o agente marca `rejected` e faz o `Enroll` na conexão seguinte.
- **Token recusado** (`PermissionDenied`/`InvalidArgument` no `Enroll`): o hash vai para `refused` (em memória) e não é tentado de novo enquanto o token não mudar; um erro transitório (`ResourceExhausted`, rede) tenta de novo. Revogado e sem token novo, o agente recusa as conexões, como antes.
- **Server:** quando `authenticate` recusa a credencial no `Connect`, a conexão discada é fechada só 2 s depois (`closeDialedAfter`), para o status chegar ao agente; antes ela fechava junto com o handler e o agente via só um `EOF`. No agente, um `Send` com `io.EOF` busca o motivo no `Recv`.
- **Token relido:** o token vem do ambiente (`CORUJA_TOKEN`, fixo até recriar o contêiner), do `TOKEN` do `.conf` do pacote ou do arquivo do agente local do Server, e os dois últimos são relidos a cada conexão, também depois da matrícula.
- Teste de ponta a ponta em `internal/agentsrv/rematricula_test.go` (Server que disca num agente real; seis cenários).

## Restauração por seleção (0.0.23)

- **Catálogo por backup:** a cada backup de arquivos que termina bem, o agente grava o estado de cada item (tamanho, data, tipo) e o índice do `.tar.gz` da cadeia que guarda o conteúdo dele, em `<dados do agente>/catalogs/<job>/<arquivo>.json.gz` (permissão 600; os 120 mais recentes por job). Num incremental, um arquivo sem mudança aponta para o pacote anterior onde ele está.
- **Navegar e versões:** o Server pergunta ao agente (chamadas `catalog_dir` e `catalog_versions`); as versões de um arquivo são as combinações distintas de tamanho/data/inode nos catálogos do job.
- **Restaurar o escolhido:** a ação `restore_files` agrupa os itens por pacote, obtém cada pacote (no agente ou trazido do storage de rede, conferido pelo SHA-256 e apagado depois) e extrai só os itens marcados, cada arquivo num temporário renomeado no fim (nunca fica pela metade). Destino: `restores/<nome>` (padrão, operador) ou o local original pelo volume `/:/host-rw`, sobrescrevendo (só administrador; recusado em `/proc`, `/sys`, `/dev`, `/run`; registrado na auditoria). **Liberar permissões (777)** (caixa na tela, marcada por padrão nas pastas e desmarcada no local original): o que foi restaurado recebe `chmod 0777` explícito (a umask não deixaria o modo da criação valer); na pasta nova de `restores/`, tudo, e `restores/` fica atravessável (0755); numa pasta escolhida ou no local original, só os itens escolhidos e o que há dentro deles, nunca as pastas acima (como `/etc`). Vale também para "Extrair no agente" e "Copiar a pasta para o agente". Exige agente 0.0.41: com um agente mais antigo, que ignoraria o pedido, o Server recusa com o motivo.
- **Backups sem catálogo** (de antes da 0.0.23 ou de antes de reinstalar o agente): a ação `index` monta o catálogo lendo o próprio `.tar.gz`; num incremental, só o que mudou nele aparece.
- O formato do retrato do incremental passou para a versão 2; depois de atualizar o agente, o primeiro backup de cada job incremental é full.

## Downloads e restauração de bancos (0.0.24)

- **Download para o navegador:** o Server pede ao agente (ação `download`) e o agente envia o conteúdo pela chamada gRPC `Download`, um fluxo próprio (cliente → Server) com o controle de fluxo do HTTP/2: um navegador lento segura só aquele download, e o canal principal (`Connect`) segue livre. O Server só repassa: nada é gravado em disco. Em dois passos: `POST /api/runs/{id}/download` espera o primeiro pedaço (erros voltam como mensagem) e devolve um endereço de uso único (`GET /api/downloads/{token}`, 2 minutos, só para quem pediu). Um arquivo vai como está; vários itens, num `.zip` montado no agente com cada item do pacote certo da cadeia.
- **Restauração de bancos:** a ação `restore_db` separa do backup o dump de cada banco escolhido (numa pasta temporária, apagada no fim) e o restaura no servidor do job com as credenciais do job, pelo mesmo `Runner` do dump (dentro do contêiner ou pelos clientes do agente). MySQL/MariaDB: o nome do banco muda só nas linhas `CREATE DATABASE` e `USE` do dump (charset preservado); PostgreSQL: `CREATE DATABASE` + `pg_restore --no-owner --no-privileges`; MongoDB: `mongorestore --nsFrom/--nsTo`. Destino existente é recusado, a menos que se peça para sobrescrever (só administrador): aí o banco é apagado e recriado. A lista de bancos de cada backup fica no agente (`catalogs/<job>/<arquivo>.dbs.json`) ou é lida do `manifest.json` do próprio arquivo.

## Active Directory (0.0.43)
- Pacote `internal/directory` (sobre `go-ldap/ldap/v3`): conexão LDAPS, StartTLS ou sem criptografia, teste em etapas (DNS, TCP, TLS, login da conta de consulta, base) com os códigos do AD traduzidos (`data 52e/775/773/532/533`).
- Login: a conta de consulta acha o usuário por `sAMAccountName` ou UPN (valores escapados no filtro), confere se está ativo e faz o *bind* com a senha dele; senha vazia é recusada antes (evita o *bind* anônimo). Grupos aninhados vêm de uma consulta só, com `LDAP_MATCHING_RULE_IN_CHAIN`.
- Permissões presas ao `objectGUID` (mover ou renomear no AD não quebra). Usuários criados no primeiro login (`users.source='ad'`, `ad_guid`). A configuração fica cifrada na configuração `ad.config`.
- Mudanças de permissão ou de conexão encerram as sessões dos outros usuários do AD; o perfil de quem fez a mudança é recalculado na hora, consultando o AD.

## Remetentes, avisos e relatórios (0.0.43; modelo atual desde a 0.0.85)
- Remetentes únicos (`notify.mail`, `notify.telegram`, cifrados) e canais como listas de destinatários; os canais antigos são convertidos na subida. Na 0.0.52 os canais viram destinatários (veja abaixo).
- **Vários remetentes (0.0.83):** tabela `notify_senders` (`kind` = `mail` ou `telegram`, nome único por tipo, `config` cifrada, `is_default`). Na subida, `EnsureSenders` copia as chaves `notify.mail` e `notify.telegram` para a tabela como padrões (só o Server decifra; a migração SQL só cria a tabela). O padrão de cada tipo fica **espelhado** nessas chaves a cada mudança (`MirrorDefault`): uma volta para a 0.0.82 continua enviando, e, se ela mudar o SMTP ou o bot, a próxima subida da 0.0.83 atualiza o padrão. O destinatário guarda `mail_sender` e `tg_sender` na própria configuração cifrada (0 = o padrão); o envio usa `LoadMailID`/`LoadBotID`, que caem no padrão quando o escolhido não existe mais. O 2FA por e-mail usa sempre o padrão.
- **Até a 0.0.84:** a "Estratégia" eram três regras gerenciadas (`notification_rules.managed` em `job`, `summary` e `offline`) + ajuste por job (`job_notify`). Desde a 0.0.85 só a `summary` (uma por resumo) é configurada pela tela; o resumo diário roda em horários fixos, com o ciclo do horário anterior ao atual, e pode esperar os jobs ainda rodando.
- **Responsáveis (0.0.85, migração 034):** o aviso de cada execução vem só de `job_recipients (job_id, channel_id, events)`; `job_notify` guarda os anexos (`attach_pdf`, `attach_logs`) e um espelho no formato antigo (`custom` com a união, ou `off`) para uma volta de versão. `agent_notify` passa a ser a lista de responsáveis por agente (a coluna `events` não é mais usada) e `router_notify (job_id, channel_id)` a de responsáveis por roteador MikroTik individual (`store.CoverKind`: o MikroTik numa etapa segue o agente). As regras gerenciadas `job` e `offline` ficam só como o suporte dos avisos na fila (`notify.EnsureCarrier`); o prazo do offline é fixo em 15 minutos. O "voltou" (`kind = back`, a mesma `ref` do offline) vai para quem recebeu de verdade o último offline do agente nos últimos 3 dias (`SentSince`; nada de antes da atualização, pela chave `notify.back_since`). Cada destinatário de uma regra `summary` recebe o próprio resumo: `compose` restringe `RuleParams` aos agentes e roteadores dele (`scopeOf`); sem nada, não é enfileirado. `RuleParams.Freq` (`daily`, `weekly`, `monthly`), `Weekday` e `MonthDay` (0 = último dia) escolhem os dias (`summarySlots`) e o começo do ciclo (`cycleStart`: 7 dias; o envio do mês anterior). `report.Daily.Freq` faz o e-mail somar por job (`Totals`, `perJobHTML`). `ConvertResponsaveis`, na subida (uma vez, pela chave `notify.v085_converted`), passa a estratégia antiga para esse modelo.
- Gráficos do e-mail em PNG (`golang.org/x/image`, fonte Inter embutida desde a 0.0.57), embutidos por `cid:` porque os clientes de e-mail não mostram SVG. Anexos: PDF (com o detalhe de cada execução), `.log` e `.zip` de logs (limites de 4 MiB por log e 20 MiB por zip), nomes em RFC 2231.
- Toda mensagem curta (teste do remetente, código do 2FA) usa o mesmo invólucro do relatório: logo e cores do tema.

## Equipes (0.0.87)

- **Migração 035:**
  - tabelas `teams`, `team_storages (team_id, cloud_account_id)` (chave no storage: um storage em uma equipe só) e `user_teams (user_id, team_id)`;
  - `agents.team_id` e `enrollment_tokens.team_id`, com `ON DELETE SET NULL`;
  - `users.all_teams`, com padrão 1, para que tudo continue como antes.
- **Escopo:** `store.Scope` é calculado em `authed` e vai no contexto (`store.WithScope` / `ScopeFrom`); sem escopo no contexto, como nas tarefas internas, vale tudo. As rotas com `{id}` passam por `guard(resAgent | resJob | resRun | resRestore | resCloud | resToken)`. `ListRunsIn`, `StatsSinceIn` e `RestoreFilter.Scope` filtram no SQL, e `BuildOverviewRange` filtra pelo escopo do contexto. O PDF usa `Notifier.PreviewIn`.
- **Token de matrícula:** o `team_id` do token passa ao agente em `Enroll`.
- **API (0.0.87):**
  - `GET /api/teams`;
  - de administrador: `POST /api/teams`, `PUT/DELETE /api/teams/{id}`, `PUT /api/users/{id}/teams` e `PUT /api/agents/{id}/team`.

## Equipes pelos grupos (0.0.88)

- **Migração 036:** `all_teams` (padrão 1) em `ad_role_mappings` e `fed_role_mappings`, e as tabelas `ad_mapping_teams` e `fed_mapping_teams (mapping_id, team_id)`, com cascata.
- **Login:** `adRole` e `fedRole` devolvem as permissões que casaram; `applyLoginTeams` grava `users.all_teams` e `user_teams` com `store.TeamsOfMatched` (todas, se alguma der todas; senão a união). O administrador fica sempre com todas. `SaveTeam` só mexe nos membros locais.
- **Storages pelo operador:** `newItemTeam` decide a equipe do storage novo (as regras do token de matrícula) antes de criar, e `placeNewCloud` grava em `team_storages`. `composeTest` e `beginCloudWeb` conferem o id do corpo com o escopo.

## Notificações por equipe (0.0.90)

- **Migração 038:** `team_id` (0 = do sistema) em `notification_channels`, `notify_senders` e `notification_rules`; os nomes únicos passam a ser por equipe. Sem chave estrangeira: `DeleteTeam` apaga os itens da equipe.
- **Envio:** `notify.loadSender` resolve o remetente pela equipe do destinatário: o escolhido (da equipe ou do sistema), senão `TeamDefaultSender(equipe)`, senão o padrão do sistema. `DefaultSender` só olha `team_id=0`.
- **Vínculos:** `store.PruneNotifyLinks` apaga de `agent_notify`, `router_notify` e `job_recipients` os destinatários de equipe que não são da equipe do agente; roda em `SaveTeam`, `SetAgentTeam`, `UpdateJob` e `DeleteTeam`.
- **API:** `checkChannels` recebe o escopo e um filtro de equipe; `hiddenChannels` preserva os vínculos que o operador não vê; `newItemTeam` decide a equipe do item novo; `savedSenderOK` limita o reaproveitamento de segredos nos testes.

## Login federado (0.0.44)
- Pacote `internal/federation`, **só biblioteca padrão**: descoberta (`/.well-known/openid-configuration`), fluxo de código com PKCE S256, troca do código (client_secret_post, e basic quando o provedor pede) e conferência do ID token (RS/PS/ES, nunca `none` nem HMAC; emissor, público/azp, validade com 2 min de tolerância, `nonce`). Chaves em cache, relidas ao aparecer um `kid` novo (no máximo a cada 30 s).
- O `state` (com `nonce` e verificador PKCE) fica em memória por 10 minutos, é de uso único e fica preso ao navegador por um cookie `SameSite=Lax` só do caminho `/auth/oidc`. O resultado do "testar login" também fica em memória, de uso único, e só o administrador que o iniciou o lê.
- Tabelas `fed_providers` (configuração cifrada) e `fed_role_mappings` (grupo, usuário ou domínio → perfil); usuários `source='oidc'` presos a (`fed_provider_id`, `fed_subject`).
- Os provedores falsos dos testes (`internal/federation/fedtest`) assinam tokens de verdade; o fluxo completo também foi validado contra um Keycloak real.

## Login federado pela tela de login (0.0.46)
- `Provider.Login` (`password` ou `redirect`) e `Provider.LoginDomain` vão dentro da configuração cifrada (sem migração; vazio = `password`, menos no Google, que é sempre `redirect`).
- `POST /api/login`: usuário local → AD (se ligado; `ErrNoUser` passa adiante) → provedores no modo senha. `federation.PasswordLogin` chama o endpoint de token com `grant_type=password`, `username` (completado com o domínio do login), `password`, `scope` e as credenciais do cliente, e confere o ID token como no outro fluxo, só que **sem `nonce`** (não há navegador; o token vem direto da conexão TLS aberta pelo Server). O userinfo completa grupos e e-mail quando faltam.
- `fedForLogin`: um login com `@domínio` só vai aos provedores cujo domínio do login ou domínios permitidos batem; quem já é usuário de um provedor vai direto a ele.
- Erros do provedor viram três classes: senha recusada (`ErrBadCredentials`, conta no limite de tentativas), MFA exigido (`ErrMFARequired`, `AADSTS50076` e parecidos) e configuração/indisponível (`unauthorized_client`, `unsupported_grant_type`, rede: **não** contam como tentativa errada). `fedAdmit` é comum aos dois fluxos (domínio, permissões, criação do usuário).
- `POST /api/fed/providers/{id}/test-login` é o "Testar login" do modo senha (só administradores, com limite de tentativas próprio).

## Vários storages por job (0.0.47)
- Tabela `job_copies` (migração 023): cada cópia tem os mesmos campos de storage do job (`cloud_account_id`, `cloud_folder`, `cloud_keep`, `cloud_keep_days`, `dest_access_id`, `dest_share`, `dest_base`). Num job com várias etapas, as cópias ficam no principal e valem para as etapas escolhidas (`steps`, 0.0.58). `Job.WithCopy` monta um job "virtual" com o storage da cópia: envio, conferência e retenção na nuvem (`cloudmgr`), destino de rede (`JobDest`) e leitura reaproveitam o código do storage principal sem mudança.
- Protocolo: `JobSpec.copies` (`CopySpec`: conta, pasta e, nos de rede e S3, o `DestSpec`); `UploadRequest`, `UploadDone` e `FetchRequest` levam `copy_id` (0 = principal), e o Server troca o storage pelo da cópia. `RunReport.copies` (`CopyResult`) traz o resultado de cada uma, gravado em `run_copies` junto com a conta em que a cópia foi feita (a leitura de um backup antigo usa o storage em que ele foi gravado).
- Agente (`agentcore/copies.go`): depois do principal, `sendCopies` envia o arquivo local a cada cópia com `copySpec` (o spec do job com o storage da cópia), uma por vez. Falha numa cópia = aviso; a retenção local só apaga o arquivo com o principal e todas as cópias conferidos. Antes de um incremental, `checkCopiesChain` confere a cadeia em cada cópia (faltou parte = full). Na leitura (`fetchStored`, `streamStored`), se o principal falha, tenta as cópias.
- Sem cópias no backup em pasta e na gravação direta (não há arquivo no agente para copiar). Validação em `buildCopies` (mesmas regras do principal, sem repetir o lugar do principal nem de outra cópia, até `store.MaxCopies` = 3, agente 0.0.47+).
- Reenvio a uma cópia: `AgentAction.copy_id` e `remove_local` (o Server decide se o arquivo do agente pode sair: job sem cópia local e, com este envio, o principal e todas as cópias conferidos); `ActionLog.copy_id` grava o resultado em `run_copies`. Uma execução cujo único aviso é a cópia leva no erro o prefixo `CopyWarnPrefix`, e o reenvio que deixa todas as cópias conferidas a devolve a `ok`.
- Presença (página Restaurar): o agente lista também as cópias de rede (`BackupFilesResult.copies`) e o Server lista as cópias nas nuvens; o backup conta como presente se estiver em qualquer lugar. O download pelo navegador tenta o principal e depois as cópias na nuvem (`?copy=` escolhe uma).

## Desempenho em volumes grandes (0.0.48)

- **Compressão:** `blockGz` usa o `klauspost/pgzip`. Cada bloco de ~64 MiB continua sendo um membro gzip independente, comprimido em pedaços de 1 MiB por `Threads` goroutines (cada pedaço usa os últimos 32 KiB do anterior como dicionário). O formato e o índice de blocos não mudaram.
- **Hashes da geração:** o SHA-256 do arquivo e o de cada bloco são `asyncHash`, uma goroutine por hash, alimentada com cópias dos bytes gravados. O hash do bloco é trocado a cada corte.
- **Leitura à frente:** `prefetchWalk` roda `walkSources` numa goroutine e entrega os itens na ordem. Os arquivos de até 1 MiB, que não estejam inalterados no incremental, são lidos antes por até 16 leituras simultâneas, com até 64 arquivos esperando a vez. Os maiores continuam lidos em fluxo, na hora de entrar no tar. Os avisos da varredura vão para um `Result` próprio e são somados no fim.
- **Conferência local:** `verifyBlocks` exige blocos contíguos cobrindo o arquivo inteiro e confere cada bloco em paralelo (SHA-256 dos bytes comprimidos, membro gzip completo e itens do tar). Sem índice de blocos, vale o `VerifyArchive` sequencial de antes.
- **Envio às nuvens:** `uploader.streamHash` soma cada pedaço numa goroutine enquanto ele sobe, sem somar de novo o que for reenviado. Depois de uma falha, o próximo pedaço vai num buffer novo. `cloud.Sums.Write` roda os cinco hashes em paralelo nos trechos grandes; o QuickXor soma por XOR os bytes de cada posição do ciclo de 160 bytes e só espalha os bits no `Sum`; o hash do Dropbox resume os blocos de 4 MiB em paralelo.
- **Medição:** `TestDesempenhoVolume` (em `internal/agentcore`) roda um full e dois incrementais sobre `CORUJA_PERF_SRC` e mostra tempos, CPU e pico de memória. Ele fica fora da suíte normal e só roda com a variável definida.

## Retrato compacto (0.0.49)

- **`Snapshot.Files` é um `*fileIndex`** (`fileindex.go`):
  - um mapa pasta → número, com o caminho de cada pasta guardado uma vez;
  - por pasta, a lista dos itens em ordem de nome, com busca binária;
  - os nomes de todos os itens lado a lado num único `[]byte`;
  - os dados em `idxEnt` (64 bytes). Os campos só dos backups em pasta (SHA-256, dono, destino do link) ficam numa fatia à parte, criada só quando usada.
  - `Set` mantém a ordem com inserção pela busca binária, porque nos backups em pasta os workers gravam quase em ordem.
- **Formato no disco:** gzip de `CORUJA-SNAP-3\n`, seguido de:
  - o cabeçalho JSON (`Snapshot` sem os itens);
  - os totais de itens e de bytes de nomes (para reservar a memória);
  - as pastas em ordem, cada uma com o caminho e os itens: nome e campos em varint, e um byte que diz se vêm os campos dos backups em pasta.
- **Leitura dos formatos:** `readSnapshot` lê os dois formatos; o JSON antigo é lido em fluxo, com `json.Decoder.Token`. `lookupSnapshot` procura um item lendo em fluxo e para depois da pasta dele; é usado por `Versions`, em paralelo.
- **Catálogo nos backups em pasta:** o que vai no storage continua em JSON (`writeSnapshotJSON`, gravado em fluxo), legível por qualquer agente.

## Faxina dos jobs excluídos (0.0.51)

- `orphans.go`: a cada `SyncJobs`, `MarkOrphans` compara os jobs com catálogo (`catalogs/<id>/`) ou retrato (`snapshots/<id>.json.gz`) no disco com a lista do Server e anota em `orphans.json` quando cada ausente foi percebido; os que voltaram saem da anotação.
- `SweepOrphans` apaga os anotados há pelo menos 7 dias (`orphanGrace`), menos os jobs enfileirados ou rodando. Roda depois de cada `SyncJobs` e de hora em hora no `Tick`.
- A lista gravada em `jobs.json` nunca gera anotação: só a lista recebida do Server.

## Destinatários (0.0.52)

- **Destinatário único:** o canal (`notification_channels`) ganha o tipo `contact`, com a configuração cifrada `{"emails": [...], "telegram": [...]}` (`notify.Contact`; até 50 e-mails e 20 IDs, sem repetição). O bot (`notify.telegram`) fica só com o token. `ConvertToContacts`, na subida e depois de `ConvertLegacyChannels`, passa as listas de e-mail e de Telegram para `contact` e cria um destinatário para cada ID que só existia no bot; pode rodar várias vezes. Os canais antigos com SMTP ou bot próprios continuam como estão, até serem editados.
- **Envio:** `sendContact` manda pelo remetente de e-mail e pelo bot centrais. Se nada chegou, repete (com a espera de sempre), a menos que o problema seja de configuração (remetente ou bot ausentes). Se só parte chegou, marca como enviado com a anotação do que falhou, para não duplicar.
- **Por agente (até a 0.0.84; veja Responsáveis, acima):** a tabela `agent_notify (agent_id, channel_id)` (migração 024, com exclusão em cascata dos dois lados) guarda os destinatários próprios de cada agente. No fim de cada execução, `OnRunFinished` soma esses destinatários aos da regra gerenciada `job`, nos eventos do job (se personalizado) ou da estratégia, mesmo com o bloco desligado; um job em `off` não avisa ninguém. O aviso de agente offline (`offlineChecks`) faz o mesmo com a regra `offline`. A chave única de `notifications (rule_id, channel_id, kind, ref)` impede o envio em dobro a um destinatário escolhido nos dois lugares.
- **O que cada vínculo recebe (0.0.84):** coluna `agent_notify.events` (migração 033), lista de `offline`, `failed`, `warning` e `ok`. Vazia = segue a estratégia (`store.AgentLink.Wants`: offline + os eventos que valem para o job), o comportamento até a 0.0.83, sem conversão. O envio de cada execução e o `offlineChecks` olham o vínculo um a um; o enfileiramento continua deduplicado por (regra, destinatário, ref). API: `GET /api/agents/notify` traz `links` e `strategy_events`; `PUT /api/agents/{id}/notify` aceita `links`; `PUT /api/notifications/channels/{id}/agents` grava pelo lado do destinatário.
- **API (0.0.85):** `GET /api/agents/notify` (`agents` e `routers`: os responsáveis), `PUT /api/agents/{id}/notify` (`channel_ids`), `PUT /api/jobs/{id}/owners` (roteador MikroTik individual), `PUT /api/notifications/channels/{id}/agents` (`agent_ids`, `router_job_ids`), `GET/PUT /api/jobs/{id}/notify` (`recipients`, anexos, `apply_agent`) e `GET/PUT /api/notify/strategy` (os resumos); tudo de administrador. Os destinatários são `GET/POST/PATCH/DELETE /api/notifications/channels`, com `emails` e `telegram`; o formato antigo (`email.to`) ainda é aceito.

## Nome e e-mail no login federado (0.0.53)

- `federation.identity` lê o nome de `name`, `display_name`, `given_name`/`family_name` (e variações) e de `unique_name` quando ele não é um login; o e-mail vem de `email` (ou `emailaddress`, `mail`). O UPN só vira e-mail quando não é de um domínio interno (`InternalDomain`: `.intra`, `.local`, `.lan`, `.corp`…).
- As declarações do token valem sempre primeiro. Se faltar o nome ou o e-mail, `adProfile` usa a conexão do AD (mesmo com o login pelo AD desligado) e `directory.Profile` procura o usuário pelo login/UPN com a conta de consulta (`displayName`, `givenName`, `sn`, `mail`), com limite de 8 s; sem AD ou sem resposta, o login segue sem esses dados.

## Pasta do acesso SFTP (0.0.54, por acesso desde a 0.0.55)

- No cadastro do SFTP, depois do login e da impressão digital confirmada, `POST /api/destinations/browse` monta a configuração como o teste (`composeTest`) e pede ao agente a RPC `dest_folders`, que já existia: os agentes atuais servem, sem atualização.
- A pasta escolhida passa pelo teste de gravação (`dest_test`: grava, renomeia, relê, lista e apaga) e fica em `Access.Folder`, cifrada junto das credenciais do acesso: cada usuário do mesmo servidor tem a sua. `netdest.Join` junta a pasta do acesso com a pasta base do job por `JoinBase`: a do job fica dentro da do acesso; começando por `/`, vale a do job (jobs antigos não mudam).
- Na 0.0.54 a pasta ficava no equipamento (`BasePath`). Ao iniciar, `cloudmgr.MoveSFTPFolders` passa essa pasta para os acessos sem pasta e a tira do equipamento; enquanto isso, `Join` usa a do equipamento quando o acesso não tem a sua.
- Trocar só a pasta de um acesso manda o acesso com a senha vazia (mantém a atual), como na troca de usuário. A navegação manda o acesso com `folder` vazio, para o caminho navegado não ficar dentro da pasta atual.
- O **Testar** de um acesso SFTP salvo grava na pasta dele, em vez de só fazer o login.

## DEFINER no teste de restauração (0.0.56)

- O servidor descartável do teste nasce só com o `root`. Antes de restaurar cada dump de MySQL/MariaDB, `dbdump.definers` lê em fluxo (blocos de 1 MiB, com sobreposição) as contas `DEFINER=` do arquivo e `createDefiners` as cria nele com senha aleatória e todos os privilégios. Sem isso, uma view `SQL SECURITY DEFINER` que lê outra view falha com o erro 1449.
- Só vale para o servidor descartável: `RestoreInto` (restauração num servidor de verdade) não cria contas.

## Restaurar com outro nome, com views de outros usuários (0.0.57)

- `RestoreInto` com outro nome passa o dump por `renameMySQLDump`, que, além de trocar o nome nas linhas `CREATE DATABASE`/`USE`, troca o primeiro `DEFINER=` das linhas de definição (começando por `/*!` ou `CREATE `: views, triggers, rotinas e eventos) por `DEFINER=CURRENT_USER`. Linhas de dados (`INSERT`) nunca são tocadas. Com o mesmo nome, nada muda.

## Visual dos e-mails e PDFs (0.0.57)

- **Fontes:** `internal/report/fonts.go` embute Inter Regular, SemiBold e Bold (`assets/fonts`, SIL OFL 1.1, licença em `OFL.txt`) e usa a Go Mono para o log. No PDF entram com `AddUTF8FontFromBytes` (só os glifos usados vão para o arquivo); o estilo `"B"` de `doc.text` é a SemiBold e `"X"` a Bold.
- **E-mail:** topo claro (faixa de 4 px da cor primária, logo e nome), bloco de estado com símbolo (`shellKind`), indicadores em cartões de fundo suave, log em painel escuro (`logBg`/`logInk`, as mesmas cores do PDF) e botão para o sistema. Continua em tabelas com CSS inline, para os clientes de e-mail.
- **Prévia:** `REPORT_OUT=<pasta> go test -run PDFA4 ./internal/report` grava os HTML, PDFs e gráficos de exemplo.

## Agente para Windows (0.0.91)
- **Um agente só:** o mesmo código do agente Linux, compilado para Windows (`GOOS=windows`, sem CGO). O que muda fica em arquivos `_windows.go`/`_unix.go`: espaço em disco (`internal/diskspace`, `GetDiskFreeSpaceEx`), identidade dos arquivos (`sysfile_*.go`: no Windows, sem inode nem dono numérico, o incremental usa tamanho, data de modificação e data de criação), processo vivo, caminhos (`hostfs_*.go`) e cópias de sombra (`vss_*.go`).
- **Caminhos lógicos:** o agente fala sempre em caminhos com `/`, e no Windows a unidade é a primeira parte: `C:\Users\ana` ↔ `/C/Users/ana`, e `/` é a lista das unidades. O Server, o catálogo, as exclusões e o tar (`C/Users/ana/...`) não precisam saber do Windows; o painel só mostra os caminhos com `C:\` e converte o que a pessoa digita. `rootJoin` traduz um caminho lógico para o do sistema (e para o dispositivo da cópia de sombra durante o backup); `openLogical` abre o `os.Root` da unidade certa para a navegação e a medição de pastas.
- **Cópia de sombra:** no início de um backup de arquivos (tar ou pasta), `sourceBase` cria uma cópia por unidade das origens (`Win32_ShadowCopy.Create` pelo PowerShell, contexto `ClientAccessible`) e devolve a base `vss:<chave>`; `rootJoin` lê de `\\?\GLOBALROOT\Device\HarddiskVolumeShadowCopyN\...`. As pastas do próprio agente são reconhecidas pela pasta de verdade (`liveBase`), já que a cópia tem outra identidade. Os IDs ficam em `sombras.txt` na pasta de dados até serem apagados, e o agente apaga os que sobrarem quando volta de uma queda.
- **Serviço e instalador:** o agente roda como serviço (`golang.org/x/sys/windows/svc`) e ganha os comandos `servico`, `firewall` e `configurar`, usados pelo instalador (Inno Setup 6, `packaging/windows`, gerado no `windows-latest` do GitHub Actions; o CI instala, atualiza, derruba o processo e desinstala a cada mudança). O ícone da bandeja (`cmd/coruja-bandeja`, `fyne.io/systray`) lê o estado que o serviço grava a cada 3 s em `ProgramData\Coruja Backup\Estado\agente.json`; o serviço o abre na sessão de cada usuário logado quando inicia (`WTSQueryUserToken` + `CreateProcessAsUser`), para ele voltar sozinho depois de uma atualização.
- **Fora desta versão:** bancos de dados instalados no Windows (chegaram na 0.0.92), assinatura digital do instalador e ARM64.

## Bancos de dados no Windows (0.0.92)
- **SQL Server:** motor `sqlserver` em `internal/dbdump` (`sqlserver.go`, com a parte do Windows em `sqlserver_windows.go`; nos outros sistemas, um esqueleto que recusa). O driver é o `github.com/microsoft/go-mssqldb`, importado só nos arquivos `_windows.go`, para o Server e o agente Linux não o carregarem. O modo `local` (só do SQL Server) usa um `Runner` que não executa nada (`sqlRunner`): o motor fala direto com a instância. Conexão: `sqlserver://localhost/INSTÂNCIA?protocol=lpc` (memória compartilhada) ou `127.0.0.1:porta` com `encrypt=true` e `TrustServerCertificate=true`; sem usuário, o login integrado (SSPI) com a conta do processo.
- **Backup em arquivo:** o SQL Server não manda o backup para um programa, e sim para um arquivo; por isso o motor implementa `fileDumper` (`dumpFile`), e `Run` grava o `.bak` na pasta de trabalho em vez de ler a saída de um comando. Antes, `grantDir` dá à conta do serviço da instância (o SID do serviço e a conta de `sys.dm_server_services`) acesso à pasta temporária. `BACKUP DATABASE ... WITH COPY_ONLY, CHECKSUM, INIT, FORMAT`, o andamento por `percent_complete` em `sys.dm_exec_requests` e `RESTORE VERIFYONLY ... WITH CHECKSUM` no fim. `check` confere a assinatura `TAPE` do formato MTF.
- **Restauração:** o motor implementa `intoRestorer`: `RESTORE FILELISTONLY` lê os arquivos lógicos, que são movidos (`MOVE`) para arquivos novos na pasta de dados e de log da instância (`InstanceDefaultDataPath`; antes do 2012, a pasta do `master`), `RECOVERY, CHECKSUM`, e `REPLACE` com `SINGLE_USER`/`MULTI_USER` em volta ao sobrescrever. Depois, avisa dos usuários do banco sem login na instância.
- **Teste de restauração sem Docker:** `RestoreTestSameServer` (em `restoreinto.go`) restaura cada banco do backup num banco `coruja_teste_<aleatório>` da própria instância, compara o número de tabelas com a origem e o apaga (`DropDatabase`). O agente o usa no SQL Server e em qualquer banco de um agente Windows, que não tem Docker para o contêiner descartável.
- **Programas dos bancos no Windows:** o `LocalRunner` no Windows (`runner_windows.go`) não tem `sh`: ele interpreta o mesmo comando que o Linux receberia (`localCommand`), troca os marcadores de usuário e senha pelas variáveis de ambiente e procura o programa no `PATH` e nas pastas de instalação conhecidas (`findTool`, a versão mais nova primeiro).
- **Server:** `buildDB` aceita o motor `sqlserver` só no modo `local` (o `host` é o nome da instância, normalizado: `.\sqlexpress` → `SQLEXPRESS`, `MSSQLSERVER` → vazio). `dbOnAgent` recusa o SQL Server num agente que não é Windows, o modo contêiner num agente Windows e bancos num agente Windows anterior à 0.0.92, nos jobs, no teste de conexão e na restauração.

