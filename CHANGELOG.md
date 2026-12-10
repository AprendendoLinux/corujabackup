# Changelog

## [0.0.65] - Restaurar em outro servidor; MikroTik direto no equipamento; restaurações no Histórico, com andamento
- **MikroTik direto no equipamento:** em **Restaurar**, os roteadores aparecem junto dos arquivos e bancos. Cada backup mostra os arquivos de dentro dele (o export `.rsc`, o `.rsc` com dados sensíveis, o `.backup` e o `info.txt`), cada um com **⬇ Baixar** e, para o `.backup` e os `.rsc`, **"Restaurar no equipamento…"**. Três modos: **carregar o .backup** (o roteador volta exatamente como estava, com usuários e senhas, e reinicia; só no mesmo modelo); **zerar e aplicar o .rsc** (apaga a configuração atual, reinicia e aplica o script no boot; o usuário do Coruja é recriado antes de tudo, com a mesma senha ou chave, e volta ao grupo dele no fim; cada comando que o roteador não aceitar vai para o log e o resto segue); e **importar por cima** (`/import`, para um roteador já zerado). Vale para o roteador do job ou **outro roteador** (endereço, usuário e senha, com "Testar a conexão" e a impressão digital fixada na restauração). Para zerar, informe um usuário com permissão (ex.: o admin) só para aquela restauração. Depois, o Coruja espera o roteador voltar, confere e, se a chave SSH do roteador do job mudou, o job passa a confiar na nova (com registro no log e na auditoria). Só administradores, digitando RESTAURAR para confirmar. Testado num RouterOS 7 de verdade.
- **Restaurações no Histórico:** o Histórico ganha as abas **Backups** e **Restaurações**. Cada restauração (arquivos, bancos, dumps, "Extrair no agente", downloads pelo navegador e MikroTik) tem o próprio registro: quando, quem pediu, o quê, de qual backup, para onde, em qual servidor, duração, tamanho, o resultado com "o que fazer" e o log completo (que não se mistura mais ao log do backup). O detalhe do backup mostra "Restaurado N vezes · ver".
- **Histórico organizado como o Restaurar:** seletores com busca de **Servidor** e **Job** (agrupados em Arquivos, Bancos de dados e MikroTik, com "servidor · job"; um job com etapas filtra todas as etapas), além do estado e do período.
- **Andamento das restaurações:** a mesma barra dos backups, com fase, percentual, quantidade, velocidade e tempo que falta: buscando no storage, montando a lista, restaurando os arquivos, restaurando cada banco ("banco 2 de 3"), criando o servidor de banco, enviando ao navegador, no roteador e aguardando o roteador reiniciar. Aparece na janela da restauração, na aba Restaurações e no **Painel** ("Restaurando agora"). Botão **Cancelar**: o que já foi restaurado fica onde está, e o registro diz que foi cancelado.
- **Ler e restaurar por outro servidor:** em **Restaurar**, quando o servidor do job está desconectado, aparece "O servidor X está desconectado" e o seletor **"Ler e restaurar por"**, com os outros servidores conectados. O escolhido busca cada backup **no storage** (nunca usa o disco dele), confere o SHA-256, monta a lista de arquivos (na primeira vez, lendo o backup inteiro; num incremental, o full e cada incremental até ele, aplicando o que foi apagado) e a guarda. Navegar, ver versões, **Baixar .zip** e restaurar funcionam como no servidor original. Com o servidor do job conectado, o administrador também pode usar outro, pelo link "Ler e restaurar este backup por outro servidor…".
- **Restaurar arquivos em outro servidor:** a janela de restauração ganha **"Restaurar em qual servidor"**. No servidor escolhido, os itens vão para uma pasta de restauração, para uma pasta escolhida (navegando no disco **dele**) ou para **os mesmos caminhos do original** (ex.: `/srv/app` → `/srv/app`), para reconstruir o servidor perdido.
- **Bancos em outro lugar**, em qualquer servidor conectado, com quatro destinos: **no servidor de banco do job** (como antes); **em outro servidor de banco** que já existe (um contêiner listado do servidor, filtrado pelo motor do backup, ou um endereço com porta, usuário e senha), com "Testar a conexão" e aviso quando a versão do destino é mais antiga que a do backup; **num MySQL/MariaDB/PostgreSQL/MongoDB novo**, criado num contêiner no servidor (mesma versão do backup, volume de dados `<nome>-dados`, reinício automático, porta escolhida e senha gerada na hora, mostrada uma vez e não guardada); ou **só os arquivos do dump**, numa pasta de restauração ou numa pasta escolhida do servidor, sem tocar em banco nenhum. No servidor novo, as contas donas de views e rotinas (DEFINER) são criadas, e as views funcionam. O contêiner novo fica rodando: a partir daí, é do usuário (o Coruja não o administra).
- **Baixar o dump:** todo backup de banco ganha **"⬇ Baixar o dump"**: um banco vem como está no backup (`.sql.gz`, `.dump` ou `.archive.gz`); vários, num `.zip`.
- **Segurança:** restaurar ou ler por outro servidor e criar um servidor de banco novo são só para **administradores**, e tudo vai para a auditoria dizendo em qual servidor (senhas nunca). O acesso ao storage vai ao servidor escolhido só para aquela ação: o Server o autoriza na memória, por 24 horas, e nada é gravado no agente.
- **Limites:** um job **sem storage** (backup só no disco do servidor) não pode ser restaurado em outro, porque os arquivos só existem lá; a tela diz isso. Um storage de rede precisa aceitar a conexão do outro servidor (ex.: a exportação NFS liberada para o IP dele).
- **Atualize os agentes:** o servidor que lê e restaura, a restauração no MikroTik e o andamento das restaurações precisam do agente 0.0.65 (os seletores avisam quando um servidor está numa versão antiga). O agente do servidor perdido não precisa de nada.

## [0.0.64] - Restaurar com seletores de busca; correção do login por janela (Google Drive, OneDrive, Dropbox)
- **Restaurar com seletores de busca:** a fileira de botões de servidor e os cartões de cada item viram **dois seletores lado a lado**, "Servidor" e "O que restaurar", cada um com campo de busca e teclado (↑ ↓ Enter Esc). Com dezenas de servidores ou de bancos, basta digitar parte do nome. Cada servidor mostra se está conectado e quantos itens tem; os que tiveram **falha no último backup** aparecem primeiro, no grupo "Precisam de atenção", com ⚠. Os itens ficam agrupados em Arquivos e Bancos de dados, com o motor, o contêiner, o último backup e o tamanho. A linha do tempo e os arquivos sobem para logo abaixo dos seletores, e a tela abre no último servidor usado.
- **Conectar uma nuvem pela janela de login voltou a funcionar no Chrome, Brave e Edge:** o Coruja mandava o cabeçalho `Cross-Origin-Opener-Policy: same-origin`, e com ele o navegador cortava o vínculo entre o Coruja e a janela de login assim que ela ia para o Google (ou Microsoft, ou Dropbox). Na volta, a página de retorno não tinha a quem entregar o código e mostrava "Esta janela deve ser aberta pelo Coruja", e o Coruja dizia "A janela foi fechada antes de terminar". Agora o cabeçalho é `same-origin-allow-popups`: o Coruja continua isolado de páginas que o abram, e a janela de login que ele mesmo abre consegue devolver o código. O caminho pelo código de dispositivo ("Prefiro usar um código") não era afetado.

## [0.0.63] - Ocupação dos storages; Restaurar organizado por servidor; área de Problemas retirada
- **Ocupação dos storages:** cada storage de rede (NFS, SFTP, pasta de rede SMB e pasta local) mostra uma **barra com o percentual ocupado**, o usado, o total e o livre; verde até 75%, amarela até 90% e vermelha acima. Quem mede é o agente de um job que grava no storage, pelo mesmo acesso e na mesma pasta do job, só consultando (sem gravar nada): 1 minuto depois de o Server subir, a cada 15 minutos e na hora, pelo botão ↻ ao lado da barra. O cartão do topo passa a ser "Espaço ocupado" (somando os storages com limite). O S3 aparece como "sem limite de espaço" (o bucket cresce conforme o uso) e o FTP, que não informa o espaço, fica sem barra. As nuvens com cota (Google Drive, OneDrive) continuam como antes, agora com o mesmo visual.
- **Aviso de storage quase cheio:** o relatório diário já avisava sobre nuvem com 85% ou mais da cota; agora vale para todos os storages ("Storage nas-cpd está com 87% do espaço ocupado"), e a seção do e-mail se chama "Storages".
- **Atualize os agentes:** a medição usa um pedido novo do agente (0.0.63). Com agente antigo, o storage fica como "espaço ainda não medido" e o botão ↻ explica o que atualizar.
- **Restaurar organizado por servidor:** no lugar da lista única com todos os jobs de todos os servidores, a tela mostra um botão por servidor (com quantos itens ele tem e se está conectado). Ao escolher um, aparecem as seções **Arquivos** e **Bancos de dados (N)**, cada item com o nome da etapa (ex.: `mysql-prod-9.0`), o motor e o contêiner (ou o host), a data e o tamanho do último backup (em vermelho, se ele falhou) e o selo "desativado" quando o job está desativado. Com mais de um job no mesmo servidor, o nome do job aparece junto. Os roteadores MikroTik ficam numa linha à parte, com o caminho para restaurar pelo Histórico. O link "Restaurar" vindo de um job abre direto o servidor e o item dele.
- **A página Problemas (0.0.61) foi retirada do sistema**, a pedido: saem a página e o item do menu com a contagem, o rastreador que rodava no Server a cada 30 segundos e a API `/api/problems`. A migração 028 apaga a tabela `problems` e a coluna `runs.problem_checked`. O que deu errado em cada backup continua no **Histórico**, com o motivo e o "O que fazer", e nos avisos por e-mail e Telegram.

## [0.0.62] - Etapa não se perde mais numa reconexão; etapa com falha é falha do job
- **Correção: "o agente foi reiniciado ou perdeu a execução" sem o agente ter reiniciado.** Num job com várias etapas, uma queda rápida do canal (o agente reconecta em 2 segundos) fazia o Server dar como perdida a etapa em andamento, porque o agente só informava o job principal como ativo. A etapa seguia rodando e terminava bem, mas o resultado era descartado e o painel mostrava "Falhou". Agora o agente informa também a etapa, e o Server não dá como perdida a etapa de um job principal que segue ativo (o que já protege os agentes 0.0.61).
- **O resultado real vale:** se uma execução foi dada como perdida e o agente manda o resultado depois, o Server grava o resultado real (estado, arquivo, tamanho, log) no lugar da falha.
- **Correção: nome de arquivo fora do UTF-8 derrubava o canal com o Server.** Arquivos com nome gravado em Latin-1 (comum em documentos antigos copiados do Windows, ex.: "Atualização.jpg") faziam o envio do andamento ou do log falhar com `string field contains invalid UTF-8`, e o canal caía. O agente agora troca os bytes inválidos por "�" no que envia ao Server (o backup guarda o nome original, sem alteração). Isso também vale para a fila local de resultados, que não conseguia gravar um relatório nessas condições.
- **Etapa com falha = job com falha, sempre:** o Server confere as etapas quando o job principal termina e, se alguma falhou (inclusive uma dada como perdida), o job termina **com falha**, nomeando a etapa, mesmo que o resultado enviado fosse "com avisos".
- **Atualize os agentes:** a correção do UTF-8 está no agente. Agentes 0.0.61 com arquivos assim continuam derrubando o canal (agora sem perder a etapa, por causa da correção no Server).

## [0.0.61] - Área de Problemas
- **Nova página Problemas** (menu Operação, com a quantidade de problemas abertos ao lado): mostra os problemas encontrados nos backups e nos agentes, **quando foram encontrados**, **quando foram resolvidos** e **como**.
- **Abre e resolve sozinho:** um job que falha, termina com aviso ou perde o horário abre um problema (um por job, contando quantas vezes aconteceu e guardando o primeiro e o último erro). Um agente sem contato há mais de 15 minutos também abre um. O problema é resolvido sozinho quando o job volta a dar certo ou o agente volta a se conectar.
- **Como foi resolvido:** o Coruja registra o backup que deu certo (com link direto para ele no Histórico) e o que mudou enquanto o problema estava aberto: o agente atualizado (ex.: da 0.0.59 para a 0.0.60), o Coruja (Server) atualizado ou o job alterado. Problemas de jobs ou agentes excluídos são fechados como tal, com o nome preservado.
- **Nota da equipe:** operadores e administradores podem escrever uma nota em qualquer problema (o que está sendo feito, o que foi feito) e **marcar como resolvido à mão**, contando o que foi feito. As notas ficam na auditoria.
- **O que fazer:** cada problema aberto traz o motivo detalhado e a orientação "O que fazer" da 0.0.60, também para o agente fora do ar.
- **Histórico recente já aparece:** na atualização, as execuções dos últimos 30 dias são analisadas, então os problemas da última semana (e como foram resolvidos) aparecem logo.
- **Só o Server:** a área funciona com qualquer versão de agente. Migração 027. Problemas resolvidos há mais de 400 dias são apagados, como o histórico.

## [0.0.60] - Andamento em tudo, falhas explicadas, NFS rápido e bancos que não derrubam os outros
- **Barra de progresso e percentual em todas as fases:** compactar, conferir o arquivo, enviar ao storage, **reler do storage para conferir**, enviar e conferir cada cópia, exportar os bancos, teste de restauração, empacotar e ler o roteador MikroTik. Cada fase mostra quanto já foi (bytes ou itens) de quanto, a **velocidade**, o **tempo restante** e o que está sendo feito agora (o arquivo, o banco, o storage). Nos jobs com várias etapas aparece **Etapa 2 de 3**. Quando o total ainda não é conhecido, a barra corre sem percentual. Está no Histórico (lista e detalhe) e na lista de Jobs.
- **"O que fazer" nas falhas:** o Server reconhece os erros mais comuns e explica, em português, o que aconteceu e o que fazer: view apontando para um banco que não existe mais, dependência entre bancos, GTID, usuário ou senha recusados, contêiner parado, disco cheio, storage sem resposta, permissão negada, conferência que não bate, credenciais da nuvem etc. A dica aparece no detalhe da execução, no e-mail, no Telegram e no PDF. A falha é mostrada separada por etapa e por banco.
- **Um banco com problema não derruba os outros:** antes, se um único banco falhasse no dump, a execução inteira era descartada e nenhum banco era salvo (o caso de `mysql-prod-9.0` no tokio, por causa de uma view quebrada num banco de cópia). Agora cada banco é salvo e enviado normalmente, e a execução termina **com falha** listando só os que não foram salvos e o motivo de cada um.
- **View quebrada na origem:** no MySQL/MariaDB, quando o dump falha por causa de um objeto quebrado (view que aponta para um banco ou tabela que não existe, DEFINER inexistente), o agente refaz o dump daquele banco pulando só o objeto com erro. O banco é salvo com **aviso**, dizendo quais objetos ficaram de fora.
- **Teste de restauração mais robusto:** um banco cuja view lê outro banco (que vem depois na ordem alfabética) é testado de novo depois dos outros, em vez de falhar. Os dumps de servidores com GTID não dão mais `ERROR 3546 ... GTID_PURGED cannot be changed`: a linha do GTID é ignorada ao restaurar. A contagem de um banco salvo sem os objetos com erro é a do arquivo, e não a da origem.
- **NFS até 5x mais rápido na releitura:** o cliente NFS do agente passa a ler com várias requisições em paralelo e a usar o tamanho de bloco máximo do servidor, como o NFS do Linux. Num NAS real, a releitura que confere o backup foi de 21 MB/s para 117 MB/s (o limite da rede), e um backup de 430 GB deve sair horas mais cedo.
- **A pasta do agente não pode ser selecionada:** no seletor de pastas, a pasta de dados do agente (com a credencial e as senhas dos jobs) e a pasta de backups aparecem **trancadas**, com cadeado. Ao marcar uma pasta que as contém (ex.: `/srv`), elas aparecem como **pasta do agente · fica de fora**. Uma origem antiga que aponte para elas aparece riscada na lista, com **Pasta do agente: fica de fora**. O agente descobre onde essas pastas ficam na máquina pelas montagens do contêiner (ex.: `/var/lib/coruja-agent` é `/srv/coruja-agente`).
- **A pasta de backups padrão sempre fica fora:** antes, ela só ficava de fora no job que gravava nela; um job que gravasse em outra pasta e salvasse `/srv` levava os backups dos outros jobs.
- **Atualize o Server e os agentes:** as dicas e a nova tela já valem com agentes antigos (com o andamento antigo, só no envio). O andamento detalhado, o NFS rápido, os bancos independentes, o teste de restauração novo e a pasta trancada no seletor precisam do agente na 0.0.60. O Server ganha a migração 026.

## [0.0.59] - Rematrícula automática do agente e editor de jobs mais enxuto
- **O agente se matricula de novo sozinho:** com um token novo (gerado em **Agentes › Novo agente**), basta trocar o `CORUJA_TOKEN` da stack (ou o `TOKEN` do `/etc/coruja-agent/coruja-agent.conf`, sem reiniciar) e o agente troca a matrícula antiga pela nova. Não é mais preciso apagar o `agent.json`.
- **Server reinstalado** (certificado novo): o agente aceita o Server do token novo e se matricula na hora; até lá, continua aceitando o Server antigo.
- **Agente excluído e cadastrado de novo** no mesmo Server: o agente tenta a credencial que tem e, quando o Server a recusa, usa o token novo na conexão seguinte. Um token antigo esquecido na stack nunca mexe num agente que está funcionando.
- **Token recusado** (já usado, expirado ou cancelado): o agente avisa no log, não tenta de novo o mesmo token e continua com a matrícula atual. Um agente revogado só volta com um token novo.
- **Server:** quando recusa a credencial de um agente, o Server agora espera o motivo chegar ao agente antes de fechar a conexão (antes o agente via só a conexão caindo e não sabia que precisava se matricular de novo).
- **Mensagens:** o log do agente diz o que fazer em cada caso ("configure o token de um agente novo…"). A matrícula passa a guardar no `agent.json` qual token foi usado (`token_hash`).
- **Editor de jobs mais enxuto:** o passo **Storage** ficou só com o storage principal e a retenção. As cópias em outros storages ganharam o passo próprio **Outras cópias**, e, nos jobs com várias etapas, o storage de cada etapa foi para o passo **Por etapa**: uma linha por etapa com o seletor **Padrão / Outro / Nenhum** (os campos só abrem na etapa que vai para outro storage) e o botão **Todas no padrão**. No celular, o seletor ocupa a linha inteira.
- **Atualize o Server e os agentes:** a rematrícula depois de excluir o agente precisa dos dois na 0.0.59; com o Server reinstalado, basta o agente. Agentes antigos continuam com o procedimento manual (apagar o `agent.json`).

## [0.0.58] - Storage por etapa e cópias por etapa
- **Cada etapa no seu storage:** num job com várias etapas, o storage escolhido no passo **Storage** passa a ser o **padrão das etapas**, e o novo bloco **Storage de cada etapa** deixa cada uma usar o padrão, **outro storage** (com acesso, compartilhamento ou bucket, pasta e retenção próprios) ou **nenhum** (o backup fica só no agente). Exemplo: os arquivos do site no NAS, o banco no Google Drive e as configurações só no agente, tudo na mesma agenda. Para manter tudo no mesmo lugar, deixe as etapas no padrão: é assim que os jobs existentes continuam.
- **Cópias por etapa:** cada cópia em outro storage ganha **Etapas copiadas**: **Todas** (inclusive as etapas criadas depois) ou só as marcadas. As etapas que não podem ter cópia (sem storage, em pasta ou com a gravação direta) aparecem desabilitadas, com o motivo.
- **Trocar o storage padrão** leva junto só as etapas que o usam; as com storage próprio ficam como estão. Remover uma etapa remove também as cópias que eram só dela.
- **Novas checagens:** o Server recusa uma cópia no mesmo lugar do storage de uma etapa que ela copia, uma cópia de etapa sem storage e uma etapa sem storage num job que não guarda cópias no agente (o backup seria apagado). A revisão do job mostra o storage de cada etapa e as etapas de cada cópia.
- **Sem atualizar agentes:** cada etapa já ia ao agente como um job completo, com o próprio storage e as próprias cópias. A mudança é só no Server (migração 025) e na interface.

## [0.0.57] - Restaurar banco com outro nome e visual novo dos e-mails e PDFs
- **Restaurar como banco novo funciona com views de outros usuários:** no MySQL e no MariaDB, restaurar um banco com outro nome (ex.: `clubenaval12` → `clubenaval12_rest`) falhava com `ERROR 1356 ... references invalid table(s) or column(s) or function(s) or definer/invoker of view lack rights to use them` quando as views eram de um usuário com permissão só no banco original. Agora, na cópia com outro nome, as views, triggers, rotinas e eventos passam a pertencer ao usuário que faz a restauração (`DEFINER=CURRENT_USER`), e o log da restauração diz quantos objetos mudaram de dono.
- **O original não muda:** sobrescrever o próprio banco (mesmo nome) restaura o dump exatamente como está, com os donos originais. As linhas de dados nunca são alteradas.
- **Visual novo dos e-mails e PDFs:** topo claro com uma faixa fina da cor do tema, o logo e o nome; o estado (sucesso, avisos, falha) num bloco com símbolo e cor; indicadores em cartões suaves; log em painel escuro; botão para abrir o sistema; números com separador de milhar (159.019). O PDF passa a usar a fonte Inter embutida (acentos corretos e texto mais nítido, também nos gráficos), com cabeçalho claro, tabelas sem listras e o log num painel escuro página a página.

## [0.0.56] - Teste de restauração com views de outros usuários
- **O teste de restauração não falha mais por causa do DEFINER:** bancos MySQL e MariaDB com views, triggers, rotinas ou eventos criados por outro usuário (`DEFINER=` no dump) davam `ERROR 1449 ... The user specified as a definer does not exist` no teste, porque o servidor descartável nasce só com o `root`. O backup em si estava íntegro, mas a execução terminava **com aviso**. Agora, antes de restaurar cada banco, o agente lê as contas usadas como `DEFINER` no dump e as cria **só no servidor descartável** (sem rede, apagado no fim), com uma senha aleatória. A restauração num servidor de verdade não cria contas.
- O log do teste mostra quantas contas foram criadas para cada banco.

## [0.0.55] - Uma pasta para cada acesso do SFTP
- **A pasta é de cada acesso, não do storage:** no mesmo servidor SFTP, cada acesso (usuário) tem a sua pasta, escolhida navegando pelo servidor e aprovada no teste de gravação com o usuário dele. Ex.: o acesso `snake` grava em `/mnt/dados/snake` e o acesso `teste` em `/mnt/dados/teste`. A lista de storages mostra a pasta ao lado de cada acesso (`root (chave) › /mnt/dados/snake`).
- **+ Novo acesso no SFTP:** depois de **Testar acesso** (o login), aparece **Pasta deste acesso**. O acesso só é salvo depois de **Testar gravação nesta pasta** aprovado.
- **Trocar a pasta de um acesso:** no lápis do acesso, **Trocar a pasta** abre o navegador sem pedir a senha de novo. A pasta nova também passa pelo teste de gravação antes de salvar. Mudar só o rótulo não pede teste.
- **Os jobs gravam dentro da pasta do acesso escolhido:** a **Pasta base** do job é relativa a ela. Um caminho começado por `/` continua absoluto no servidor.
- **Conversão automática da 0.0.54:** a pasta que ficou no storage SFTP passa para os acessos dele que ainda não têm pasta, e sai do storage. O caminho de cada job não muda.

## [0.0.54] - Pasta do storage SFTP escolhida e testada no cadastro
- **Escolha da pasta no cadastro do SFTP:** depois de testar o login e confirmar a impressão digital do servidor, o cadastro mostra as pastas do servidor, vistas pelo agente com o usuário informado. Dá para entrar nas pastas, subir, voltar à pasta inicial do usuário (`~`), ir à raiz (`/`) ou digitar o caminho.
- **Teste de gravação obrigatório:** **Testar gravação nesta pasta** grava, renomeia, relê, lista e apaga um arquivo pequeno na pasta escolhida, como num backup. Se a pasta digitada não existir, o teste a cria. Se o usuário não puder gravar ali, o erro aparece na hora e o storage não é salvo.
- **Os jobs gravam dentro da pasta do storage:** a **Pasta base** do job passa a ser relativa a ela. Um caminho começado por `/` continua absoluto no servidor, então os jobs e storages já existentes não mudam (um storage sem pasta continua partindo da pasta do usuário). A lista de storages mostra a pasta junto do endereço (ex.: `nas:22 › /srv/backups`).
- **Acessos do SFTP testam a gravação:** cadastrar ou trocar a senha de um acesso, e o **Testar** de um storage SFTP salvo, agora gravam na pasta do storage em vez de só fazer o login. Um usuário sem permissão de gravação é barrado antes de ser salvo.

## [0.0.53] - Nome e e-mail do AD no login da empresa
- **Nome completo e e-mail de quem entra pelo login da empresa:** quando o provedor (AD FS, Entra ID) não manda o nome ou o e-mail, o Coruja busca o que faltou no Active Directory, pela conexão de **Usuários › Active Directory** (`displayName`, `givenName`, `sn` e `mail`). Vale mesmo com o login pelo AD desligado na tela: a conexão serve só para consultar. O nome aparece no menu e em **Minha conta**, e o e-mail é o usado no 2FA por e-mail. Os dados são atualizados a cada login.
- **O UPN de domínio interno não vira e-mail:** um UPN como `usuario@empresa.intra` ou `usuario@empresa.local` não recebe e-mail e deixou de ser usado como endereço. O e-mail vem da declaração `email` do provedor ou do AD.
- **Mais declarações de nome:** além de `name`, `given_name` e `family_name`, o Coruja aceita as variações que o AD FS manda conforme as regras de emissão (inclusive `unique_name` com o nome de exibição, quando não é um login).
- O login pelo AD (LDAP) já trazia o nome completo e o e-mail do AD; continua igual.

## [0.0.52] - Destinatários com e-mail e Telegram, e por agente
- **Um cadastro só para quem recebe:** em **Notificações › Destinatários**, cada destinatário (pessoa, equipe, cliente ou grupo) tem um nome e, juntos, os **e-mails** e/ou os **IDs do Telegram** dele, digitados ali mesmo. **Testar os IDs do Telegram** manda uma mensagem a cada ID antes de salvar, e **Enviar teste** manda um relatório de exemplo pelos dois caminhos. A estratégia, o job e o agente escolhem destinatários, e cada um recebe por tudo o que tem cadastrado. Se só um caminho falhar, o envio fica anotado no histórico e não se repete (não duplica no que chegou).
- **Remetentes só com quem envia:** o bot do Telegram fica só com o token; os destinatários saíram de lá.
- **Conversão automática:** as listas de e-mail e de Telegram viram destinatários com os mesmos nomes, e cada destinatário que estava no bot vira um destinatário próprio (se nenhum outro já tiver o mesmo ID). A estratégia, os jobs e os agentes continuam escolhendo os mesmos.
- **Cada agente pode ter os próprios destinatários:** em **Agentes**, o ícone do sino escolhe destinatários que recebem, **além** dos da Estratégia:
  - os avisos **a cada job** dos jobs desse agente, nos mesmos eventos (falha, aviso e/ou sucesso) e com os mesmos anexos (PDF da execução e log). Valem os eventos do job, se ele for personalizado, ou os da Estratégia, mesmo com o aviso a cada job da Estratégia desligado;
  - o aviso de **agente offline** desse agente, no prazo escolhido na Estratégia, mesmo com esse aviso desligado lá.
- Assim, cada cliente recebe só o que é dos servidores dele, e você continua recebendo tudo pela Estratégia. Um destinatário escolhido nos dois lugares recebe uma vez só, e um job em **Não avisar** não avisa ninguém. O resumo consolidado continua só com os destinatários da Estratégia.
- A linha de cada agente mostra os destinatários dele. Excluir um destinatário ou um agente desfaz a ligação.

## [0.0.51] - Faxina dos jobs excluídos
- **O agente apaga os catálogos e o retrato de um job excluído:** esses arquivos (usados na restauração e no incremental) ficavam para sempre no disco do agente depois que o job era excluído ou passado para outro agente. Agora, quando um job some da lista enviada pelo Server, o agente anota a data e, **7 dias depois**, apaga os catálogos e o retrato dele. Se o job voltar nesse meio-tempo (um agente ligado por engano a outro Server, ou um Server com o banco restaurado de um backup), nada é apagado. Só a lista do Server conta: o agente nunca decide sozinho, pela lista que guarda no disco, que um job sumiu. Um job em execução nunca é tocado. Os backups em si (no agente e nos storages) **não** são apagados.

## [0.0.50] - Reconexão dos agentes
- **Agentes voltam sozinhos depois de uma queda de rede:** quando a rede entre o Server e os agentes caía sem fechar as conexões (queda de link, VPN, firewall que esquece as conexões), o Server encerrava o canal por falta de sinal, mas a conexão TCP morta continuava "aberta" e o discador não tentava de novo. Os agentes ficavam offline até o sistema operacional desistir da conexão (de 15 a 30 minutos) ou até o Server ser reiniciado. Agora, quando a sessão de um agente acaba, o Server fecha a conexão junto e volta a discar em segundos. Além disso, o Server testa as conexões com os agentes a cada 30 s e derruba as mortas em menos de um minuto.
- **Repositório YUM:** o `.repo` publicado passa a renovar a lista de pacotes a cada 5 minutos (`metadata_expire=300`). Antes, o cache padrão do `yum` (de 6 a 48 horas) fazia o `yum update` dizer que não havia atualização logo depois de uma versão nova. O comando de atualizar no site e na documentação passa a ser `yum clean expire-cache && yum update`, que funciona do CentOS 7 ao 10.

## [0.0.49] - Retrato compacto
Medido com 1 milhão de arquivos (caminhos de ~95 caracteres), na mesma máquina:

| | 0.0.48 | 0.0.49 |
| :--- | ---: | ---: |
| Pico de memória do agente (incremental) | 1,7 GiB | 436 MiB |
| Memória por arquivo no retrato | ~400 bytes | ~110 bytes |
| Incremental sem mudanças | 44 s | 18 a 26 s |
| Abrir o catálogo de um backup (restauração) | 9,2 s | 1,5 s |
| Listar uma pasta na página Restaurar | 0,25 s | 0,002 s |
| Versões de um arquivo, por catálogo (pior caso) | 9,2 s e o catálogo inteiro na memória | 0,9 s, em fluxo e em paralelo |

- **Retrato e catálogo agrupados por pasta:** o retrato do incremental e o catálogo de cada backup guardavam cada item com o caminho completo, num mapa. Agora o caminho de cada pasta é guardado uma vez, os nomes ficam lado a lado num único bloco de memória e os dados de cada item numa estrutura enxuta, com busca binária dentro da pasta. No incremental, o espaço do retrato novo é reservado de uma vez, pelo tamanho do anterior.
- **Formato binário em fluxo:** o retrato e os catálogos do agente são gravados e lidos pasta a pasta, sem montar o JSON inteiro na memória. Os retratos e catálogos gravados pelas versões anteriores continuam legíveis, também em fluxo: **a atualização não força um backup full** e os backups antigos continuam navegáveis e restauráveis.
- **Listar uma pasta na página Restaurar** passou a olhar só a pasta pedida e as que estão dentro dela, em vez de percorrer o catálogo inteiro.
- **Versões de um arquivo:** cada catálogo é lido em fluxo até passar da pasta do arquivo, sem ser carregado inteiro, e os catálogos são lidos em paralelo.
- **O catálogo que vai dentro dos backups em pasta** (no storage) continua em JSON, para qualquer agente restaurar. Ele agora é gravado item a item, sem montar o JSON inteiro na memória.
- Voltar o agente para uma versão anterior faz o próximo backup de cada job incremental ser full: o agente antigo não lê o formato novo do retrato.

## [0.0.48] - Desempenho em volumes grandes
Medido numa massa de 2,5 GiB com 200 mil arquivos (1 GiB de logs, 1 GiB de vídeo e 200 mil documentos pequenos), na mesma máquina:

| Fase | 0.0.47 | 0.0.48 |
| :--- | ---: | ---: |
| 1 GiB de logs | 71 s | 7 s |
| 1 GiB de vídeo (não comprime) | 61 s | 8 s, já com a conferência |
| 200 mil arquivos pequenos | 116 s | 7 a 11 s |
| Conferência do arquivo gerado | 45 s | 5 s |
| **Backup completo da massa** | **295 s** | **40 a 74 s** (nesta VM, o resto é espera de disco) |
| Hashes do envio às nuvens | 41 MB/s, antes do envio | 161 MB/s, durante o envio |
| 400 MiB para o Google Drive | 26,5 s | 17 s |
| 400 MiB para o OneDrive | 48,8 s | 22 s |

- **Compressão em paralelo:** cada bloco de 64 MiB do `.tar.gz` é comprimido em pedaços de 1 MiB por vários núcleos ao mesmo tempo. O arquivo continua sendo um `.tar.gz` comum, com os mesmos blocos: `tar -xzf`, `gzip -t`, `pigz`, os agentes antigos e as restaurações leem igual, e o tamanho final é praticamente o mesmo.
- **O backup não toma a máquina:** a compressão e a conferência usam **metade dos núcleos (de 1 a 8)**, para não disputar a CPU com os serviços do servidor. `CORUJA_THREADS` (no ambiente ou no `coruja-agent.conf`) muda o número.
- **Arquivos pequenos lidos à frente:** a varredura das pastas e a leitura dos arquivos de até 1 MiB correm à frente, vários ao mesmo tempo (no máximo 64 MiB em memória), em vez de um arquivo por vez esperando o disco. O tar continua sendo escrito na mesma ordem.
- **Hashes em paralelo:** o SHA-256 do arquivo e o de cada bloco são calculados em goroutines à parte, sem segurar a gravação. Isso dobrou a velocidade com dados que não comprimem (vídeos, arquivos já compactados).
- **Conferência em paralelo:** o arquivo gerado é relido bloco a bloco por vários núcleos, cada bloco conferido pelo SHA-256 gravado na geração e com todos os itens do tar lidos. Os blocos cobrem o arquivo inteiro, então isso equivale a conferir o SHA-256 do arquivo.
- **Envio às nuvens sem releitura prévia:** os hashes que as nuvens conferem (MD5, SHA-1, QuickXor, o do Dropbox e o SHA-256) agora são calculados **durante o envio**, pedaço a pedaço, enquanto o pedaço sobe. Antes, o arquivo inteiro era relido só para isso antes do primeiro byte subir (num backup de 100 GB, uns 40 minutos). O QuickXor do OneDrive ficou 38 vezes mais rápido (mesmo resultado, conferido com os vetores do rclone).
- **Pedaços maiores para as nuvens:** Google Drive de 8 para 64 MiB, OneDrive de 10 para 56,25 MiB e Dropbox de 8 para 64 MiB por requisição; medidos com contas reais. O tamanho vem do Server, então os agentes antigos também ganham.
- **S3 com mais partes em voo:** até 128 MiB em partes sendo enviadas ao mesmo tempo (eram 64 MiB). Nos arquivos acima de 16 GB, que usam partes de 64 MiB, antes subia uma parte por vez, agora sobem duas. Não deu para medir o ganho aqui, porque o link deste servidor satura antes.
- **Correções encontradas no caminho:**
  - O backup em pasta podia travar para sempre, raramente: um worker que começasse depois do fim da varredura lia um canal nulo.
  - Depois de uma falha de rede no envio às nuvens, a nova tentativa podia mandar bytes trocados, porque o cliente HTTP ainda lia o pedaço anterior do mesmo buffer. A conferência pegaria o erro, mas o envio falharia à toa.
- **Memória:** o retrato do incremental e o catálogo ocupam ~1,2 KB por arquivo no pico (1 milhão de arquivos ≈ 1,2 GB). Reduzir isso exige mudar o formato do retrato e fica para uma próxima versão.

## [0.0.47] - Vários storages por job
- **Cópias em outros storages:** além do storage principal, o job pode mandar o mesmo backup para até **3 outros storages** (outra nuvem, outro storage de rede, S3...), na etapa **Storage** do editor, em **Cópias em outros storages**. Cada cópia tem o storage, o acesso e o compartilhamento ou bucket (nos de rede e no S3), a pasta e a **retenção dela**. Depois do principal, o arquivo vai a cada cópia e é conferido lá como no principal (quickXor no OneDrive, MD5 no Google Drive, SHA-256 no S3...), e a retenção de cada uma roda só depois do envio conferido. Validado com Google Drive, OneDrive e Amazon S3 reais no mesmo job.
- **Uma cópia que falha não derruba o backup:** a execução termina **com aviso**, o motivo aparece no log e no detalhe da execução (cada cópia com o caminho e como foi conferida, ou o erro), e o arquivo do agente **não é apagado** (mesmo com "não guardar no agente") enquanto o principal e todas as cópias não o tiverem conferido.
- **Incrementais nas cópias:** antes de um incremental, o agente confere a cadeia também em cada cópia; se faltar uma parte numa delas (uma cópia nova ou um envio que falhou), o backup vira full e todas recebem uma cadeia nova.
- **Restauração pela cópia:** se o arquivo não estiver mais no storage principal (ou ele estiver fora do ar), a extração, a restauração de arquivos e a de bancos buscam nas cópias, conferindo pelo SHA-256 da execução. **Baixar da nuvem** também busca na cópia quando o principal não tem o arquivo, e cada cópia na nuvem tem o próprio **Baixar desta cópia**.
- **Reenviar à cópia:** no detalhe da execução, cada cópia aparece com a situação; a que falhou tem **Reenviar à cópia** (o arquivo do agente vai de novo e é conferido lá), e uma cópia criada depois do backup tem **Enviar a esta cópia**. Quando o único aviso da execução era a cópia, ela volta a **Sucesso** depois do reenvio; com "não guardar no agente", o arquivo local sai quando o principal e todas as cópias o têm.
- **Restaurar e Histórico com as cópias:** a página Restaurar confere cada backup também nas cópias (um backup que só existe numa cópia continua restaurável), e a coluna Storage do Histórico mostra "+ N cópias conferidas" ou quantas ficaram sem o arquivo.
- A lista de jobs mostra "+ N cópias" ao lado do storage; a revisão do editor lista as cópias. Um storage usado numa cópia não pode ser excluído (e entra na contagem de jobs dele e dos acessos).
- Regras: as cópias valem no formato **.tar.gz** gerado no agente (o backup em pasta e a gravação direta no storage vão só para o principal), não podem repetir o lugar do principal nem de outra cópia, e jobs com várias etapas guardam as cópias no job principal (as etapas as herdam). Exige agente 0.0.47.

## [0.0.46] - Login federado pela tela de login
- **Login federado pela tela de login:** os provedores OAuth / OpenID Connect (AD FS, Entra ID, Keycloak, Outro) agora aceitam o **usuário e a senha digitados na própria tela de login do Coruja**: o Coruja os manda ao provedor (`grant_type=password`, com o ID e o segredo do cliente), que confere; o Coruja não grava a senha. Sem botão extra na tela. Campo novo **Domínio do login** completa quem digita só o usuário (`maria` → `maria@empresa.com.br`). O modo **botão** (pelo site do provedor) continua disponível para quem usa o MFA do provedor, e é o único do Google. Provedores já cadastrados passam ao modo senha (o Google continua no botão). **Testar login** no modo senha pede um usuário e senha ali mesmo. Contas com MFA, contas bloqueadas, senha vencida, segredo errado e cliente sem o fluxo de senha liberado têm mensagens próprias.
- **A senha não vai ao provedor errado:** quem digita `usuario@dominio` só é enviado aos provedores daquele domínio (domínio do login ou domínios permitidos). Um usuário cujo provedor foi removido passa a ver o motivo real (login já usado por outro usuário) em vez de "usuário ou senha incorretos".

## [0.0.45] - Amazon S3 e compatíveis, e página Storages nova
- **Storage Amazon S3:** AWS e serviços compatíveis (Wasabi, Backblaze B2, Cloudflare R2, MinIO...). Cadastro com serviço, região, bucket, classe de armazenamento e a chave de acesso (Access Key ID e Secret Access Key, cifrados). O agente envia direto ao bucket, em partes e com reenvio da parte que falhar; cada parte vai assinada com o SHA-256 do conteúdo, e o S3 a recusa se chegar diferente, então a conferência não precisa baixar o arquivo de volta (na AWS, isso seria tráfego de saída cobrado). Retenção, cadeia de incrementais, formato pasta aberta (cópias dentro do serviço), restauração seletiva (lê só o trecho necessário) e escolha da pasta no job funcionam como nos outros storages. Erros explicados: chave inexistente, segredo errado, sem permissão, bucket inexistente, região errada e relógio do agente errado. Assinatura AWS Signature V4 feita só com a biblioteca padrão, conferida contra os vetores oficiais da AWS. Exige agente 0.0.45.
- **Vários buckets por storage:** o storage S3 é a conta (AWS ou o endereço do compatível) e a chave é o acesso; o **bucket é escolhido no job**, numa lista com os buckets que a chave enxerga (como o compartilhamento do SMB), e depois a pasta dentro dele. A região de cada bucket da AWS é descoberta sozinha, então buckets em regiões diferentes funcionam com a mesma chave. Sem a permissão de listar os buckets, o nome é digitado.
- **Cadastro do S3 sem rolagem:** o formulário fica em duas colunas (storage à esquerda, chave e teste à direita). A lista de agentes do teste marca os que ainda não suportam S3 (com a versão) e já escolhe um que suporte.
- **Página Storages reorganizada:** resumo no topo (quantos storages, quantos com problema, espaço usado nas nuvens e jobs gravando), busca por nome, conta, endereço ou acesso, filtros (Todos, Nuvens, Rede, Com problema, Sem uso) e uma lista compacta agrupada em Nuvens e Servidores e rede, com o uso de espaço, os jobs e a situação de cada um numa linha. Os acessos abrem ao clicar; storages com problema aparecem primeiro e com o erro na própria linha. No celular, cada storage vira um cartão compacto.
- A etapa Storage do editor de jobs não tem mais barra de rolagem: as opções de retenção ficam lado a lado.

## [0.0.44] - Login federado (OAuth / OpenID Connect)
- **Login pelo serviço de login da empresa:** aba nova **Usuários › OAuth / OpenID Connect**, com modelos para **AD FS** (Windows Server), **Microsoft Entra ID**, **Google**, **Keycloak** e **Outro** (preencher à mão). Cada provedor ligado ganha um botão **Entrar com…** na tela de login; a senha é digitada no site do provedor, nunca no Coruja. Os campos vêm preenchidos com o que cada provedor costuma usar (servidor do AD FS, ID do locatário do Entra ID, endereço e realm do Keycloak), com o passo a passo do que cadastrar no provedor e o **endereço de retorno** pronto para copiar.
- **Testar conexão** confere a configuração do provedor, as chaves de assinatura e o ID e o segredo do cliente. **Testar login** faz um login de verdade e mostra o que o provedor mandou (login, nome, e-mail e **grupos**) e o perfil que a conta receberia, com botões para dar acesso direto ao grupo, ao usuário ou ao domínio.
- **Permissões** por grupo, usuário ou domínio do e-mail (Administrador, Operador ou Somente leitura; vale o maior). Opção de aceitar só e-mails de certos domínios. Os usuários são criados no primeiro login, marcados **SSO** na lista; perfil, nome e e-mail vêm do provedor. O 2FA do Coruja continua valendo para quem o ativou.
- **Correção:** mudar as permissões ou a conexão do Active Directory desconectava também o administrador que fez a mudança, quando ele mesmo tinha entrado pelo AD ("sessão inválida ou expirada" logo depois de salvar). Agora a sessão de quem faz a mudança continua, e o perfil dele é conferido na hora no AD: ele só sai se a mudança tirar o próprio acesso (ou desligar o AD). Os outros usuários do AD continuam sendo desconectados, para o novo perfil valer no próximo login. Vale também para o login federado.
- **Segurança:** fluxo de código com PKCE, `state` e `nonce` de uso único presos ao navegador, assinatura do token conferida pelas chaves do provedor (sem `none` nem HMAC) e rotação de chaves automática, sem biblioteca nova. O segredo do cliente fica cifrado e nunca volta para a tela. Mudar permissões ou desligar o provedor encerra as sessões de quem entrou por ele; remover o provedor desativa os usuários dele. Os usuários locais continuam entrando mesmo com o provedor fora do ar.

## [0.0.43] - Active Directory, remetentes, 2FA por e-mail e estratégia de notificação com relatórios novos
- **Estratégia de notificação:** a aba **Estratégia** (no lugar de Regras) define, de uma vez: **a cada job** (falha, aviso e/ou sucesso), **resumo consolidado** (um ou mais horários por dia, com o ciclo indo do horário anterior até o atual, espera opcional pelos jobs ainda rodando e "só se houver problema") e **agente offline**, cada um com as listas de e-mail e/ou Telegram. Cada job pode seguir a estratégia, ter a sua própria ou não avisar (etapa **Revisão** do editor). As regras antigas são convertidas sozinhas na atualização. As etapas de um job com várias etapas não avisam mais uma a uma.
- **Relatório por e-mail novo:** resumo executivo (jobs processados, sucesso, avisos, falhas, em andamento, taxa de sucesso, tempo total de processamento e da 1ª à última execução), gráficos embutidos (distribuição por estado com a taxa de sucesso e os últimos 14 dias), a lista das execuções com tipo (Full/Incremental), estado, início, duração, tamanho, storage e o erro de cada uma, nuvens e agentes.
- **Anexos:** o resumo leva o **relatório completo em PDF** (agora com o detalhe de cada execução e as últimas linhas do log das que falharam) e os **logs das execuções** num `.zip` (um arquivo por execução, inclusive das etapas). O aviso de cada job leva o **PDF da execução** (com o log) e o **log completo**. Nomes de anexo com acento chegam inteiros (RFC 2231).
- **Telegram mais direto:** o resumo traz o nome do sistema, data, totais e status geral, e só os jobs que precisam de atenção, cada um com o motivo, numa mensagem só. O aviso de cada job é uma mensagem curta com o motivo da falha.
- **Configurações recolhidas:** depois de salvas, a conexão com o Active Directory e os remetentes (e-mail e Telegram) ficam recolhidas num resumo, sem campos abertos e com os segredos ocultos, com os botões **Editar**, testar e remover. O teste usa os dados salvos, sem pedir a senha de novo. O campo "Base de busca" do AD saiu: usuários e grupos são procurados no domínio inteiro.
- **Identidade visual em todos os e-mails:** o e-mail de teste do remetente e o do código de verificação (2FA) agora seguem o tema definido pelo administrador (logo, cores e rodapé), como os relatórios e os PDFs.
- Correção: o formulário de remetentes não perde mais o que está sendo digitado quando a página se atualiza sozinha.
- **Remetentes centralizados:** em **Notificações › Remetentes**, um servidor de e-mail (SMTP) e um bot do Telegram para o sistema inteiro. E-mail: servidor, porta (587, 465, 25 ou outra), segurança (STARTTLS, SSL/TLS ou nenhuma), autenticação (usuário e senha, ou nenhuma), remetente, nome de exibição e **Responder para** (Reply-To), com **Enviar e-mail de teste** a um endereço escolhido e erros explicados (DNS, porta, certificado, autenticação). Telegram: token do bot e os **destinatários** (nome + ID de pessoa, grupo ou canal), com adicionar, editar, remover e testar um ou todos. Senha e token ficam cifrados e nunca voltam para a tela.
- **Destinatários:** a aba Canais vira **Destinatários**, com listas de e-mails ou de destinatários do bot. Os canais antigos (cada um com o próprio SMTP ou token) são convertidos sozinhos na atualização.
- **2FA por e-mail:** além do aplicativo autenticador, o código do 2FA pode chegar por e-mail (disponível quando o remetente de e-mail estiver configurado). Vale 10 minutos, serve uma vez, tem **Reenviar** e códigos de recuperação. O e-mail do usuário é confirmado na ativação; os usuários locais informam o e-mail em Minha conta, e os do AD usam o do AD.
- **Login pelo Active Directory, configurado pela tela:** em **Usuários › Active Directory**, o administrador informa o servidor, a segurança (LDAPS na 636, StartTLS na 389 ou sem criptografia), o domínio e uma conta de consulta. A senha fica cifrada no banco e nunca volta para a tela. **Testar conexão** mostra cada etapa (DNS, porta, TLS, login da conta, base) e diz exatamente qual falhou e por quê.
- **Diretório e permissões:** árvore do AD que abre e recolhe (OUs, contêineres, grupos e usuários), busca por nome, login ou e-mail, e **Dar acesso** a grupos ou usuários como Administrador, Operador ou Somente leitura. Grupos dentro de grupos contam, vale o maior perfil, e quem não tem permissão não entra. **Conferir o acesso de um usuário** mostra o perfil que ele receberia, sem pedir a senha.
- **Login:** `usuario`, `DOMINIO\usuario` ou `usuario@dominio`, com a senha do Windows. O usuário é criado no primeiro login (marcado **AD** na lista), e o perfil e o nome vêm do AD a cada login. Conta desativada, bloqueada ou com senha vencida é recusada com o motivo. O 2FA do Coruja continua disponível para quem entra pelo AD.
- **Segurança:** os usuários locais continuam entrando mesmo com o AD fora do ar, e o Coruja sempre mantém pelo menos um **administrador local** ativo. Mudar as permissões ou a conexão encerra as sessões de quem entrou pelo AD. A senha nunca aparece em logs nem na auditoria.
- Novo componente de abas, usado em Usuários e Notificações.

## [0.0.42] - Domínio próprio corujabackup.com.br e página Sistema
- **Endereço oficial novo:** o site do projeto e o retorno do login das nuvens passam para **https://corujabackup.com.br** (antes, `coruja.henrique.tec.br`). As contas já conectadas continuam funcionando sem reconectar: o retorno só é usado no momento do login.
- **Página Sistema (Administração):** o endereço de retorno do login das nuvens (Google Drive, OneDrive, Dropbox) deixa de ficar no código e vira configuração, na página nova **Administração › Sistema**: a instalação já vem com `https://corujabackup.com.br`, e trocar vale no próximo login, sem atualizar o Server. O botão **Testar endereço** confere se as três páginas de retorno respondem nele antes de salvar; salvar sem testar (ou deixar vazio, o que desliga o login pelo botão) pede confirmação. O **endereço público do sistema** (links nos e-mails) sai de Notificações e vai para essa mesma página. A variável `CORUJA_OAUTH_BROKER` deixa de existir.

## [0.0.41] - Restaurar com 777; celular com tabelas em cartões; histórico com tipo e storage; seletor de compartilhamentos
- **Tabelas viram cartões no celular, no sistema todo:** Painel (saúde dos jobs e "Ver em tabela"), Agentes, Jobs, Histórico, Restaurar (arquivos e bancos), Usuários, Notificações (regras e envios) e Auditoria. Cada linha vira um cartão: a primeira coluna é o título, as outras aparecem com o nome da coluna em cima, e os botões ficam no rodapé do cartão. Nenhuma página rola de lado. No computador, nada muda.
- **Site no celular e em telas médias:** o menu vira um botão **Menu** (que fecha ao escolher um item), a faixa "Projeto em desenvolvimento" fica curta e separada do cabeçalho, e os blocos de comando da instalação quebram a linha em vez de rolar de lado (o botão Copiar continua copiando o comando inteiro). Nenhuma página do site rola de lado, do celular ao computador.
- **Correção no repositório YUM: "checksum doesn't match" no `yum update`:** a cada release, o repositório assinava de novo os RPMs das versões anteriores, e como a assinatura leva a data, o arquivo mudava. Quem ainda tinha o índice anterior no cache do yum/dnf recebia "Downloading successful, but checksum doesn't match" ao atualizar. Agora um RPM que já está publicado (mesmo pacote e assinatura válida) é reaproveitado sem mudar um byte, e só os pacotes novos são assinados. Quem já pegou o erro resolve com `yum clean metadata && yum update`. O APT não era afetado.
- **Restaurar com permissões 777:** a restauração ganha a caixa **Liberar permissões (777)**: o que for restaurado fica com leitura, gravação e execução para todos os usuários da máquina, para abrir, copiar e alterar sem ser root. Vem **marcada** nas pastas (pasta de restauração, pasta escolhida do servidor, "Extrair no agente" e "Copiar a pasta para o agente") e **desmarcada** no local original, onde, se marcada, mostra o risco (o sudo recusa `/etc/sudoers` com 777, o SSH recusa chaves em `~/.ssh`, o `/etc/shadow` fica legível). Numa pasta escolhida ou no local original, o 777 vale só para os itens escolhidos e o que há dentro deles, nunca para as pastas acima. Desmarcada, cada arquivo volta com o dono e as permissões do backup, como antes. **Exige agente 0.0.41** (com um agente mais antigo, a restauração com 777 é recusada com o motivo; sem a caixa, funciona normalmente).
- **Aviso mais claro quando uma origem some:** "origem não encontrada (apagada, renomeada ou movida?): … — ficou fora deste backup; se ela mudou de lugar, atualize as origens do job". **Exige agente 0.0.41.**
- **Seletor de compartilhamentos:** no job, o campo do compartilhamento SMB ou da exportação NFS abre uma janela no estilo do seletor de pastas, com a lista que o equipamento devolve (com ícones, filtro quando há muitos e o atual marcado) e um campo para digitar o nome, em vez da fileira de etiquetas embaixo do campo.
- **Editor de job sem rolagem:** a etapa Storage foi dividida em **Storage** (storage, acesso, compartilhamento, pasta, Testar gravação, como gravar e retenção) e **Cópia local** (formato, pasta no agente e cópias que ficam lá). Storage e acesso, e compartilhamento e pasta, ficam lado a lado, e "Como gravar" vira dois cartões. Numa tela de notebook, cada etapa cabe sem barra de rolagem.
- Correção: "Pasta no exportação" passa a ser "Pasta na exportação".
- **Histórico com tipo e storage:** a lista de execuções ganha as colunas **Tipo** (Full ou Incremental) e **Storage** (o storage e, no SMB/NFS, o compartilhamento em que o backup ficou, com "enviado e conferido" ou "envio falhou"; "só no agente" quando o job não envia a um storage). O detalhe da execução mostra o storage junto do caminho. O storage é guardado na execução quando ela termina, então trocar o storage do job depois não muda o histórico; nas execuções anteriores à atualização, vale o storage que o job usa hoje.

## [0.0.40] - Testar gravação no job
- **Testar gravação no passo Storage do job:** o botão **Testar gravação** faz o agente do job gravar, reler, renomear e apagar um arquivo pequeno **na pasta final do job** (acesso + compartilhamento + pasta base + pasta do job, inclusive a automática), como num backup, criando as pastas que faltarem. Mostra na hora se o acesso escolhido tem permissão de gravar ali (e o espaço livre, quando o storage informa). Vale para storages de rede e pasta local; operadores também podem usar.

## [0.0.39] - Storage de rede = equipamento, com vários acessos
- **Um storage por equipamento, não por compartilhamento:** o storage de rede passa a ser o **equipamento** (o NAS ou servidor: tipo, endereço e porta). As credenciais viram **acessos**: um equipamento pode ter vários, um por usuário, cada um com as permissões dele (no NFS, o UID/GID de quem grava). O **compartilhamento SMB** ou a **exportação NFS** é escolhido em **cada job**, junto com o acesso, e a pasta dentro dele. Trocar a senha ou o endereço do NAS passa a ser feito num lugar só.
- **Procurar compartilhamentos:** no job, **Procurar…** pede ao equipamento a lista de compartilhamentos (SMB; os administrativos, como `C$`, ficam de fora) ou de exportações (NFS, como no `showmount -e`), com o acesso escolhido. O teste do storage e de cada acesso entra com o usuário e mostra o que achou. **Exige agente 0.0.39** para listar (com agente antigo, digite o nome).
- **Acessos na tela Storages:** cada equipamento lista os acessos, com testar, editar (senha vazia mantém a atual), excluir (só se nenhum job usar e não for o último) e **+ Acesso**.
- **Sem reconfigurar nada:** na atualização, o Server junta os storages antigos do mesmo equipamento num só, credenciais iguais viram um acesso só, e o compartilhamento e a pasta base de cada storage antigo vão para os jobs que o usavam. O caminho de cada job fica idêntico: nenhum backup muda de lugar e as cadeias de incremental continuam.

## [0.0.38] - Assistente de agente: pacote .deb/.rpm só configura token e porta
- **Assistente de agente, pacote .deb/.rpm:** as opções "pacote .deb" e "pacote .rpm" viram uma só, **pacote .deb ou .rpm**, que mostra só o comando que grava o **token e a porta** no `/etc/coruja-agent/coruja-agent.conf` e reinicia o serviço (igual ao gerador da página de instalação do site), sem a instalação do pacote no meio. O firewall vira um lembrete de liberar a porta só para o IP do Server, e um link leva ao guia de instalação do pacote.

## [0.0.37] - Repositório APT e YUM, página de instalação e cadeia incompleta no Restaurar
- **Restaurar marca o que não pode ser restaurado:** ao abrir um job, o Server confere onde os backups ficam (a pasta do backup local e o storage de rede, pelo agente; a nuvem, ele mesmo) o que ainda existe. Na linha do tempo, um backup cujo arquivo foi apagado aparece riscado, com **⚠ arquivo apagado**, e um incremental cujo full (ou outro incremental antes dele) sumiu aparece com **⚠ cadeia incompleta**; ao escolher um deles, o aviso diz qual arquivo falta e o que fazer. Se algum lugar não responder (agente offline, storage fora do ar), nada é marcado e a página diz o motivo. **Exige agente 0.0.37** para a conferência.
- **Repositório APT e YUM do agente:** `apt-get install coruja-agent` / `yum install coruja-agent`, com atualizações por `apt-get upgrade` / `yum update`. O repositório fica no GitHub Pages (`https://aprendendolinux.github.io/corujabackup/`), é assinado com GPG (o `Release` do APT, o `repomd.xml` do YUM e os próprios `.rpm`) e é publicado sozinho depois de cada release, com as 3 versões mais novas. O assistente de **Agentes › Novo agente** passa a usar o repositório. Testado em Debian 10 e 12, Ubuntu 18.04 e 24.04, CentOS 7, Oracle Linux 8, AlmaLinux 9 e Rocky 9 (instalação de uma versão e atualização para a seguinte).

## [0.0.36] - Agente sem Docker (.deb e .rpm), nome novo dos backups e cadeia conferida
- **Full sumiu? Novo full:** antes de cada incremental, o agente confere se o **full e todos os incrementais da cadeia** ainda existem onde o job guarda os backups (storage de rede, nuvem ou, sem destino, a pasta do backup local). Se faltar algum (apagado à mão, disco perdido, storage zerado), o backup vira **full** automaticamente, o log diz qual arquivo sumiu e onde, e a execução termina **com aviso** (dispara a notificação de aviso). Antes, o agente seguia fazendo incrementais que não tinham de onde ser restaurados. Se não for possível conferir (storage fora do ar, por exemplo), o incremental segue com um aviso no log. **Exige agente e Server 0.0.36** (na nuvem, o Server novo é quem informa que o arquivo sumiu).
- **Nome novo dos backups:** `<agente>_<job>_AAAA-MM-DD_HHh-MMm-SSs`, por exemplo `clubenaval337_site_2026-11-28_17h-30m-05s.tar.gz` (incremental: `…_inc.tar.gz`; full pedido à mão: `…_manual.tar.gz`; backup em pasta: o mesmo nome, sem extensão). `<agente>` é o nome do agente no painel. Dá para saber de que máquina e de qual job é um backup só pelo nome, e dois agentes com jobs de mesmo nome podem dividir a mesma pasta de storage sem que a retenção de um apague os backups do outro.
- **Sem quebrar nada:** os backups com o nome antigo (`<job>-AAAAMMDD-HHMMSS`) continuam reconhecidos na restauração, nas cadeias e na retenção (local, storage e nuvem). A cadeia da semana atravessa a atualização: o full antigo e os incrementais novos formam uma cadeia só, sem forçar um full.
- **Renomear o agente ou o job** faz o próximo backup ser full (cadeia nova com o nome novo); os backups anteriores continuam restauráveis. Antes, renomear um job deixava os incrementais seguintes sem o full na restauração.
- **Exige Server e agente 0.0.36** para o nome novo (com um deles antigo, os backups seguem no nome antigo, sem erro).
- **Agente sem Docker, em pacote .deb e .rpm:** para máquinas que não têm Docker. Instala o serviço `coruja-agent` (systemd), configurado em **`/etc/coruja-agent/coruja-agent.conf`**: o **token** e a **porta** (qualquer uma; padrão 23847), mais as opções avançadas. O serviço sobe na hora e espera o token; o Server conecta e matricula sozinho. Em **Agentes › Novo agente**, as opções **pacote .deb** e **pacote .rpm** mostram os comandos prontos (preenchendo o token e a porta do cadastro no arquivo), e a release traz os pacotes para `amd64` e `arm64`. Instalação, subida e remoção testadas em Debian 10 a 13, Ubuntu 18.04 a 24.04, Linux Mint 22, CentOS 7, Oracle Linux 7 a 9, Rocky 8 e 9 e AlmaLinux 8 a 10; o ciclo completo com systemd (matrícula, backup full e incremental, restauração, banco pela rede, atualização do pacote) em AlmaLinux 9 e Debian 12. Os backups nunca são apagados ao remover o pacote.
- **Docker opcional fora do contêiner:** o agente instalado pelo pacote sobe sem Docker; ficam indisponíveis só os bancos em contêiner e o teste de restauração real (bancos pela rede usam os clientes instalados na máquina, e a execução diz qual instalar se faltar). Na imagem, o Docker continua obrigatório.

## [0.0.35] - Agente do Server não fica mais preso num token antigo
- **Correção: agente do Server preso num token antigo:** se o Server reiniciasse antes de o agente da própria máquina (`agent`) se matricular, ele gravava um token novo, mas o agente continuava oferecendo o que leu na subida e era recusado ("token inválido, expirado ou já utilizado") até ser reiniciado também. Agora, enquanto não está matriculado, o agente relê o arquivo do token a cada conexão do Server e usa o mais novo. **Exige agente 0.0.35.**

## [0.0.34] - Jobs com várias etapas e o novo tema Coruja
- **Novo tema padrão Coruja:** preto profundo, monocromático, com detalhes dourados, sempre escuro, e a **coruja** como logo na interface, no ícone da aba e nos **e-mails e PDFs** (quando não há logo enviado). Os outros temas continuam com a corujinha desenhada nas cores de cada um (e, nos e-mails e PDFs, o nome do sistema). O tema roxo e âmbar de antes continua disponível com o nome **Ametista**; quem usava o "Ônix" (preto) passa para a Coruja automaticamente. Novo tema **Preto e Verde**, também sempre escuro.
- **Arquivos, bancos e MikroTik no mesmo job:** o novo tipo **Várias etapas** junta, num job só, pastas e arquivos, bancos de dados (em **contêiner** ou na **rede**) e roteadores MikroTik, com uma agenda, um storage e uma retenção. As etapas rodam em sequência, cada uma com o próprio arquivo de backup, histórico e restauração (tudo o que já existe nos jobs simples: incremental, formato pasta, leitura por blocos, teste de restauração do banco). Se uma etapa falhar, as outras continuam e a execução do job mostra qual falhou.
- **Editor de etapas:** no assistente do job, em Origem, adicione, renomeie, reordene e remova etapas; cada uma abre o editor de sempre (árvore de pastas, banco com teste de conexão, roteador com impressão digital). Senhas já salvas são mantidas ao editar.
- **Histórico:** a execução do job mostra o resultado de cada etapa, com acesso ao detalhe, ao log e à restauração dela; a lista, o Painel e as notificações contam a execução do job uma vez só. Em Restaurar, cada etapa aparece como "Job - Etapa".
- **Executar agora:** num job com etapas de arquivos incrementais, a escolha full/incremental vale para elas; bancos e roteadores são sempre completos.
- **Correção no compose do Server:** o serviço `permissoes` (0.0.31 a 0.0.33) falhava a partir do segundo `docker compose up` (por exemplo, ao atualizar a versão), porque não conseguia entrar nas pastas `secrets` e `tls` que o Server cria fechadas; com isso o Server não subia. Agora ele tem a capacidade `DAC_READ_SEARCH`. **Quem já usa o compose do Server:** troque a linha `cap_add: [CHOWN]` do serviço `permissoes` por `cap_add: [CHOWN, DAC_READ_SEARCH]`.
- **Exige Server e agente 0.0.34** para jobs com várias etapas (o Server recusa para agentes antigos).

## [0.0.33] - Escolher full ou incremental ao executar, e Docker obrigatório
- **Executar agora com escolha:** nos jobs de arquivos no modo full + incrementais, o botão ▶ pergunta o tipo: **pela regra do job**, **Incremental** (só o que mudou, mesmo no dia do full; vira full sozinho se não houver base válida) ou **Full**. Substitui o botão separado "Executar backup full agora". Nos outros jobs, o ▶ continua executando direto.
- **Full manual não conta como semana nova:** o full pedido à mão ganha o nome `<job>-AAAAMMDD-HHMMSS-manual.tar.gz`. Para a restauração ele é um full como outro qualquer (os incrementais seguintes partem dele); para a retenção ele entra na semana do full agendado, então "manter N semanas" continua valendo N semanas de calendário. A semana sai inteira, sem cortar nenhuma cadeia. Vale na pasta local, nos storages e nas nuvens.
- **Acesso ao Docker obrigatório:** todo agente precisa do `docker.sock` montado (- /var/run/docker.sock:/var/run/docker.sock); sem ele, o agente não sobe e o log explica o que falta. Composes, assistente de instalação e documentação foram atualizados (a caixa "vou fazer backup de bancos em contêineres" saiu: o socket vem sempre).
- **Exige agente 0.0.33** para forçar um incremental (o Server recusa para agentes antigos).

## [0.0.32] - Server com agente próprio e cinco temas novos
- **O Server já vem com um agente:** o compose do Server traz o serviço `agent`, o agente da própria máquina do Server, para ela fazer backup **dela mesma** (a pasta de dados do Server e o banco). Ele se **matricula sozinho**: o Server cria o agente `coruja-server` e entrega um token de uso único por uma pasta que só os dois contêineres montam (`/srv/coruja-server/matricula`); o agente o lê, o Server conecta pela rede interna (sem porta publicada) e o arquivo some depois da matrícula. Reiniciar não gera token novo. Variáveis novas: `CORUJA_LOCAL_AGENT`, `CORUJA_LOCAL_AGENT_NAME` e `CORUJA_LOCAL_AGENT_TOKEN_FILE` (Server) e `CORUJA_TOKEN_FILE` (agente). Passo a passo em docs/INSTALACAO.md.
- **Tema Ônix (preto):** preto profundo, monocromático (botões e destaques em branco) com detalhes dourados e tela de entrada própria. É sempre escuro: o modo claro não se aplica (Aparência avisa).
- **Correção: jobs de banco MySQL 8 em modo rede:** a imagem do agente não trazia o plugin `caching_sha2_password` (a autenticação padrão do MySQL 8), e o login falhava com "Plugin caching_sha2_password could not be loaded". Agora vem junto (pacote `mariadb-connector-c`).
- **Mais quatro temas embutidos em Aparência:** **Oceano** (azul-petróleo e coral), **Grafite** (cinza-chumbo e azul, sóbrio, bom para ambiente corporativo), **Bordô** (vinho e dourado) e **Terracota** (argila e lilás), além do Coruja e do Floresta. Cada um tem modo claro e escuro, vale para a interface, a tela de entrada, os e-mails e os PDFs, e tem o contraste conferido pelas regras WCAG AA (texto, texto secundário, botões e mensagens de erro) nos dois modos.
- **Tela de entrada no modo escuro:** o painel lateral passou a ser um degradê profundo tingido pela cor do tema, com texto claro (antes ficava claro demais, destoando do resto escuro). Vale para todos os temas, inclusive Coruja e Floresta.
- Os `id` desses temas ficam reservados: um pacote `.zip` não pode usá-los.

## [0.0.31] - Acesso padrão admin/admin e dados em pastas de /srv
- **Acesso padrão `admin` / `admin`:** na primeira subida (banco sem usuários), o Server cria o administrador `admin` com a senha `admin`. No primeiro login, o sistema **obriga a trocar a senha** (mínimo de 10 caracteres, diferente da atual) numa tela própria, antes de liberar qualquer outra; até lá, a API recusa todo o resto (só aceita ver os próprios dados e trocar a senha). Substitui o código de configuração dos logs, que só volta a aparecer se a criação do usuário padrão falhar. Numa instalação existente, nada muda. Documentado no README, em docs/INSTALACAO.md e em docs/SEGURANCA.md.
- **Composes e assistente de instalação usam pastas, não volumes:** o Server guarda os dados em `/srv/coruja-server/mysql` (banco) e `/srv/coruja-server/data` (certificado do canal dos agentes e chave de criptografia), e o agente em `/srv/coruja-agente` (credencial, agenda local e fila), ao lado da pasta de backups padrão `/srv/coruja-backups`. Fica mais simples de achar, copiar e fazer backup.
- **Sem `chown` à mão:** o compose do Server traz o serviço `permissoes`, que acerta o dono da pasta do Server (ele roda sem privilégios, como o usuário 10001) e termina; só tem a permissão de trocar o dono.
- **Instalações anteriores:** os volumes antigos continuam funcionando com o compose antigo. Para trocar, copie os dados dos volumes para as pastas antes de subir o compose novo (passo a passo em docs/INSTALACAO.md); sem isso, o Server gera um certificado novo e os agentes precisam ser matriculados de novo.

## [0.0.30] - Tela de entrada nova
- **Login com visual novo:** no computador, um painel na cor do tema com a logo, o nome do sistema e os destaques do produto, ao lado do formulário; no celular e no tablet, uma faixa na cor do tema com o cartão de login por cima. Tudo segue o tema ativo (cores e logo da página Aparência), inclusive no modo escuro.
- **Formulário mais fácil:** ícones nos campos, botão para mostrar/ocultar a senha, aviso de **Caps Lock ativado**, botão com "Entrando…" enquanto confere. A verificação em duas etapas ganhou tela própria, com o código em destaque e **Voltar** para entrar com outro usuário. A configuração inicial usa o mesmo visual.

## [0.0.29] - Backup em pasta, com os arquivos abertos
- **Novo formato: pasta com os arquivos abertos.** Nos jobs de pastas e arquivos que gravam na pasta do agente ou num storage de rede (SFTP, FTP, SMB, NFS ou pasta local), o job pode escolher, em **Storage → Formato do backup**, entre o **.tar.gz** (como sempre) e uma **pasta** por execução (`<job>-AAAAMMDD-HHMMSS/`) com a árvore original, arquivo por arquivo: dá para abrir e copiar sem o Coruja. Nas nuvens, continua só o `.tar.gz`.
- **Nada pela metade:** a pasta é gravada com nome provisório (`.coruja-part`) e só ganha o nome final quando todos os arquivos foram gravados e conferidos (cada um relido do destino e comparado pelo SHA-256 da origem, na conferência completa; ou pelo tamanho, na rápida). Falha ou cancelamento apagam a provisória, inclusive no SMB, onde o arquivo aberto na hora do cancelamento segurava a pasta.
- **Incremental com links físicos:** no modo full + incrementais, o que não mudou desde a pasta anterior vira um **link físico** para o arquivo dela, sem ocupar espaço de novo. Cada pasta continua completa por si (abrir qualquer uma mostra tudo, e a retenção apaga pastas antigas sem estragar as novas). Funciona na pasta local e no SFTP (OpenSSH); no NFS, o agente usa o LINK do NFSv3. **SMB e FTP não têm link físico:** cada pasta é uma cópia completa, e a interface avisa.
- **Catálogo dentro da pasta** (`.coruja-catalogo.json.gz`): SHA-256, permissões, dono, data e o destino dos links simbólicos de cada item, que SMB e FTP não guardam. A restauração pelo Coruja reaplica tudo, e um agente reinstalado (sem o catálogo dele) usa o da pasta, conferido pelo SHA-256 registrado na execução. Na pasta local, dono, permissões, datas e links simbólicos também ficam nos próprios arquivos; a pasta de cada execução fica só com o dono (700).
- **Restaurar e baixar** funcionam como nos `.tar.gz` (Navegar e restaurar, versões, download, pasta escolhida, local original), lendo direto os arquivos marcados, cada um conferido pelo SHA-256 do catálogo **antes** de ser gravado. "Extrair no agente" vira **Copiar a pasta para o agente**. A retenção conta pastas (e os `.tar.gz` antigos do mesmo job, se o formato mudou).
- **Exige Server e agente 0.0.29** (o Server recusa o formato para agentes mais antigos). Trocar o formato de um job faz o próximo backup ser completo.

## [0.0.28] - Restaurar direto da nuvem, lendo só o necessário
- **Restaurar direto da nuvem:** quando o backup não está mais no agente (job sem cópia local, ou a retenção local já o removeu) e foi para uma conta de nuvem (Dropbox, Google Drive ou OneDrive), a restauração, a extração e o download buscam o arquivo sozinhos: o agente pede ao Server, que o lê da nuvem (só ele tem as credenciais) e o entrega num canal próprio. O agente só recebe arquivos dos próprios jobs que constam como enviados à nuvem. Antes, a restauração falhava pedindo para baixar os arquivos à mão.
- **Backup em blocos, com índice:** os backups de pastas e arquivos agora são gravados em blocos gzip independentes de ~64 MB, e o catálogo guarda onde cada arquivo está. Continua sendo um `.tar.gz` comum (`tar -xzf`, `gzip -t`), só ~0,1% maior. Para restaurar ou baixar poucos arquivos, o agente lê **só os blocos onde eles estão**: um arquivo de 10 MB dentro de um backup de 100 GB na nuvem baixa ~64 MB, não 100 GB (vale também no disco do agente e nos storages de rede). Cada bloco é conferido pelo SHA-256 do catálogo **antes** de ser usado. Os incrementais reaproveitam o índice do full para o que não mudou.
- **Sem precisar de espaço para o backup inteiro:** a restauração e o download por seleção leem em fluxo, sem gravar o arquivo de backup no agente. Em backups anteriores a esta versão (sem índice), a leitura para assim que todos os itens escolhidos foram encontrados. O log mostra quantos blocos e quantos bytes foram lidos.
- **Exige Server e agente 0.0.28.** A extração completa e a restauração de bancos ainda trazem o arquivo inteiro (precisam dele todo), agora também da nuvem, com o andamento a cada 10%.

## [0.0.27] - Restaurar numa pasta escolhida
- **Restaurar numa pasta escolhida do servidor:** na restauração dos itens marcados (e em "Restaurar esta versão"), a nova opção **Numa pasta do servidor** abre o navegador de pastas do agente, com o espaço livre do disco e a criação de pasta nova. Os itens entram na pasta a partir de onde estavam (ex.: `/home/ana/.ssh` → `/root/restaurado/.ssh`); arquivos com o mesmo nome lá são substituídos e o resto da pasta não é tocado. Só administradores, com confirmação e registro na auditoria; precisa do volume `/:/host-rw` e respeita `CORUJA_BACKUP_ROOTS`. **Exige agente 0.0.27.**

## [0.0.26] - Desmarcar subpastas e padrões de exclusão
- **Desmarcar subpastas na árvore:** dentro de uma pasta marcada, desmarque uma subpasta ou um arquivo para deixá-lo de fora (aparece riscado, com "fica de fora"). Dá para marcar de novo algo dentro de uma subpasta desmarcada. O total estimado já desconta o que ficou de fora, e o que foi desmarcado aparece na lista do job como "Fica de fora", com ✕ para voltar a incluir.
- **Exclusões só por padrão:** a seção virou "Padrões de exclusão", com apenas o botão "Adicionar um padrão": `*.log` (arquivos por nome), `cache/` (pastas com esse nome, em qualquer lugar) e `*/www/tmp/` (pastas por caminho).
- **Padrões de pasta (`cache/`, `tmp/`) no agente:** antes, um padrão terminado em `/` nunca batia. **Exige agente 0.0.26** (o Server recusa salvar esses padrões para agentes mais antigos, para não ignorá-los sem avisar).

## [0.0.25] - Instalação guiada, cancelamento imediato e tamanho das pastas
- **Cancelar backup agora vale na hora:** antes, o agente só via o pedido de cancelamento entre um arquivo e outro, então no meio de um arquivo grande (dezenas de GB) o cancelamento demorava minutos e a tela não dava nenhum sinal. Agora a leitura para em menos de um segundo, o log mostra "cancelamento pedido" e, até o agente confirmar que parou, a execução aparece como **"Cancelando…"** para todos (Histórico, Jobs e detalhe, com a faixa "Cancelando, aguarde…"), mesmo fechando e abrindo a janela. O arquivo incompleto é apagado. Vale também para restaurações e downloads. **Exige agente 0.0.25.**
- **Tamanho das pastas no seletor do que salvar:** cada pasta mostra o tamanho, calculado pelo agente em segundo plano (a árvore abre na hora, com "calculando…" em cada pasta). O rodapé mostra o total estimado do que está marcado. O cálculo não atravessa para outras partições, ignora `/proc`, `/sys` e `/dev`, conta hard links uma vez só, roda com prioridade de disco ociosa e para em 20 s por pasta (aí mostra "mais de X"). O resultado fica guardado por 5 minutos. **Exige agente 0.0.25** (com agente antigo, os tamanhos simplesmente não aparecem).
- **Instalação do agente mais simples:** o assistente de novo agente agora pergunta primeiro como você quer instalar (**docker-compose.yml** para Portainer/docker compose ou **docker run**) e mostra só o comando escolhido, já com o token. O acesso ao Docker (para bancos em contêineres) virou uma caixa de marcar, em vez de uma linha comentada, e o comando `docker run` saiu quebrado em linhas, sem rolagem lateral.

## [0.0.24] - Restauração de bancos e downloads
- **Restaurar bancos de dados pela interface** (MySQL, MariaDB, PostgreSQL e MongoDB): na página Restaurar, escolha o backup, marque os bancos e restaure no mesmo servidor do job. O padrão é **num banco novo** (`<banco>_restaurado_<data>`), sem tocar no original; administradores também podem **sobrescrever o original** (o banco é apagado e recriado como no backup), com confirmação e registro na auditoria. No fim, a quantidade de tabelas/coleções é comparada com a do backup. No Histórico, **Restaurar banco…** leva direto à página.
- **Baixar pelo navegador:** na navegação de um backup, **Baixar arquivo** (um arquivo, como está) ou **Baixar .zip** (arquivos e pastas marcados), com cada item na versão daquele backup, inclusive nos incrementais. O conteúdo vem do agente em fluxo, num canal próprio que não atrapalha o resto, e nada fica gravado no Server. Endereço de uso único, registro na auditoria.
- **Restaurar esta versão** e **Baixar** direto na lista de versões de um arquivo.
- **Tamanho de cada pasta** (MB/GB e quantidade de arquivos) na navegação.
- Backups de banco anteriores a esta versão também funcionam: a lista de bancos é lida do próprio arquivo.
- **Exige agente 0.0.24** para downloads e restauração de bancos.

## [0.0.23] - Restauração por seleção
- **Nova página Restaurar:** escolha o job e um ponto na **linha do tempo** (cada backup, agrupado por dia, full ou incremental) e **navegue nos arquivos como estavam naquele momento**, pasta por pasta, com tamanho e data. Nos incrementais, o que mudou naquele backup aparece marcado.
- **Versões de um arquivo:** veja todas as versões de um arquivo nos backups do job (data, tamanho e em quantos backups aparece) e abra o backup de qualquer uma delas.
- **Restaure só o que marcar** (arquivos e pastas): numa **pasta de restauração** no agente (seguro, nada no servidor muda) ou, só para administradores, **no local original**, sobrescrevendo (com confirmação e registro na auditoria). Cada arquivo sai do pacote certo da cadeia, sem aplicar a semana inteira, e o que estiver só no storage de rede é trazido sozinho. O andamento aparece na própria janela.
- **Backups antigos:** os anteriores a esta versão não têm índice; a página oferece **Gerar índice**, que o agente monta lendo o próprio arquivo.
- No Histórico, **Navegar e restaurar arquivos** leva direto à página.
- A extração (inclusive "Extrair no agente") grava cada arquivo num temporário e o renomeia no fim, e devolve o dono original quando o agente roda como root.
- **Exige agente 0.0.23.** Depois de atualizar, o primeiro backup de cada job incremental é full (o formato interno do retrato mudou).

## [0.0.22] - Backup de MikroTik
- **Roteadores MikroTik (RouterOS 6 e 7):** novo tipo de job **Roteador MikroTik**. O agente acessa o roteador por SSH e salva o **export da configuração** (`.rsc`), o **export com dados sensíveis** (senhas e chaves) e o **backup binário** (`.backup`, cifrado com a senha do job), mais um `info.txt` com a identificação e como restaurar. Tudo num `.tar.gz` conferido, com storages, gravação direta e retenção como os outros backups.
- O `.backup` é gerado no roteador com nome temporário, baixado por SFTP e **apagado do roteador** em seguida, mesmo em caso de falha.
- **Teste pelo painel** (sem gravar nada no roteador) e **impressão digital fixada**: se a chave do roteador mudar, o backup é recusado. Mensagens claras para senha errada, SSH desligado e falta de permissão (com as políticas necessárias).
- **Restauração testada num RouterOS real:** `.backup` carregado com a senha e `.rsc` importado num roteador de fábrica. Guia em `docs/MIKROTIK.md` e no Histórico.
- **Extrair no agente** agora também traz sozinho do storage de rede um backup **completo** (antes, só os incrementais), conferido pelo SHA-256 e apagado depois. Resolve a restauração de jobs com gravação direta.
- **Exige agente 0.0.22** para jobs de MikroTik.

## [0.0.21] - Full + incrementais
- **Backups incrementais:** no job, escolha **Full + incrementais** e o dia da semana do full (padrão: domingo). Nos outros dias, só entram os arquivos novos ou alterados (pela data, tamanho e inode) e a lista do que foi apagado. Menos espaço e envios bem mais rápidos.
- **Full automático quando preciso:** no dia marcado, no primeiro backup, quando as origens ou exclusões mudam e quando o último full tem 7 dias ou mais (o do dia marcado não rodou). Na lista de jobs, **Executar backup full agora** abre uma nova semana na hora.
- **Seguro contra falhas:** o agente só considera um backup como base dos próximos depois que ele termina bem (arquivo e storage conferidos). Arquivos que não puderam ser lidos voltam no incremental seguinte.
- **Retenção por semana:** num job incremental, local e no storage, a retenção conta semanas (o full e os incrementais dela) e apaga semanas inteiras, nunca deixando um incremental sem o seu full. Jobs só de fulls continuam como antes.
- **Restauração de um incremental:** "Extrair no agente" aplica em ordem o full e os incrementais até o escolhido e remove o que foi apagado na origem. O que estiver só no storage de rede (inclusive com gravação direta) é trazido sozinho, conferido e apagado depois. O guia manual também explica a ordem.
- No Histórico, cada execução mostra se foi **full** ou **incremental**.
- O incremental é um `.tar.gz` comum (`...-inc.tar.gz`), com um `.coruja-manifest.json` na raiz.
- **Exige agente 0.0.21** para jobs incrementais (o painel avisa e não deixa salvar com um agente antigo). Jobs de banco de dados continuam sempre completos.

## [0.0.20] - Escolha do período
- **Período à escolha no Painel e no Histórico:** atalhos (Hoje, Ontem, Últimos 7, 14 ou 30 dias, Este mês, Mês passado) e um **calendário** para marcar o dia inicial e o final com cliques (até 366 dias). Os dias são contados no fuso de quem vê.
- **Painel:** indicadores, gráficos e saúde dos jobs seguem o período escolhido; as comparações usam o período anterior de mesmo tamanho, com as datas indicadas na tela. A escolha fica lembrada neste navegador (atalhos são recalculados a cada dia).
- **Histórico:** o período soma aos filtros de job e de estado; "Limpar filtros" volta a mostrar tudo. Com período, até 500 execuções por consulta (aviso quando houver mais).

## [0.0.19] - NFS, pasta local livre e gravação direta
- **NFS pela interface:** novo storage **NFS** (NFSv3). O agente fala o protocolo direto pela rede, com um cliente embutido: não monta nada na máquina, não precisa de pacotes no host nem de privilégios extras. Informe servidor, exportação e, se a exportação usar `root_squash`, o UID/GID de quem grava. O teste mostra o espaço livre da exportação. Mensagens claras para exportação não liberada, sem permissão, somente leitura, portmapper inacessível e Kerberos (não suportado).
- **Pasta local livre:** o storage "pasta local" agora é **qualquer pasta da máquina do agente** (outro disco, iSCSI ou HD USB já montados), escolhida no navegador de pastas com as partições e o espaço livre. Não precisa mais de volume em `/destinos` na stack (os storages antigos continuam funcionando). Os backups gravados nela ficam fora das origens automaticamente.
- **Gravar direto no storage:** nos storages de rede e pasta local, o job pode **gravar o backup direto no storage, sem arquivo no agente** (ideal quando falta espaço nele). O arquivo é gravado como `.coruja-part`, relido do storage e conferido (SHA-256 e todos os itens do tar) antes de receber o nome final; a retenção só roda depois disso, e uma falha ou cancelamento não deixa nada pela metade. "Trazer do storage" funciona igual. Jobs de banco fazem o dump numa pasta temporária e enviam só o pacote final.
- **Painel com gráficos:** indicadores do período (taxa de sucesso, execuções, falhas e perdidos, volume gerado), cada um comparado com o período anterior; gráficos de **execuções por dia por estado** e de **volume gerado por dia**, com dica ao passar o mouse (ou focar pelo teclado) e a tabela com os mesmos números; **saúde de cada job** (última execução, taxa de sucesso, tamanho, duração e storage) e **uso dos storages**. Períodos de 7, 14 ou 30 dias, agrupados no fuso de quem vê. Cores dos estados validadas para daltonismo, com modo claro e escuro.
- **PDF redesenhado:** cabeçalho com a marca, cartão de situação com ícone e resumo em frase, indicadores, quadro "Precisa de atenção", gráfico das execuções dos últimos 14 dias, estados das últimas 24 h, maior volume por job, tabelas listradas (com a próxima execução de cada job), medidores de uso dos storages e rodapé com paginação "Página X de Y".
- **Nome e sobrenome:** em Minha conta, cada usuário informa nome e sobrenome, que aparecem no menu lateral, no cabeçalho da conta e em Usuários (o administrador também pode editar). O login continua o mesmo. O cadastro de usuário e a configuração inicial pedem os dois.
- **Correção:** um envio a SFTP, FTP, SMB ou pasta local **cancelado no meio** deixava o arquivo temporário `.coruja-part` no storage; agora ele é apagado.
- Os logs dos storages de rede dizem "storage" em vez de "nuvem".
- **Exige agente 0.0.19** para NFS, pasta local escolhida e gravação direta (o painel avisa e não deixa salvar com um agente antigo).

## [0.0.18] - Agenda por cliques e partições
- **Agenda por cliques:** Todo dia, Dias da semana, Todo mês ou Várias vezes ao dia, com dias e intervalo escolhidos em botões e o horário digitado (hh:mm, 24 h). A expressão cron não aparece mais; agendas antigas que a tela não consegue representar são avisadas e trocadas só ao salvar.
- **Partições na escolha da pasta local:** o seletor mostra cada partição montada na máquina do agente (/, /boot, /mnt/...) com a barra de uso (o mesmo percentual do `df`), o espaço livre e o tipo; clicar abre a partição. O espaço mostrado junto da pasta diz de qual partição ele é. **Exige agente 0.0.18.**
- **Retenção mais clara:** "Manter as últimas N cópias no agente" ou "apagar depois de enviar"; no storage, "as últimas N cópias", "tudo dos últimos N dias" ou os dois juntos, com um resumo em frase.
- **Destinos agora se chamam Storages.**

## [0.0.17] - O Server conecta nos agentes
- **O Server conecta nos agentes:** o agente é cadastrado na interface com **nome, IP e porta** (assistente Novo agente), e a stack dele fica só com a porta publicada e o token. O Server disca cada agente, tenta de novo sozinho com espera crescente e mostra na tela por que não conectou (tempo esgotado, conexão recusada, autenticação recusada).
- **Segurança:** o agente só aceita a conexão de quem prova ser o seu Server (TLS 1.3 com o certificado fixado no token); o Server autentica o agente pelo token e depois pela credencial, como antes. A porta do agente deve ficar liberada só para o IP do Server.
- **Porta padrão do agente: `23847`**, sem uso por nenhum serviço registrado na IANA e fora das faixas de portas temporárias do Linux e do Windows.
- O Server não expõe mais porta para os agentes (o `8443` sai do compose do Server); a opção "Endereço para os agentes" saiu, porque não há mais comandos que apontem para o Server.
- **Atualização:** agentes já matriculados não precisam de token novo. Atualize a imagem, troque `CORUJA_SERVER` por `ports: ["23847:23847"]`, mantenha o volume e informe o IP e a porta do agente na interface (veja docs/OPERACAO.md).

## [0.0.16] - Interface nova
- **Interface nova:** menu lateral à esquerda, com ícones e grupos (Operação e Administração), que pode ser recolhido; no celular vira uma gaveta. Cartões, login e painel redesenhados.
- **Ícones no lugar dos links** de ação (executar, histórico, editar, pausar, excluir, testar...), com dica ao passar o mouse ou focar pelo teclado.
- **Tema único do sistema:** o seletor de tema do topo saiu. O tema é escolhido só em **Aparência**, pelo administrador, e vale para todos. **Correção:** a escolha antiga guardada em cada navegador podia sobrepor o tema do sistema, mostrando um tema diferente do selecionado; ela é descartada.
- **Créditos do rodapé configuráveis** em Aparência (texto, nome e link), também nos e-mails e no PDF. Nome vazio esconde os créditos.
- **Janelas de confirmação no visual do sistema** no lugar dos alertas do navegador (excluir, executar, revogar, renomear, redefinir senha...).
- **Execução ao vivo:** em Jobs e no Histórico, o backup em andamento aparece com indicador girando, fase e percentual, atualizados a cada 2 segundos.
- **Temas só por pacote, com modo claro e escuro:** a tela de Aparência não cria nem edita cores; instala, atualiza ou exclui pacotes, além dos temas da Coruja (Coruja e Floresta). Cada tema tem modo claro e escuro (`colors_dark` no pacote, ou gerado automaticamente), e o modo pode ser Claro, Escuro ou Automático. O antigo tema "Noturno" vira Coruja no modo escuro.
- **Assistentes:** Novo job (Identificação › Origem › Agenda › Destino › Revisão) e Novo agente (Identificação › Instalação › Conexão, que espera o agente aparecer) passam a ser em etapas. Na edição de um job, qualquer etapa pode ser aberta e salva.
- **Foto do usuário:** em Minha conta, cada usuário envia a própria foto (PNG, JPEG, GIF ou WebP, até 2 MB; o sistema recorta o centro e reduz para 256×256 px), mostrada no menu e em Usuários.

## [0.0.15] - Agente e tipos na lista
- **Pasta e arquivo diferenciados:** nas listas do que salvar e das exclusões, cada item tem ícone e etiqueta (Pasta, Arquivo, Atalho, Padrão), e as pastas terminam com `/`. Um caminho que não existe mais no agente aparece como **Não encontrado**.
- **Nomes:** a máquina onde o backup roda é sempre chamada de **agente** na interface, nos e-mails e no PDF. "Servidor" fica só para servidores SMTP, SFTP, FTP, SMB e de banco.

## [0.0.14] - Pasta local pelo painel
- **Segurança:** a pasta de dados do agente (credencial e jobs, com senhas de bancos e destinos) nunca entra num backup, mesmo selecionando o `/` inteiro.
- **Pasta do backup local escolhida no painel:** navegue pelos discos do servidor, crie a pasta e veja o **espaço livre** antes de escolher. Exige o novo volume `- /:/host-rw` na stack do agente (dá permissão de gravação no servidor; `CORUJA_BACKUP_ROOTS` limita onde). A origem continua somente leitura. Jobs antigos continuam na pasta padrão.
- **Servidor inteiro:** a stack padrão mostra o `/` completo; sistemas de arquivos virtuais (`/proc`, `/sys`, `/dev`...) e as visões montadas dos contêineres ficam fora do backup automaticamente.
- **Correção:** salvar uma pasta que contém a pasta de backups do agente (ex.: `/srv` com os backups em `/srv/coruja-backups`) incluía os backups anteriores e o que estava sendo gerado. Agora o agente deixa de fora, automaticamente, a pasta de backups, a raiz de destinos locais (`/destinos`) e tudo o que estiver montado dentro delas, e registra isso no log da execução. Reconhece a pasta pela identidade no disco, qualquer que seja o caminho usado na stack. Uma origem escolhida **dentro** dessas pastas é ignorada com aviso. **Atualize os agentes.**

## [0.0.13] - Clicar e selecionar
- **Clicar e selecionar:** no job, as pastas e arquivos a salvar e as exclusões são marcados numa árvore do servidor do agente; a **pasta de destino no agente** e a **pasta no destino** (nuvens, SFTP, FTP, SMB e pasta local) são escolhidas num navegador de pastas, que também cria pasta nova. Digitar continua possível para padrões (`*.tmp`) e casos especiais.
- A navegação mostra só nomes e tamanhos, respeita `CORUJA_ALLOWED_PATHS`, não segue atalhos e exige perfil Operador ou Administrador. **Atualize os agentes** para usá-la.
- **Endereço para os agentes:** o administrador pode informar o endereço:porta usado nos comandos de instalação (para quando o canal é publicado em outra porta ou outro nome).
- **Correção:** os botões "Copiar" não faziam nada quando a interface era aberta por `http://IP:porta` (o navegador só libera a área de transferência moderna em HTTPS ou `localhost`). Agora funcionam nos dois casos e mostram "Copiado ✓".

## [0.0.12] - Destinos de rede
- **Destinos de rede:** SFTP (chave do servidor fixada), FTP/FTPS, SMB/CIFS e pasta local (NFS/iSCSI via volume montado em `/destinos`). O agente grava com nome temporário, confere relendo o arquivo (SHA-256) ou por tamanho, renomeia e só então aplica a retenção; "Trazer do destino" para restaurar. Testados contra servidores reais (`scripts/test-netdest.sh`).
- A página **Nuvem** passou a se chamar **Destinos**.
- Janelas com título fixo e barra de rolagem discreta; a escolha de destino cabe sem rolar.
- **Atualize os agentes** para usar os destinos de rede.

## [0.0.11] - Temas: Clube Naval e ícone da aba
- **Ícone da aba acompanha a logo** do tema ativo (ou a logo enviada em Aparência); sem logo própria, continua a coruja.
- **Tema Clube Naval** em `themes/clube-naval` (botões no vermelho da âncora do brasão e dourado; escudo na interface e logo completa em e-mail e PDF).

## [0.0.10] - Fase 9 · Login com um clique e Dropbox
- **Dropbox:** novo destino, com login por popup (cliente público, sem segredo) e acesso só à pasta do aplicativo. Envio em partes com retomada, conferência pelo `content_hash` do Dropbox, retenção, download e restauração. Como o Dropbox não tem endereço pré-autorizado para arquivos grandes, o agente recebe um **token de curta duração só de escrita de conteúdo** (exceção à regra "o agente não recebe tokens"); cada envio precisa terminar antes de o token vencer (cerca de 4 horas).
- **Correção (todas as nuvens):** quando o agente detectava que o arquivo na nuvem não conferia, ele desistia sem avisar o Server e o arquivo corrompido ficava com nome de backup. Agora o Server confere de novo e o apaga, preservando as cópias boas.
- **Login por popup** para Google Drive, OneDrive e Dropbox (e "Reautorizar" usa o popup nessas contas); tela de escolha de destino com ícones.
- **Aplicativo OAuth padrão do Google Drive** nas imagens oficiais: o usuário só abre o link e digita o código, sem registrar aplicativo (o modo manual continua disponível).

## [0.0.9] - Fase 8 · Pacotes de temas
- **Pacotes de tema (`.zip`):** importados em Aparência; o tema vale para a **interface**, os **e-mails** e os **PDFs** (cores, logo de interface e logo de documento). Importar o mesmo `id` atualiza o tema.
- **Validação rígida:** `.zip` plano e limitado, nomes e tipos verificados, imagens identificadas pelo conteúdo, SVG com script/referência externa recusado, sem CSS livre; auditoria de importação.
- **Cores próprias de e-mail/PDF** (`document`) e logo própria de documento por tema; metadados de pacote não podem ser forjados pelo cliente.
- **CLI:** `coruja-server theme validate|pack` (sem banco de dados).
- **Pacotes incluídos** em `themes/`: `exemplo`, `melloait` e `umami`. Documentação completa em `docs/TEMAS.md` e JSON Schema em `docs/theme.schema.json`.
- **Build das imagens sem emulação:** os estágios de build rodam na plataforma nativa e só o binário Go é cruzado (o workflow de release travava no arm64 sob QEMU).
- **Roadmap revisado** (fases 9 a 12): destinos de armazenamento, full/incremental + MikroTik, restauração inteligente e piloto.

## [0.0.8] - Fase 7 · Endurecimento e publicação
- **Dependências:** gRPC atualizado de 1.72 para 1.85 e projeto migrado para **Go 1.26** — o `govulncheck` apontava 8 vulnerabilidades
  alcançáveis no gRPC (incluindo bypass de autorização e falhas no servidor HTTP/2); agora **zero**. CI roda `govulncheck` e `npm audit`.
- **Configuração inicial protegida:** o administrador só é criado com um **código mostrado nos logs** do Server (muda a cada início),
  com limite de tentativas — ninguém "rouba" o primeiro acesso.
- **Segurança de acesso:** página **Segurança** (política de **exigir 2FA** para ninguém/administradores/todos, duração da sessão),
  **sessões ativas** em Minha conta (listar, encerrar uma ou todas as outras), IP do cliente correto atrás de proxy (vale o último
  `X-Forwarded-For`, não o forjado), cabeçalhos extras (`Permissions-Policy`, COOP/CORP, HSTS em HTTPS, CSP mais restrita),
  timeouts e limites no servidor HTTP, tetos de transmissões ao vivo, **HTTPS direto** (`CORUJA_TLS_CERT/KEY`) e **TLS com o MySQL** (`CORUJA_DB_TLS`).
- **Agente com política local:** `CORUJA_ALLOWED_PATHS` e `CORUJA_ALLOWED_CONTAINERS` limitam o que o agente aceita fazer, mesmo se o Server pedir outra coisa.
- **Operação:** `coruja-server admin reset-password|create-admin` (recuperação de acesso), **métricas Prometheus** em `/metrics` com token,
  exportação da **auditoria em CSV** (com neutralização de fórmulas), limpeza periódica (auditoria 400 dias, limitadores de tentativas),
  aviso no início se a chave de criptografia não abre os dados guardados e **recusa de iniciar com banco migrado por versão mais nova**.
- **Imagens e compose endurecidos:** Server `read_only`, `cap_drop: ALL`, `no-new-privileges`, sem root; agente com `cap_drop: ALL` +
  `DAC_READ_SEARCH`/`DAC_OVERRIDE`. Publicação **multi-arquitetura** (amd64/arm64) automatizada por GitHub Actions, com SBOM e proveniência.
- **Documentação:** README reescrito, Instalação, Operação, Segurança (modelo de ameaças e checklist), FAQ, SECURITY.md e CONTRIBUTING.md.

## [0.0.7] - Fase 6 · Notificações e relatórios
- **Canais configurados pela interface:** **e-mail (SMTP)** com STARTTLS, SSL/TLS direto ou sem criptografia (a senha nunca vai sem TLS
  a menos que você escolha "sem criptografia"; certificado autoassinado é opção explícita) e **Telegram** (bot + vários chats, com
  reenvio como texto simples se o HTML for recusado). Credenciais cifradas no banco e nunca devolvidas pela API; erros não vazam
  senha nem token. Botão **Enviar teste** manda um relatório de exemplo com PDF.
- **Regras:** falha/backup perdido, com avisos, sucesso (por job ou todos), **relatório diário consolidado** (horário e fuso
  próprios, PDF anexo opcional, "só se houver problemas") e **agente offline** (um alerta por queda). Regras recomendadas com um clique.
- **Relatório A4 em PDF** gerado pelo próprio Server (sem Chromium): primeira página = resumo executivo (estado geral, contadores,
  atenção, jobs, nuvem com cota, agentes); demais páginas = execuções do período. Usa nome, **logo** e cores escolhidos em Aparência.
  E-mail em HTML (tabelas + CSS inline, logo embutida) com versão em texto; mensagem de Telegram dentro do limite de 4096 caracteres.
- **Fila com novas tentativas:** cada envio é registrado (histórico na interface), com até 5 tentativas (1, 5, 15 e 30 min) e sem
  duplicar (chave única por regra/canal/evento). Entrega parcial no Telegram não repete para quem já recebeu.
- Nomes de jobs, nuvens, canais e regras aceitam acentos ("Relatório diário"); o nome do arquivo de backup é gerado sem acentos.

## [0.0.6] - Fase 5 · Interface completa
- **Logs ao vivo:** o agente envia as linhas do log a cada 2 s durante o backup e o Histórico as mostra em tempo real (SSE,
  com selo "ao vivo", rolagem automática e barra de progresso); cai para atualização comum se a transmissão falhar.
- **Identidade visual (white-label):** página **Aparência** (administradores) para trocar o **nome** do sistema, enviar uma
  **logo personalizada** (PNG, JPEG, GIF, WebP ou SVG sem scripts, até 1 MiB; o tipo é decidido pelo conteúdo e servida
  isolada, com CSP `sandbox`), escolher o **tema padrão** e criar até 10 **temas personalizados** com seletor de cores e
  pré-visualização imediata. Nome e logo aparecem no topo, no login e na aba do navegador; o rodapé padrão é mantido.
- **Restauração:** no detalhe de cada execução, **baixar da nuvem** (o Server só repassa o fluxo, sem gravar em disco; o token
  da nuvem nunca é enviado a endereços de redirecionamento), **reenviar para a nuvem** quando o envio falhou (reaproveita o
  arquivo local preservado e corrige o estado da execução), **extrair no agente** para `restores/<pasta>` (extração segura:
  bloqueia `..`, caminhos absolutos e escrita através de links; nunca sobrescreve) e **guia de restauração manual** com os
  comandos certos para arquivos, MySQL/MariaDB, PostgreSQL e MongoDB. Todas as ações ficam na auditoria e no log da execução.

## [0.0.5] - Fase 4 · Bancos de dados
- **Jobs de banco de dados** para **MySQL, MariaDB, PostgreSQL e MongoDB**, configurados na interface (escolha do tipo ao criar o job).
- **Dois modos:** *contêiner Docker* (o dump roda **dentro** do contêiner, com as ferramentas da versão certa, pela Docker Engine API;
  sem usuário/senha informados, usa as credenciais do próprio contêiner) ou *rede* (host e porta, com os clientes incluídos no agente).
  A interface busca os contêineres do agente e tem "Testar conexão" (lista os bancos e a versão).
- **Um arquivo por execução:** `.tar.gz` com um dump por banco + `manifest.json` (versão, tamanhos, SHA-256, nº de tabelas),
  seguindo o mesmo fluxo de verificação, envio à nuvem (conferido por hash), retenção local e na nuvem dos jobs de arquivos.
- **Conferência real de cada dump:** MySQL/MariaDB pelo marcador de conclusão (não confia só no código de saída), PostgreSQL com
  `pg_restore --list`, MongoDB pela assinatura e integridade do arquivo; PostgreSQL também salva papéis/globais.
- **Teste de restauração automatizado (opcional, recomendado):** restaura o backup num **servidor descartável** (contêiner sem rede,
  apagado depois), compara o número de tabelas/coleções com a origem e registra o resultado; falha vira aviso destacado.
- Segredos: a senha do banco fica cifrada no Server, nunca volta pela API, e vai ao agente só pelo canal TLS; os comandos recebem
  credenciais por variáveis de ambiente, não por argumentos.
- Testado com contêineres **reais** (MySQL 8.0, MariaDB 11.4, PostgreSQL 17, MongoDB 7.0), inclusive o fluxo completo até a nuvem.

## [0.0.4] - Fase 3 · Conectores de nuvem
- **OneDrive (Microsoft Graph) e Google Drive (Drive v3)**, arquitetura modular (`Provider`): conta, cota, sessão de upload,
  consulta de hashes, listagem e exclusão **definitiva** (sem lixeira, que continuaria ocupando a cota).
- **Autorização por código de dispositivo** (sem URL de retorno), na própria interface; tokens renovados automaticamente
  e **cifrados no banco** (AES-256-GCM, chave no volume `/data`). Google com escopo mínimo `drive.file`.
- **O agente envia direto para a nuvem** por uma sessão retomável emitida pelo Server: o agente nunca recebe tokens.
  Blocos de 10 MiB (OneDrive) / 8 MiB (Drive), retomada após falhas de rede e renovação de sessão expirada.
- **Conferência obrigatória:** o agente compara os hashes que a nuvem devolve (quickXorHash, SHA-1 ou MD5) e o Server
  confere de novo por conta própria; se não bater, o arquivo ruim é removido da nuvem e os backups antigos são preservados.
- **Retenção na nuvem** (por quantidade e/ou dias) só depois do envio verificado; o arquivo mais novo nunca é apagado.
  Cópia local configurável (0 = apagar após a nuvem confirmar; se o envio falhar, o arquivo local é preservado).
- Recusa o envio se a cota da conta não comporta o arquivo. Fases e progresso do envio aparecem no Histórico.
- Execuções órfãs (agente reiniciado no meio do backup) são marcadas como falha ao reconectar.
- Interface: página **Nuvem** (conectar, testar, reautorizar, cota) e seção de nuvem no formulário do job.

## [0.0.3] - Fase 2 · Agente e backups de arquivos
- **Jobs de arquivos** cadastrados na interface: pastas/arquivos, exclusões (`*.tmp`, `*/data/cache/*`), agenda cron com
  fuso horário, pasta de destino e quantidade de cópias a manter.
- **O agente agenda sozinho:** o Server envia as definições e o agente dispara no horário, mesmo com o Server fora do ar.
  Se ficou parado, recupera o último horário perdido (janela de 6 h). Um backup por vez; o mesmo job nunca roda em paralelo.
- **Execução:** `.tar.gz` com nome datado, escrito em arquivo temporário e renomeado só no final; **verificação** (SHA-256 +
  gzip + contagem de itens) antes de concluir; **retenção** só depois de verificado e só sobre arquivos do próprio job.
  Pasta de destino confinada à área de backups do agente. Cancelamento não deixa arquivo parcial.
- **Fila local de resultados:** o resultado (com o log completo) fica no disco do agente até o Server confirmar o recebimento
  (idempotente por UUID). Horários que o agente não cumpriu aparecem como **Perdido** no histórico.
- **Interface:** páginas **Jobs** (criar/editar/pausar/executar agora/excluir) e **Histórico** (filtros, detalhe com log,
  cancelar), estatísticas das últimas 24 h no Painel.

## [0.0.2] - Fase 1 · Núcleo do Server
- **Login e perfis:** configuração inicial (primeiro administrador), login com senha (argon2id), sessões por cookie
  `HttpOnly`/`SameSite=Strict`, perfis Administrador, Operador e Somente leitura, gestão de usuários, troca de senha.
- **2FA (TOTP, RFC 6238):** QR code, anti-replay, 8 códigos de recuperação; reset pelo administrador.
- **Proteções:** limite de tentativas de login (por IP e por usuário), erro genérico (sem enumeração de usuários),
  proteção CSRF (cabeçalho + Origin), cabeçalhos de segurança/CSP, trava do último administrador, auditoria.
- **Agentes:** matrícula por **token de uso único** que carrega a impressão digital do certificado do Server (o agente só
  precisa de IP:porta + token e confirma que fala com o Server certo, sem confiar no primeiro uso); credencial própria
  por agente (guardada só como hash), revogação imediata, renomear e excluir.
- **Canal gRPC/TLS 1.3** iniciado pelo agente (porta 8443): Hello, batimentos, estado online/offline, reconexão com espera
  crescente. Certificado autoassinado gerado na primeira execução (volume `/data`).
- **Interface:** telas de configuração, login (com 2FA), Painel, Agentes (gera o comando de instalação), Usuários,
  Auditoria e Minha conta.

## [0.0.1] - Fase 0 · Fundação
- Estrutura do projeto: Server e Agente em Go, interface web em React + TypeScript + Tailwind (embutida no binário do Server).
- Server: API `/api/health`, `/api/version`, `/api/branding`; conexão MySQL com espera e migrações embutidas.
- Interface: tema padrão **Coruja** (logo e paleta), temas Noturno e Floresta, rodapé padrão.
- Agente: verifica a conectividade com o Server (matrícula e jobs chegam nas próximas fases).
- Docker: imagens `server` e `agent` (build multi-stage), compose de produção com `mysql:latest` e rede `echelon`.
