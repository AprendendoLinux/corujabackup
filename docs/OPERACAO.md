# Operação

## O que fazer backup do próprio Server
O Coruja Backup guarda tudo no MySQL e em **uma pasta** (`/data`, no servidor `/srv/coruja-server/data`). Faça backup dos dois — e guarde o segundo **separado**:

| O quê | Por quê | Como |
| :--- | :--- | :--- |
| **Banco MySQL** (`corujabackup`) | usuários, jobs, histórico, regras | `docker exec corujabackup-db sh -c 'mysqldump -uroot --single-transaction corujabackup' > coruja.sql` (ou o próprio Coruja Backup, num job de banco!) |
| **Pasta `/data`** (`/srv/coruja-server/data`) | `secret.key` (chave que cifra os tokens de nuvem, as senhas de SMTP, Telegram, bancos e storages e as configurações do Active Directory e do login federado) e o certificado do canal dos agentes | copie `secrets/secret.key` e `tls/` para um local seguro |

> ⚠️ **Sem o `secret.key` os dados cifrados do banco ficam ilegíveis** (nuvens, remetentes, senhas de bancos e storages, a conexão do AD e os provedores do login federado precisariam ser recadastrados).
> Sem o certificado em `tls/`, os agentes recusam o Server (a impressão digital muda) e precisam ser matriculados de novo (com agentes 0.0.59, basta entregar a cada um o token de um agente novo: ele se matricula sozinho).
> O Server avisa no log, ao iniciar, se a chave atual não abre o que está guardado.

### Recuperação de desastre
1. Suba o MySQL e restaure o dump. 2. Restaure a pasta `/data` (ou ao menos `secret.key` e `tls/`). 3. Suba o Server (mesma versão ou mais nova).
Os agentes reconectam sozinhos e entregam o que ficou na fila local.


### Servidor perdido (0.0.65)

Se um servidor com agente se perdeu, os backups dele que estão num storage são restaurados por **outro servidor** na página **Restaurar** (só administradores; o agente que restaura precisa estar na 0.0.65):

1. Escolha o servidor perdido e o item. Com ele desconectado, aparece **"Ler e restaurar por"**: escolha um servidor conectado.
2. O escolhido busca o backup no storage, confere o SHA-256 e monta a lista de arquivos (num incremental, lendo o full e cada incremental da cadeia). A lista fica guardada no agente dele; o arquivo trazido do storage é usado durante a ação, em `restaurar-de-outros/job-<id>` na pasta de backups do agente.
3. Arquivos: pasta de restauração, pasta escolhida ou os mesmos caminhos do original. Bancos: um servidor de banco existente, um contêiner novo (fica rodando, com volume `<nome>-dados` e reinício automático) ou só os dumps.

O acesso ao storage é autorizado pelo Server, na memória, só para aquele job e por 24 horas; nada é gravado no agente. Num storage de rede, libere o acesso do outro servidor (exportação NFS, firewall, usuário do SFTP/SMB).
### MikroTik: restaurar no equipamento (0.0.65)

Em **Restaurar**, escolha o roteador e o backup. "Restaurar no equipamento…" (só administradores):

- **Carregar o .backup**: `/system backup load`. Volta tudo, com usuários e senhas; só no mesmo modelo; o roteador reinicia. A senha é a do .backup definida no job (ou outra, informada na hora).
- **Zerar e aplicar o .rsc**: `/system reset-configuration no-defaults=yes run-after-reset=...`. O Coruja envia dois arquivos: um script mínimo, que recria o usuário do job (no grupo `full`), roda o export com `/import` e devolve o usuário ao grupo original; e o export, com cada comando protegido (o que o roteador recusar vai para o log como `coruja-restaurar: comando N falhou` e o resto segue). O usuário do backup normalmente não pode zerar (precisa de `reboot`, `write` e `policy`): informe o admin só para a restauração.
- **Importar por cima**: `/import`, para um roteador já zerado.

O agente espera o roteador voltar (até 10 minutos), confere a identidade e lê a chave SSH; se a do roteador do job mudou, o job é atualizado com ela (log da restauração e auditoria `job.mikrotik_key`). Os arquivos enviados ficam em `flash/` quando o modelo tem essa pasta.

### Restaurações no Histórico (0.0.65)

Cada restauração tem registro próprio (tabelas `restores` e `restore_logs`), com o andamento informado pelo agente a cada 2 segundos. Uma restauração sem notícia do agente por 10 minutos (agente reiniciado, canal caído) é dada como falha. Os registros seguem a mesma limpeza do histórico de backups.

## Aplicativo OAuth padrão (mantenedores e forks)

As imagens oficiais embutem o aplicativo do Google do projeto: o ID do cliente é público (`internal/cloud/defaults.go`) e o **segredo é injetado só na compilação**, a partir do segredo `GOOGLE_CLIENT_SECRET` do GitHub Actions (ou `GOOGLE_CLIENT_SECRET_FILE` no `scripts/release.sh`). Esse segredo é o de um aplicativo do tipo "TVs e dispositivos de entrada limitada", que o Google documenta como não confidencial, mas ele **fica visível no binário**. Compilações sem o segredo (desenvolvimento, forks) simplesmente não oferecem o modo padrão e pedem o Client ID, como antes. Contas conectadas no modo padrão não gravam credenciais; se o segredo mudar, basta atualizar a imagem.

Enquanto a marca do aplicativo não estiver verificada pelo Google, o app aceita até 100 usuários no total.

## Migração para a 0.0.17 (o Server conecta nos agentes)
Os agentes já matriculados **não precisam de token novo**: a credencial e o certificado fixado continuam valendo.
1. Atualize o Server. A porta dos agentes no compose do Server deixa de ser usada (pode remover o `8443`).
2. Em cada agente: imagem `0.0.17` ou mais nova, troque `CORUJA_SERVER` por `ports: ["23847:23847"]` e recrie o contêiner **mantendo o volume de dados**.
3. Na interface, em **Agentes**, use o ícone de endereço para informar o **IP e a porta** de cada agente. O Server conecta em poucos segundos.

## Atualização
```bash
docker compose -f docker-compose.server.yml pull && docker compose -f docker-compose.server.yml up -d
```
- Faça o backup do banco antes. As migrações são automáticas e **só avançam**: o Server recusa iniciar com um banco migrado por versão **mais nova** (para voltar, restaure o dump).
- Atualize o Server **antes** dos agentes. Agentes antigos continuam funcionando com Server mais novo dentro da mesma série `0.0.x`; confira o [CHANGELOG](../CHANGELOG.md).
- As imagens oferecidas no cadastro e nos modelos de `deploy/` usam a tag `:latest`, que sempre aponta para a versão mais nova: para atualizar, basta baixar a imagem de novo e recriar o contêiner, sem editar a stack. Prefere controlar a versão? Use a tag da versão (`corujabackup-agent:0.0.59`, por exemplo), também publicada a cada release.
- **Fora do horário dos backups:** um backup que estiver rodando no agente durante a troca é interrompido e fica no histórico como perdido.
- Agentes em Docker: `docker compose pull && docker compose up -d` na pasta da stack, ou, no Portainer, **Update the stack** com **Re-pull image and redeploy** ligado. Com `docker run`: `docker pull ghcr.io/aprendendolinux/corujabackup-agent:latest`, `docker rm -f corujabackup-agent` e o mesmo `docker run` da instalação (a matrícula fica em `/srv/coruja-agente`; o `CORUJA_TOKEN` antigo pode continuar, o agente sabe que ele já foi usado).
- **Stack antiga com a versão na tag** (`corujabackup-agent:0.0.57`, por exemplo) fica presa nela: troque por `:latest` uma vez, com `sed -i 's/\(corujabackup-[a-z]*\):[0-9][0-9.]*/\1:latest/' docker-compose.yml` ou no editor da stack do Portainer, e recrie com a imagem baixada de novo.
- **Conferir a versão:** a página **Agentes** mostra a de cada agente e o rodapé a do Server; `docker exec corujabackup-agent coruja-agent -version` (Docker), `coruja-agent -version` (pacote) e `curl -s http://SEU_IP:8080/api/health` (Server).
- **Atualizar sem derrubar backup (agente 0.0.72):** com um backup, uma restauração ou outra ação em andamento, o agente mantém o arquivo `ocupado` (com o PID) na pasta de dados, e `coruja-agent ocupado` sai com o código 75. O pacote `.deb`/`.rpm` usa isso: instala a versão nova sem reiniciar o agente ocupado, que passa sozinho para ela quando termina (o journal mostra "versão nova do agente instalada"). Vale também para atualizações automáticas (Ansible, `dnf upgrade`, `unattended-upgrades`). No Docker, as stacks trazem a etiqueta de pré-atualização do Watchtower, que pula a atualização enquanto o agente está ocupado; para ela valer, o Watchtower precisa rodar com `WATCHTOWER_LIFECYCLE_HOOKS=true`. A atualização do pacote **para** a 0.0.72 ainda reinicia na hora (o agente antigo não sabe adiar): faça-a com o agente livre.
- **Backup em pasta interrompido (agente 0.0.72):** se o agente parar no meio de um backup em pasta (reinício, queda da máquina), a pasta provisória (`….coruja-part`) fica no storage e a execução seguinte **continua dela**: aproveita o que já foi gravado e não mudou na origem desde o início da interrompida (conferido pelo SHA-256), regrava o resto e retira o que saiu da origem. Uma execução que falha com mais de 1 GiB gravado também deixa a pasta para a próxima continuar. Ao parar um backup no painel (0.0.98), você escolhe: **manter** o que já foi copiado (a pasta fica e a próxima execução continua dela) ou **excluir** (a pasta é apagada).
- **Voltar para uma versão anterior:** use a tag da versão (`corujabackup-agent:0.0.58`) ou o pacote pelo nome (`coruja-agent=0.0.58-1` no apt, `coruja-agent-0.0.58` no yum). O Server só volta junto com o dump do banco feito antes da atualização.
- **Agente 0.0.49:** o retrato do incremental e os catálogos passam a ser gravados num formato binário compacto. Os gravados antes continuam valendo: a atualização **não** força um backup full e os backups antigos continuam navegáveis. Já **voltar** o agente para uma versão anterior faz o próximo backup de cada job incremental ser full (o agente antigo não lê o formato novo); os backups em pasta não são afetados. Agentes do pacote `.deb`/`.rpm`: `sudo apt update && sudo apt install --only-upgrade coruja-agent` ou `sudo yum clean expire-cache && sudo yum update -y coruja-agent` (o `clean expire-cache` faz o `yum` buscar a lista de pacotes de novo; sem ele, a versão nova pode demorar horas para aparecer).

## Recuperação de acesso (perdi a senha ou o autenticador)
Com acesso ao servidor onde o Server roda:
```bash
docker exec -it corujabackup-server coruja-server admin reset-password -user henrique -disable-2fa
docker exec -it corujabackup-server coruja-server admin create-admin -user novo.admin
```
A nova senha é lida do terminal (ou de `CORUJA_NEW_PASSWORD`). Todas as sessões do usuário são encerradas e a ação vai para a auditoria.

## Jobs com várias etapas
Um job com várias etapas junta, numa só agenda, o que normalmente seriam vários jobs: pastas e arquivos, bancos de dados (em contêiner ou na rede) e roteadores MikroTik. Crie em **Jobs › Novo job** e escolha **Várias etapas** no tipo.

- **Ordem:** as etapas rodam em sequência, na ordem da lista (use as setas para reordenar). Uma etapa que falha não impede as seguintes; o job termina com o pior estado entre elas.
- **O que é de cada etapa:** a origem (pastas, banco ou roteador), o arquivo de backup (`<job>-<etapa>-…`), a cadeia de incrementais, o catálogo, o histórico e a restauração. Na página **Restaurar**, cada etapa aparece como `Job - Etapa`.
- **O que é do job:** nome, agente, agenda, tipo de backup (full/incremental, para as etapas de arquivos), formato, a pasta do backup local e quantas cópias ficam no agente, e os avisos. "Executar agora" roda todas as etapas.

### Onde cada etapa grava (0.0.58)
O editor de um job com várias etapas tem três passos para isso (desde a 0.0.59; antes, tudo ficava no passo **Storage**):

1. **Storage**: o **storage padrão das etapas**, com pasta e retenção. Vale para toda etapa que não tem storage próprio. Pode ser "Nenhum", se cada etapa tiver o seu.
2. **Por etapa**: uma linha por etapa, com o seletor **Padrão / Outro / Nenhum** (o botão **Todas no padrão** desfaz as escolhas):
   - **Padrão**: grava no storage padrão, na mesma pasta e com a mesma retenção;
   - **Outro**: abre, logo abaixo da etapa, os campos do storage da etapa (storage, acesso, compartilhamento ou bucket, pasta e retenção). A pasta automática é a mesma do job (`Coruja Backup/<agente>/<job>`): os arquivos de cada etapa têm nomes próprios e não se misturam;
   - **Nenhum**: o backup da etapa fica só no agente. Nesse caso, no passo **Cópia local**, mantenha pelo menos 1 cópia (com 0, o backup seria apagado logo depois de gerado, e o editor não deixa salvar).
3. **Outras cópias** (opcional): as cópias em outros storages. Cada cópia tem **Etapas copiadas**. **Todas** vale para todas as etapas que podem ter cópia, inclusive as que forem criadas depois; desmarque **Todas** para escolher etapas específicas.

Tudo no mesmo lugar? Deixe todas as etapas no **Padrão**: é exatamente o comportamento de antes da 0.0.58, e os jobs existentes continuam assim.

**Exemplo:** um job "Servidor web" com as etapas Arquivos (o site), Banco (MySQL) e Configurações (`/etc`):

| Etapa | Storage | Cópia no Dropbox |
| :--- | :--- | :--- |
| Arquivos | Padrão (NAS da matriz), 4 semanas | sim |
| Banco | Outro: Google Drive, `Backups/Bancos`, 30 dias | sim |
| Configurações | Nenhum: só no agente (as 7 últimas) | não (não tem storage) |

**No Histórico (0.0.80)**, a linha de um job com várias etapas mostra, na coluna **Storage**, onde as etapas guardaram o backup. A execução do job principal só agrupa as etapas e não envia nada sozinha. Por exemplo:
- "☁ nas-cpd › /volume1/backup-tokio · todas as 6 etapas conferidas";
- "envio falhou em 1 de 6 etapas", em vermelho;
- "N storages", quando as etapas vão para lugares diferentes;
- "· 1 só no agente", para as etapas sem storage.

Também aparecem as cópias em outros storages. O detalhe da execução traz a mesma informação na linha **Storage das etapas**. "Só no agente" na linha do job aparece apenas quando nenhuma etapa tem storage.

**Regras que o editor e o Server conferem:**
- uma etapa só pode ter cópia se tiver storage, no formato `.tar.gz` e sem a gravação direta (a cópia sai do arquivo gerado no agente, depois do envio ao storage da etapa);
- uma cópia não pode gravar no mesmo lugar (storage, local e pasta) que o storage de uma etapa que ela copia, nem no mesmo lugar de outra cópia;
- trocar o storage padrão leva junto só as etapas no padrão; as com storage próprio ficam como estão;
- remover uma etapa remove também as cópias que eram só dela (as de **Todas** continuam);
- o formato em pasta não vale nas nuvens: uma etapa de arquivos em pasta com storage próprio precisa de um storage de rede ou de uma pasta local.

Os agentes não precisam de atualização para isso: cada etapa já ia ao agente como um job completo, com o próprio storage e as próprias cópias.

## Remetentes (e-mail e Telegram)

Em **Notificações › Remetentes** ficam os servidores de e-mail (SMTP) e os bots do Telegram do sistema. Desde a 0.0.83 podem ser **vários** de cada tipo, cada um com um nome (ex.: "SMTP principal", "SMTP do Cliente A"):

- **E-mail:** servidor, porta (587 STARTTLS, 465 SSL/TLS, 25 ou outra), segurança, autenticação (usuário e senha, ou nenhuma para relay interno), remetente, nome de exibição e **Responder para** (Reply-To). **Enviar e-mail de teste** manda uma mensagem ao endereço escolhido, antes de salvar ou num remetente já salvo.
- **Telegram:** o nome e o token do bot (crie com o @BotFather), com **Testar o token**. Quem recebe fica em **Destinatários**.
- **Padrão:** um remetente de cada tipo é o **padrão** (o primeiro cadastrado; **Tornar padrão** troca). Ele manda para os destinatários que não escolheram outro e, no e-mail, envia os códigos da verificação em duas etapas. Cada cartão mostra para quais destinatários o remetente envia.
- **Por destinatário:** no cadastro do destinatário, **Enviar e-mail por** e **Enviar Telegram por** escolhem o remetente (aparecem quando há mais de um do tipo). "Padrão (nome)" acompanha o padrão, se ele mudar. Um bot novo só fala com quem já mandou uma mensagem (`/start`) a ele; num grupo, o bot precisa estar no grupo. Se o remetente escolhido deixar de existir, o envio vai pelo padrão.
- **Excluir:** um remetente escolhido por algum destinatário não pode ser excluído (a tela diz quais o usam). O padrão só sai depois de outro virar o padrão, ou se for o único do tipo.
- Na atualização para a 0.0.83, o SMTP e o bot que já estavam configurados viram os padrões ("SMTP principal" e "Bot principal"), sozinhos, e todos os destinatários continuam recebendo por eles. O padrão continua gravado também no formato antigo, então voltar para a 0.0.82 segue enviando (pelo padrão).
- Senha e token ficam cifrados no banco e nunca voltam para a tela (campo vazio = manter).
- Em **Destinatários** (0.0.52) fica quem recebe: cada destinatário (pessoa, equipe, cliente ou grupo) tem um nome e, juntos no mesmo cadastro, os **e-mails** e/ou os **IDs do Telegram** dele (pessoa: o ID que o @userinfobot mostra, depois de mandar uma mensagem ao bot; grupo: ID negativo, com o bot no grupo; canal: o @). **Testar os IDs do Telegram** manda uma mensagem a cada ID antes de salvar, e **Enviar teste** manda um relatório de exemplo pelo e-mail e pelo Telegram do destinatário. O job, os resumos e o sino das máquinas escolhem destinatários; cada um recebe por tudo o que tem cadastrado. Se só um dos caminhos falhar, o envio fica anotado no histórico e não se repete (não duplica no que chegou).
- Na atualização para a 0.0.52, as listas de e-mail e de Telegram viram destinatários sozinhas, com os mesmos nomes, e cada destinatário que estava no bot vira um destinatário próprio (se nenhum outro já tiver o mesmo ID). A estratégia, os jobs e os agentes continuam escolhendo os mesmos.
- Na atualização para a 0.0.43, os canais antigos (cada um com o próprio SMTP ou token) passam sozinhos para esse modelo: o primeiro SMTP vira o remetente e o primeiro token vira o bot, com os chats como destinatários.

## Avisos e resumos (0.0.85)

Os avisos ficam em três lugares, cada um com uma função:

- **O aviso de cada execução fica no job** (editor do job, etapa **Revisão**, "Avisos de cada execução"): os destinatários que recebem e, para cada um, **Falhas** (inclui backups perdidos), **Avisos** e/ou **Sucessos**, mais os anexos do e-mail. O e-mail é um relatório para o cliente final (0.0.68), sem linhas de log: o resultado, os números, **o que foi garantido** (integridade, bancos salvos, teste de restauração, guardado fora do servidor, cópias), a linha do tempo e a tabela das etapas, **cada banco de dados**, as pastas, o **roteador MikroTik** e os últimos 14 backups do job; numa falha, o motivo e o que fazer. Se marcados, os anexos: o mesmo **relatório em PDF** e o **log completo** (`.log`). As etapas de um job com várias etapas não avisam sozinhas: o aviso é o do job principal. **Aplicar estes avisos a todos os jobs do agente** copia o ajuste para os outros jobs da mesma máquina. Um job novo começa sem destinatário (a tela avisa que ninguém será avisado), e quem é marcado começa com falhas e avisos. **Não avisar** deixa o job sem aviso a cada execução (ele continua nos resumos).
  - **No Telegram (0.0.78)**, o aviso é curto e sem caminhos:
    ```
    ✅ Coruja Backup: o backup full do job storage3 terminou com sucesso.
    Fim: hoje 04:31 · duração 20h 29min
    Salvo: 764.5 GiB · 547.782 itens · média de 10.6 MiB/s
    ✔ Storage nas-cpd: relido e conferido pelo SHA-256

    Próximo: incremental amanhã às 00:01
    ```
    - **A conferência no storage**, numa linha: relido e conferido pelo SHA-256, ou pelo tamanho (conferência rápida). Também pode aparecer "o envio falhou" ou, num job sem storage, "guardado e conferido no agente". As cópias em outros storages ganham uma linha própria ("Cópias: 2 de 2 conferidas"), e um job com etapas mostra se todas foram conferidas.
    - **A média** é a velocidade do backup inteiro (dados de origem ÷ duração): mostra na hora se ele andou no ritmo de sempre.
    - **A próxima execução** vem da agenda do job, com o tipo previsto (full no dia do full, incremental nos outros). Não aparece num job sem agenda, desligado ou com o agente pausado. É uma previsão: o agente faz um full fora do dia marcado se as origens mudarem ou se o último full tiver 7 dias ou mais.
    - **Numa falha:** "Feito até parar" com o que chegou a ser feito (ou "Gerado", quando o backup ficou pronto e o que falhou foi o envio), o motivo e **o que fazer**.
    - O agente aparece numa linha própria só quando tem nome diferente do job. O caminho, o nome da pasta ou do arquivo e o log ficam no detalhe da execução, no Histórico (o link vai no fim da mensagem).
- **Os responsáveis por cada máquina** ficam no sino: em **Agentes**, o sino de cada agente; em **Jobs**, o sino de cada roteador MikroTik com backup individual (o roteador que é etapa de um job segue o agente do job). Os responsáveis recebem o aviso quando o agente fica **offline** (15 minutos sem sinal) e quando ele **volta** (com quanto tempo ficou fora), e têm aquela máquina nos **resumos** deles. Uma máquina pode ter vários responsáveis. Dá para marcar tudo de uma vez pelo destinatário, em **Responsável por**. A tabela de Agentes mostra **🔕 sem responsável** nas máquinas sem ninguém (e o mesmo nos roteadores, em Jobs). O sino também tem **Avisar quando este agente ficar offline**: desmarque numa máquina desligada de propósito.
- **Resumos consolidados** ficam em **Notificações › Resumos**. Cada resumo tem nome, frequência (**diário**, em um ou mais horários; **semanal**, no dia da semana e no horário; **mensal**, num dia de 1 a 28 ou no **último dia do mês**), fuso, espera pelos jobs em andamento (até 240 minutos), "só quando houver problema", anexos e **Enviar para**. **Cada destinatário recebe o próprio resumo, só com os agentes e os roteadores de que é responsável**; quem não é responsável por nada não recebe (o cartão avisa). O diário vai do horário anterior até o atual (com 07:00 e 19:00, o das 07:00 traz o que rodou desde as 19:00 da véspera; com um horário só, as 24 horas anteriores); o semanal traz os 7 dias anteriores; o mensal, desde o envio do mês anterior. O e-mail do diário traz o resultado geral, os números, o que precisa de atenção, o que foi garantido, o panorama (um backup por linha) e o detalhe de cada backup, mais o gráfico dos últimos dias. O do semanal e do mensal traz **uma linha por backup** (quantas vezes rodou, problemas, quanto salvou e a última execução), o gráfico do período e o detalhe só do que não deu certo; o PDF traz todas as execuções. Num resumo muito grande, para o Gmail não cortar o e-mail, os bancos sem ressalva aparecem só pelo nome. Anexos: o **relatório completo em PDF** e os **logs das execuções** num `.zip`. No Telegram vão os números, o status geral e só os jobs que precisam de atenção.
  - **Sempre completo:** o resumo traz todos os backups das máquinas do destinatário, com sucessos, avisos e falhas, mesmo que ele também receba o aviso de cada execução no job. O resumo não muda os avisos dos jobs (0.0.86).

**Atualização para a 0.0.85 (sem nada a fazer):** na primeira subida, o que a antiga Estratégia fazia passa para o modelo novo, sem ninguém perder aviso e sem aviso em dobro:
- cada job que seguia a estratégia ganha uma cópia explícita dela (os destinatários e os eventos do "a cada job", com os anexos); um job personalizado fica como estava; um job em "não avisar" continua sem ninguém;
- os destinatários do sino de um agente que recebiam falhas, avisos ou sucessos passam a estar nos jobs daquele agente, com os mesmos eventos;
- os destinatários do "agente offline" da estratégia viram responsáveis por todas as máquinas (os agentes e os roteadores MikroTik com backup individual); os do sino continuam responsáveis;
- os destinatários de um resumo viram responsáveis pelo que ele cobria (o de todos os servidores: todos os agentes e os roteadores), para o resumo deles continuar trazendo o mesmo. Depois, é só desmarcar o que não for de cada um.

## Equipes (0.0.87)

Para separar quem cuida de quê, sem nada em comum entre as equipes (por exemplo, uma equipe por filial ou por cliente), crie equipes em **Usuários › Equipes**:

- **Agentes:** cada agente fica em uma equipe só. Os jobs, o histórico e as restaurações dele vão junto.
- **Storages:** cada storage fica em uma equipe só, e a equipe vê e usa só os seus. Se um job dos agentes da equipe grava num storage de outra (ou sem equipe), a tela da equipe avisa: marque o storage na equipe ou mude o storage do job.

Nada é compartilhado entre equipes: pôr um agente ou um storage numa equipe o tira da outra.
- **Pessoas:** operadores e usuários somente leitura. O perfil continua o de cada um.

Quem é marcado em **Pessoas** numa equipe passa a ver **só as equipes de que faz parte** (desde a 0.0.89; antes, era preciso mudar também a coluna **Equipes** da lista de Usuários). Um usuário criado e ainda fora de qualquer equipe vê tudo (**Todas as equipes**, o padrão), e a coluna **Equipes** da lista de Usuários continua servindo para mudar isso à mão. O administrador sempre vê tudo e é o único com as telas de administração.

Para quem só vê as suas equipes:
- **Listas e painel:** mostram só o que é delas, assim como o relatório em PDF.
- **Itens de fora:** um agente, job, execução, restauração ou storage de outra equipe responde como se não existisse.
- **Jobs:** um job só pode usar agentes e storages das suas equipes, inclusive nas cópias e nas etapas.
- **Agentes novos:** nascem na equipe de quem os cadastrou. Quem é de várias equipes escolhe uma no **Novo agente**.

Mover um agente de equipe (botão de equipe em **Agentes**) leva junto os jobs e o histórico dele. Excluir uma equipe deixa os agentes dela sem equipe, e eles passam a ser vistos só por quem vê todas. Nenhum backup é apagado.

**Pelos grupos (0.0.88):** quem entra pelo Active Directory ou pelo login da empresa recebe as equipes pelas **permissões**, como o perfil. Em **Usuários › Active Directory** (ou no provedor de OAuth / OpenID Connect), clique nas equipes embaixo de cada permissão e escolha **Todas as equipes** ou as equipes daquele grupo. Quem casar com mais de uma permissão vê a soma das equipes delas. Vale no próximo login. As permissões que já existiam ficam em **Todas as equipes** até você mudar.

**Notificações por equipe (0.0.90):** o operador vê **Notificações** com os remetentes, destinatários e resumos da equipe dele, e cuida dos responsáveis (o sino em Agentes e em Jobs) e dos avisos de cada job. A equipe sem servidor SMTP ou bot próprio manda pelo padrão do sistema, sem ver a configuração dele. O administrador vê tudo, com a equipe de cada item, e escolhe a equipe (ou nenhuma, do sistema) ao cadastrar. O que existia antes fica no sistema. Um destinatário de equipe só serve às máquinas e aos jobs dela; ao mudar um agente de equipe, os responsáveis e os avisos da equipe antiga saem dele. Excluir a equipe exclui as notificações dela.

**O operador cadastra storages (0.0.88):** em **Storages**, o operador também usa **+ Novo storage**, e o storage nasce na equipe dele. Quem é de várias equipes escolhe uma antes; o administrador escolhe qualquer uma ou nenhuma, e muda depois pelo botão de equipe. O operador cadastra e muda os acessos, testa, reautoriza e exclui só os storages da própria equipe.

## Monitoramento
- **Métricas Prometheus**: em **Segurança**, gere o token e use o trecho de `prometheus.yml` mostrado. Principais séries:
  `coruja_agents{state}`, `coruja_job_last_run_ok{job,agent,status}`, `coruja_job_last_run_timestamp_seconds`, `coruja_runs_24h{status}`,
  `coruja_cloud_quota_bytes`, `coruja_cloud_up`, `coruja_notifications{status}`. Alerta sugerido: `time() - coruja_job_last_run_timestamp_seconds > 90000`.
- **Saúde**: `GET /api/health` (usado pelo `HEALTHCHECK` da imagem).
- **Logs**: `docker logs corujabackup-server` / `corujabackup-agent` (texto estruturado; nunca contêm senhas ou tokens).
- **Auditoria**: página Auditoria (exporta CSV). Histórico de execuções: 400 dias; envios de notificação: 90 dias.

## Dimensionamento
- Server: ~100 MB de RAM; o MySQL é leve (centenas de jobs). O envio à nuvem **não** passa pelo Server.
- Agente: ~30 MB de RAM parado; um backup por vez por agente. Espaço local: o tamanho de uma cópia + o que for mantido (`cópias locais`); use `0` com nuvem para apagar após o envio.
- Durante um backup de arquivos, o agente usa:
  - **CPU:** metade dos núcleos (de 1 a 8), ajustável com `CORUJA_THREADS`.
  - **Memória:** ~100 MB, mais ~0,4 KB por arquivo da origem no pico de um incremental (o retrato anterior e o novo; 0.0.49). 1 milhão de arquivos ≈ 450 MB. No envio, conte também até 64 MiB por pedaço para as nuvens ou 128 MiB de partes para o S3.

## Andamento e falhas (0.0.60)
Cada execução mostra a fase em curso com barra, percentual, quantidade feita, velocidade e tempo restante (no Histórico e na lista de Jobs). No detalhe da execução, os dados aparecem **enquanto ela roda** (0.0.77): a duração corre na tela, o copiado, o gravado e os itens acompanham o andamento, e o tipo (full ou incremental) e o nome do arquivo ou da pasta aparecem logo no início. Numa falha ou num cancelamento, o que chegou a ser feito continua lá, e o nome indica que o arquivo não foi gerado.

Uma execução agendada que chega com a anterior do mesmo job ainda rodando fica como **Pulada** (0.0.77; até a 0.0.76, aparecia como falha). Ela não é uma falha: não gera alerta nem conta nas estatísticas de sucesso. Também **não aparece nos resumos consolidados** (0.0.79): fica fora da lista do ciclo, das contagens e do gráfico, e a "última execução" do job no resumo é a última que de fato rodou. No Histórico, ela continua registrada. A próxima execução agendada roda normalmente. Uma execução que falha ou termina com aviso traz, além do motivo, o bloco **O que fazer**, montado pelo Server a partir do erro. O mesmo bloco vai no e-mail, no Telegram e no PDF.

Nos jobs de banco, cada banco é independente: um banco que falha não impede que os outros sejam salvos e enviados. A execução termina **com falha** e lista só os bancos não salvos. No MySQL/MariaDB, um banco com um objeto quebrado na origem (uma view que aponta para um banco que não existe mais, por exemplo) é salvo sem esse objeto, com **aviso**. Corrija ou apague o objeto na origem para o aviso sumir.

## Solução de problemas
| Sintoma | Causa provável | O que fazer |
| :--- | :--- | :--- |
| Agente "offline" com **tempo esgotado** | firewall bloqueando a porta do agente, IP errado ou máquina desligada | libere a porta do agente no firewall da máquina (e no redirecionamento de portas, se houver); confira o endereço em **Agentes** (ícone de endereço) |
| Agente "offline" com **conexão recusada** | o agente não está rodando ou a porta não foi publicada na stack | `docker ps`, `docker logs corujabackup-agent`; confira o `ports:` da stack |
| Agente Windows "offline" com **tempo esgotado** | a regra do Firewall do Windows foi desmarcada na instalação, ou falta o redirecionamento da porta no roteador | no agente, como administrador: `& "C:\Program Files\Coruja Backup\Agente\coruja-agent.exe" firewall liberar 23847`; confira o redirecionamento; a coruja perto do relógio fica amarela enquanto o Server não conecta |
| Agente Windows: "não foi possível criar a cópia de sombra (VSS)" | serviço **Cópias de Sombra de Volume** desativado, unidade FAT/exFAT ou sem espaço para a cópia | o backup segue lendo direto do disco (arquivos travados ficam de fora, com o motivo no log); reative o serviço (`services.msc`) ou libere espaço na unidade |
| Aviso "tipo de arquivo não suportado, ignorado: … (S---------)" ou "(p---------)" | agente anterior à 0.0.93: sockets (`S`) e pipes (`p`), como os do MySQL e do Postfix, viravam aviso | nada se perdeu (não guardam dados); atualize o agente para a 0.0.93: o socket vira uma linha informativa e o pipe entra no backup e volta na restauração. Com `D` (dispositivo), o aviso continua: confira se a pasta devia mesmo estar no backup |
| "o agente aceitou a conexão, mas não concluiu a autenticação" | token errado ou já usado, ou o certificado do Server mudou (pasta `/data` recriada) | gere um novo agente na interface e entregue o token novo ao agente: na 0.0.59 ele se matricula de novo sozinho; num agente antigo, apague o `agent.json` dele antes ([Matricular o agente de novo](INSTALACAO.md#matricular-o-agente-de-novo)) |
| "etapa X: sem storage, o backup fica só no agente; em Cópia local, mantenha pelo menos 1 cópia" | uma etapa sem storage (própria ou o padrão "Nenhum") num job com 0 cópias no agente | no passo **Cópia local**, mantenha pelo menos 1 cópia, ou dê um storage à etapa |
| "cópia N: a etapa X não tem storage" / "é em pasta" / "grava direto no storage" | a cópia inclui uma etapa que não pode ter cópia | desmarque a etapa em **Etapas copiadas** ou mude o storage, o formato ou o modo de gravação dela |
| "cópia N: é o mesmo lugar do storage da etapa X" | a cópia grava onde a etapa já grava | escolha outro storage ou outra pasta para a cópia |
| "o certificado do Server não confere" ou "não é o Server deste agente (ou o certificado do Server mudou)" | a pasta `/data` do Server foi recriada, ou o agente foi matriculado em outro Server (de testes, por exemplo) | restaure `tls/` ou [matricule o agente de novo](INSTALACAO.md#matricular-o-agente-de-novo): entregue ao agente o token de um agente novo (num agente anterior à 0.0.59, apague antes o `agent.json`) |
| "o Server recusou a credencial deste agente (excluído ou revogado no painel)" | o agente foi excluído ou revogado no painel | com um token novo configurado, o agente se matricula de novo na conexão seguinte; sem ele, gere um agente novo e entregue o token |
| "o Server recusou o token configurado (já usado, expirado ou cancelado)" | o token da stack ou do `.conf` já foi usado ou venceu | gere outro em **Agentes › Novo agente**; o agente não tenta de novo o mesmo token |
| **Todos** os agentes "offline" ao mesmo tempo, com as portas respondendo | queda de rede entre o Server e os agentes (link, VPN, firewall) que deixou as conexões mortas sem fechar | a partir da 0.0.50, o Server volta a discar sozinho em segundos; nas versões anteriores, reinicie o contêiner do Server |
| Execução "Pulada" | a anterior do mesmo job ainda rodava no horário (um backup grande atravessou o horário seguinte) | nada a fazer; se acontecer sempre, espace os horários do job ou acelere o backup |
| Backup "Perdido" | agente parado/offline no horário | veja o log do agente; o agente recupera horários perdidos em até 6 h |
| "o envio para a nuvem falhou" | token revogado, cota cheia, rede | página Nuvem (Testar conexão); depois **Reenviar** no detalhe da execução |
| "apagado durante o backup (existia na listagem, mas não na hora da cópia)" | o próprio sistema apagou o arquivo entre a listagem das pastas e a cópia (índices de busca como o `fts-flatcurve` do Dovecot, caches, temporários); não é erro nem aviso (0.1.0) | nada a fazer; se acontecer sempre, exclua do job o padrão sugerido no fim do log (ex.: `fts-flatcurve/`) |
| "sem permissão para ler …" / "não foi possível ler …" | o agente não conseguiu abrir o arquivo (permissão, arquivo travado no Windows, erro de disco); conta como aviso | confira as permissões do arquivo ou exclua-o do job. Até a 0.0.100, um arquivo apagado durante o backup também aparecia como "sem permissão para ler … no such file or directory" |
| "sem espaço na nuvem: a conta … tem X livres e este backup precisa de Y" | a cota da conta acabou: a mensagem diz quanto falta e quanto ocupam os backups do job, a lixeira e o resto da conta (0.0.100) | libere espaço na conta (e esvazie a lixeira); depois reduza a retenção ou passe para incremental. Só reduzir a retenção não basta: a limpeza acontece depois de um envio bem-sucedido. A execução sai com **aviso** antes disso, quando o espaço que sobra só comporta mais um backup |
| Backup **com aviso** "falhou a cópia em …" | o storage da cópia está fora do ar, sem espaço ou sem permissão (o principal está bom) | corrija o storage (Storages › Testar) e use **Reenviar à cópia** no detalhe da execução; o arquivo ficou no agente para isso |
| Storage SFTP: "sem permissão para gravar" ou "não foi possível criar a pasta base" no cadastro | o usuário do acesso não pode gravar na pasta escolhida (dono, permissões ou chroot do servidor) | escolha outra pasta para esse acesso (lápis do acesso › **Trocar a pasta**), ou dê permissão de gravação a esse usuário no servidor (ex.: `chown` da pasta) e teste de novo |
| "o agente … não envia cópias para outros storages" | as cópias exigem agente 0.0.47 | atualize o agente (imagem ou pacote) |
| Nuvem em "Erro" | refresh token revogado/expirado | Nuvem > Reautorizar |
| O agente não sobe: "o agente precisa de acesso ao Docker" | `docker.sock` não montado (obrigatório no contêiner desde a 0.0.33; o agente do pacote `.deb`/`.rpm` sobe sem ele) | acrescente `- /var/run/docker.sock:/var/run/docker.sock` na stack do agente |
| Dump de banco falha no modo contêiner | contêiner fora da lista permitida | revise `CORUJA_ALLOWED_CONTAINERS` |
| E-mail não sai | SMTP/segurança/porta | Notificações › Remetentes › **Enviar e-mail de teste** mostra o erro explicado (DNS, porta, certificado, autenticação); o histórico de envios traz as tentativas |
| Telegram não chega | token ou chat | Notificações › Remetentes › **Testar o token**, e no destinatário **Testar os IDs do Telegram** (ou **Enviar teste**): "chat não encontrado" = a pessoa ainda não falou com o bot (ou o bot não está no grupo) |
| Log ao vivo não aparece atrás de proxy | buffering do proxy | `proxy_buffering off` (veja a instalação) |
| Login pelo AD recusado | conta sem permissão, desativada ou bloqueada no AD, ou AD fora do ar | **Usuários › Active Directory › Conferir o acesso de um usuário** mostra o perfil e por quê; **Testar conexão** mostra qual etapa falha (DNS, porta, certificado, conta de consulta) |
| Login da empresa pela tela recusado | senha errada, falta o **domínio do login** (o AD FS e o Entra ID esperam `usuario@dominio`), conta com MFA do provedor, ou cliente sem o login por senha liberado (Keycloak: **Direct access grants**) | **Testar login** no provedor mostra o login enviado e o motivo; contas com MFA entram pelo modo botão; a **Auditoria** registra cada recusa com o motivo |
| Botão do login federado volta com erro | endereço de retorno diferente do cadastrado no provedor, segredo errado ou conta sem permissão | confira o endereço público em **Sistema** e o retorno cadastrado no provedor; **Testar conexão** confere o ID e o segredo do cliente; **Testar login** mostra o que o provedor mandou e o perfil que a conta receberia |
| Os grupos não chegam no login federado | o provedor não está mandando a declaração de grupos | AD FS: regra "Token-Groups" no tipo `group`; Entra ID: "Adicionar declaração de grupos" (grupos chegam pelo ID); Keycloak: mapeador "Group Membership" com o nome `groups`; o Google não manda grupos (use domínio ou e-mail) |
| Usuário do login federado sem nome ou com e-mail errado (ex.: `usuario@empresa.intra`) | o provedor não manda o nome nem o e-mail (AD FS, por padrão: só `upn` e `group`) | recomendado: no AD FS, acrescente à aplicação do Coruja a regra "Send LDAP Attributes as Claims" com Display-Name → Name (ou Given-Name → Given Name e Surname → Surname) e E-Mail-Addresses → E-Mail Address; vale no próximo login. Plano B: configure a conexão em **Usuários › Active Directory** (o login pelo AD pode ficar desligado) e o Coruja busca no AD só o que faltar |
| Código do 2FA por e-mail não chega | remetente de e-mail com problema ou o código caiu no spam | **Reenviar o código** (uma vez por minuto); teste o remetente em **Notificações › Remetentes**; em último caso, entre com um código de recuperação |
| Server não inicia: "banco ... MAIS NOVA" | binário mais antigo que o banco | use a versão correta ou restaure o dump |
| SQL Server: "sem permissão no SQL Server" ou "sem permissão de backup" | o login do job (ou a conta do agente, com o usuário vazio) não pode fazer backup | dê `sysadmin` ao login; o aviso traz o comando com o nome da conta ([Bancos de dados no Windows](INSTALACAO.md#bancos-de-dados-no-windows-0092)) |
| SQL Server: "a instância X não existe nesta máquina" | nome da instância errado | o aviso lista as instâncias instaladas; vazio = a padrão (`MSSQLSERVER`) |
| SQL Server: "o serviço do SQL Server (...) não está rodando" | serviço da instância parado | inicie o serviço em `services.msc` (SQL Server (NOME)) |
| SQL Server: "não foi possível conectar ... pela memória compartilhada" ou "pela porta" | o protocolo está desligado na instância | ative Memória Compartilhada (ou TCP/IP, se usar a porta) no SQL Server Configuration Manager e reinicie o serviço |
| Windows: "cliente de banco não encontrado" num job de MySQL, MariaDB, PostgreSQL ou MongoDB | os programas do banco não estão instalados na máquina do agente | instale o cliente do banco (no MongoDB, as Database Tools) em `C:\Program Files` ou ponha a pasta no `PATH` |

## Agente no Windows (0.0.91)
- **Instalar, atualizar e remover:** veja [Instalação](INSTALACAO.md#agente-no-windows). Atualizar é rodar o instalador novo por cima; com backup ou restauração em andamento, ele espera terminar.
- **Estado:** a coruja perto do relógio (verde, azul, amarelo ou vermelho) e o serviço **Coruja Backup - Agente** em `services.msc`. Log: `C:\ProgramData\Coruja Backup\Agente\logs\coruja-agent.log` (pelo menu da coruja, com a confirmação de administrador).
- **Cópia de sombra:** cada backup de pastas cria e apaga uma cópia de sombra por unidade; ela não aparece em **Versões anteriores** do Explorer e não ocupa espaço depois do backup. Para conferir que nenhuma ficou: `vssadmin list shadows` (como administrador).
- **Trocar o token:** `.\coruja-agent.exe configurar cb1....` (na pasta do programa, como administrador). O agente usa o token novo na próxima conexão do Server, sem reiniciar.
- **SQL Server (0.0.92):** o backup é uma cópia avulsa (`COPY_ONLY`): ele não quebra a sequência de backups de log nem os diferenciais de um plano de manutenção da instância. Durante o backup, o `.bak` fica numa pasta temporária do agente, liberada só para a conta do serviço do SQL Server e apagada no fim. Um banco com criptografia TDE gera aviso: para restaurar em outra instância, é preciso o certificado da TDE, que fica no `master` e não vai no backup. Os bancos `coruja_teste_...` são os do teste de restauração; se o agente cair no meio de um teste, apague o que sobrar.

## Pastas do agente fora do backup
Os sistemas de arquivos virtuais (`/proc`, `/sys`, `/dev` e semelhantes) entram como pastas vazias, para que o `/` inteiro possa ser selecionado.

Na pasta escolhida para o backup local, que pode ter outros dados, ficam fora **somente os arquivos que o agente gerou**; o restante dela continua sendo salvo.

No seletor de pastas do job (desde a 0.0.60), essas pastas aparecem **trancadas**, com cadeado: não dá para marcá-las, e, ao marcar uma pasta que as contém, elas aparecem como **pasta do agente · fica de fora**. O agente mostra os caminhos como eles são na máquina (ex.: `/srv/coruja-agente`), descobertos pelas montagens do contêiner.

O que é do próprio agente nunca entra na origem de um backup: a pasta de backups (`/backups`, que desde a 0.0.60 fica de fora em todos os jobs, e não só no que grava nela), a raiz de destinos locais antigos (`/destinos`), as pastas dos storages "pasta local", a pasta de dados (`/var/lib/coruja-agent`, com a credencial e as senhas dos jobs) e o que estiver montado dentro delas. Assim, salvar `/srv` com os backups em `/srv/coruja-backups` não acumula cópias dentro de cópias. A execução registra no log cada pasta deixada de fora. Para guardar uma segunda cópia dos backups, use um **destino** no job, em vez de selecionar essas pastas como origem.

> Nos agentes antigos com volumes em `/destinos`: monte ali somente o que for destino, porque o que estiver montado ali fica fora da origem, mesmo que tenha outros arquivos. Desde a 0.0.19, NFS e "pasta local" são configurados só na interface (veja docs/DESTINOS.md).
