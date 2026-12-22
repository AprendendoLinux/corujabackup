# Perguntas frequentes

**Preciso abrir portas nos servidores com agente?** Sim, uma: a porta do agente (padrão `23847`). O instalador do Windows e o pacote .deb/.rpm já a liberam no firewall da máquina (Firewall do Windows, firewalld ou ufw), para qualquer origem. É o Server quem conecta no agente. O agente recusa qualquer conexão que não prove ser o seu Server (o certificado do Server é fixado no token de matrícula). Agentes atrás de NAT precisam de um redirecionamento dessa porta ou de uma VPN até o Server.

**O arquivo de backup passa pelo Server?** Não. O agente envia direto à nuvem por uma sessão emitida pelo Server; as credenciais da nuvem ficam só no Server.

**E se o Server cair no horário do backup?** O agente guarda a agenda e roda sozinho; o resultado (com o log completo) fica numa fila local e é entregue quando o Server voltar.

**Como sei que o backup realmente restaura?** Em jobs de banco ative o **teste de restauração real**: o backup é restaurado num servidor descartável (sem rede) e o número de tabelas é comparado com a origem. Para arquivos, use **Extrair no agente** no detalhe da execução.

**Quais nuvens funcionam?** Google Drive, OneDrive e Dropbox, conectados por um login em janela (popup), e o **Amazon S3** e os compatíveis (Wasabi, Backblaze B2, Cloudflare R2, MinIO), com uma chave de acesso: um storage é a conta, e o bucket é escolhido em cada job (veja [Storages](DESTINOS.md#amazon-s3-e-compatíveis-0045)); além delas, os storages de rede (SFTP, FTP/FTPS, SMB, NFS e pasta local). A arquitetura é modular (`cloud.Provider`): novos provedores entram sem mexer no núcleo. O endereço de retorno desse login fica em **Administração › Sistema** (padrão `https://corujabackup.com.br`). O acesso pedido ao Google é só `drive.file`: o Coruja enxerga apenas os arquivos que ele mesmo cria.

**Dá para entrar com a conta do Windows (Active Directory)?** Sim: em **Usuários › Active Directory**, informe o servidor, o domínio e uma conta de consulta (uma conta comum do AD basta), teste a conexão e dê os perfis a grupos ou usuários. As pessoas entram com `usuario`, `DOMINIO\usuario` ou `usuario@dominio` e a senha do Windows. Os usuários locais continuam entrando mesmo com o AD fora do ar. Prefira uma conta de serviço como conta de consulta: com a sua conta pessoal, o login pelo AD para de funcionar quando você trocar a sua senha.

**E com Microsoft 365, Google ou o AD FS da empresa?** Sim, pelo login federado (**Usuários › OAuth / OpenID Connect**), com modelos para AD FS, Microsoft Entra ID, Google e Keycloak, ou qualquer provedor OpenID Connect. A pessoa digita o usuário e a senha da empresa na própria tela de login do Coruja, que os manda ao provedor para conferir (nada fica gravado); se a conta usa o MFA do provedor (ou é Google), o provedor vira um botão **Entrar com…** e a senha é digitada no site dele. Use **Testar login** para ver os grupos que o provedor manda e dar acesso direto a eles.

**Dá para o 2FA não pedir o código toda vez?** Sim (0.0.89): ao digitar o código, marque **Confiar neste dispositivo por 30 dias**. Nesse navegador, o código só volta a ser pedido depois de 30 dias, ou se você trocar a senha, mexer no 2FA ou clicar em **Esquecer todos** em Minha conta. A senha continua sendo pedida.

**O 2FA pode ser por e-mail?** Sim, quando o remetente de e-mail estiver configurado: na página **Minha conta**, escolha entre o aplicativo autenticador e o código por e-mail (vale 10 minutos e serve uma vez). Os códigos de recuperação valem nos dois casos.

**Perdi o `secret.key`.** Os dados cifrados (nuvens, senhas) ficam ilegíveis: reconecte as nuvens e recadastre senhas de canais/bancos. Faça backup do volume `/data`.

**Como mudo o fuso dos horários?** Cada job tem o seu fuso, e o resumo consolidado também (em **Notificações › Resumos**; padrão `America/Sao_Paulo`).

**Dá para mandar o mesmo backup para mais de um lugar?** Sim (0.0.47): no passo **Outras cópias** do editor do job, acrescente até 3 storages além do principal (outra nuvem, outro storage de rede, um bucket S3). O backup é gerado uma vez no agente e vai ao principal e a cada cópia, conferido em cada um e com a retenção de cada um. Vale no formato `.tar.gz` gerado no agente (o backup em pasta e a gravação direta vão só para o principal) e exige agente 0.0.47. Num job com várias etapas, cada cópia escolhe quais etapas leva (0.0.58).

**E se uma das cópias falhar?** O backup termina **com aviso** (o principal está bom), o motivo aparece no log e no detalhe da execução, e o arquivo continua no agente mesmo com "não guardar no agente". Resolvido o problema, use **Reenviar à cópia** no detalhe da execução: com todas as cópias conferidas, a execução volta a **Sucesso**. Se o principal perder o arquivo, a restauração e o download buscam nas cópias.

**O S3 cobra para conferir os backups?** Não por padrão: cada parte é conferida pelo próprio S3 ao chegar (SHA-256 assinado), sem baixar o arquivo de volta. A conferência completa, que relê o arquivo, existe como opção, mas na AWS gera tráfego de saída cobrado.

**Os e-mails e os PDFs seguem a minha marca?** Sim (com visual novo desde a 0.0.57): o nome, o logo e as cores do tema escolhido em **Aparência** valem para os relatórios, os avisos de cada job, o e-mail de teste e o do código do 2FA. Só as cores de estado (verde, amarelo, vermelho) ficam fixas, para não confundir quem lê.

**Dá para usar com Docker Swarm/Kubernetes?** O Server é um contêiner comum com 1 volume e 1 MySQL. O agente precisa de acesso ao sistema de arquivos do nó (DaemonSet). Não há manifestos prontos ainda.

**Quanto espaço o histórico ocupa?** Pouco: ~1 KB por linha de log; execuções são mantidas por 400 dias.

**Como atualizo?** Veja [Operação](OPERACAO.md#atualização). Sempre faça backup do banco antes.

**O Coruja aguenta pastas com milhões de arquivos?** Sim. Desde a 0.0.49, o agente guarda a lista dos arquivos de forma compacta (agrupada por pasta): no pico de um incremental, são cerca de 0,4 KB de memória por arquivo, ou seja, ~450 MB para 1 milhão de arquivos. Com esse volume, um incremental sem mudanças leva uns 20 segundos e a página **Restaurar** abre as pastas na hora. Os números de dimensionamento estão em [Operação](OPERACAO.md#dimensionamento).

**Atualizar o agente faz o próximo backup ser full?** Não. Os retratos e os catálogos gravados pelas versões anteriores continuam valendo, e o incremental segue normalmente. Só a volta para uma versão anterior à 0.0.49 força um full, porque o agente antigo não lê o formato novo.

**O `yum` diz que não há atualização do agente, mas saiu versão nova.** É o cache da lista de pacotes do `yum` (de 6 a 48 horas). Rode `sudo yum clean expire-cache && sudo yum update -y coruja-agent`. Para não acontecer de novo, baixe o `.repo` outra vez (`sudo curl -fsSLo /etc/yum.repos.d/coruja-backup.repo https://aprendendolinux.github.io/corujabackup/coruja-backup.repo`): o publicado desde 3/12/2026 renova a lista a cada 5 minutos. No Debian e no Ubuntu isso não acontece, porque o `apt-get update` sempre busca a lista nova.

**O que acontece com os arquivos do agente quando excluo um job?** Os backups já feitos continuam onde estão, no agente e nos storages: o Coruja não apaga backups ao excluir um job. Já os arquivos internos do agente para aquele job (os catálogos usados na restauração e o retrato do incremental) são apagados sozinhos **7 dias** depois da exclusão (0.0.51). A espera protege contra engano: se o job voltar nesse prazo, nada se perde.

**Dá para cada cliente receber só os avisos dos servidores dele?** Sim. Cadastre o cliente em **Notificações › Destinatários** (os e-mails e/ou os IDs do Telegram dele) e (0.0.85) marque-o como **responsável** pelas máquinas dele: no sino de cada agente, em **Agentes**, ou de uma vez no destinatário, em **Responsável por**. Ele recebe o aviso de offline (e de que voltou) dessas máquinas, e o resumo que ele recebe traz só elas. Para os avisos de cada execução, marque-o nos jobs dessas máquinas (editor do job › Revisão; **Aplicar estes avisos a todos os jobs do agente** faz isso de uma vez).

**Como escolho o que cada um recebe num resumo?** (0.0.85) Não precisa escolher servidores no resumo: cada destinatário recebe o próprio resumo, só com as máquinas de que é responsável. Um mesmo resumo "Diário" pode ir para a equipe de TI (responsável por todas as máquinas) e para cada cliente (responsável pelas dele). Quem não é responsável por nenhuma máquina não recebe, e o cartão do resumo avisa.

**Recebo o sucesso duas vezes, no aviso do job e no resumo.** O resumo é sempre completo: traz os sucessos, os avisos e as falhas das máquinas do destinatário. Para não receber o sucesso também a cada execução, desmarque **Sucessos** para ele nos avisos do job (editor do job › Revisão).

**Onde cadastro quem recebe pelo Telegram?** Em **Notificações › Destinatários**, no mesmo cadastro do e-mail (0.0.52): um destinatário pode ter e-mails, IDs do Telegram ou os dois. Em **Remetentes** fica só o token do bot.

**Dá para um cliente receber os avisos pelo SMTP (ou pelo bot do Telegram) dele?** Sim (0.0.83). Em **Notificações › Remetentes**, cadastre o servidor SMTP ou o bot do cliente (**+ Novo servidor SMTP** / **+ Novo bot**) e teste. No destinatário do cliente, escolha-o em **Enviar e-mail por** e/ou **Enviar Telegram por**. Os outros destinatários continuam pelo remetente padrão. No Telegram, cada pessoa precisa mandar uma mensagem (`/start`) ao bot novo antes do primeiro aviso.

**Quem entra pelo AD FS aparece sem nome, ou com um e-mail `@empresa.intra`. Como resolver?** O AD FS, por padrão, só manda o login (`upn`) e os grupos. O jeito recomendado é o próprio AD FS mandar o nome e o e-mail no token: na aplicação do Coruja no AD FS, acrescente uma regra de emissão **"Send LDAP Attributes as Claims"** com Display-Name → **Name** (ou Given-Name → **Given Name** e Surname → **Surname**) e E-Mail-Addresses → **E-Mail Address**. O Coruja lê essas declarações a cada login, sem precisar de nada mais. Se não der para mexer no AD FS, há um plano B (0.0.53): configure a conexão em **Usuários › Active Directory** (o login pelo AD pode ficar desligado) e o Coruja busca no AD só o que o token não trouxer. Um UPN de domínio interno nunca é usado como e-mail.


**No SFTP, como escolho a pasta dos backups e sei que o usuário pode gravar nela?** Cada acesso tem a sua pasta. No cadastro do storage (primeiro acesso) ou em **+ Novo acesso**, depois do teste de login aparece **Pasta deste acesso**: navegue (ou digite o caminho) e clique em **Testar gravação nesta pasta**. O agente grava, relê e apaga um arquivo pequeno com o usuário do acesso; sem permissão, o erro aparece na hora e o acesso não é salvo. Para mudar depois, use o lápis do acesso › **Trocar a pasta**. Os jobs gravam dentro da pasta do acesso que usam (0.0.55).

**Consigo restaurar o backup do MikroTik direto no roteador?** Sim (0.0.65), em **Restaurar**, escolhendo o roteador. Cada arquivo do backup pode ser baixado; o `.backup` e os `.rsc` têm "Restaurar no equipamento…". O `.backup` devolve o roteador exatamente como estava (só no mesmo modelo, e ele reinicia). O `.rsc` serve também para outro modelo: "zerar e aplicar" apaga a configuração atual e aplica o script no boot (o usuário do Coruja é recriado antes, para o backup continuar funcionando); para zerar, informe um usuário com permissão, como o admin. Dá para restaurar no roteador do job ou em outro (ex.: o equipamento novo). Só administradores. Se a chave SSH do roteador do job mudar, o job passa a confiar na nova, com registro.

**Onde vejo as restaurações que foram feitas?** No **Histórico**, aba **Restaurações** (0.0.65): cada uma com quem pediu, o quê, de qual backup, para onde, o andamento (com Cancelar), o resultado e o log. As em andamento também aparecem no Painel.

**O servidor "morreu". Consigo restaurar os backups dele em outro?** Sim (0.0.65), se o job grava num storage. Em **Restaurar**, com o servidor desconectado, escolha em **"Ler e restaurar por"** outro servidor conectado (agente 0.0.65). Ele busca cada backup no storage, confere o SHA-256 e monta a lista de arquivos (na primeira vez lê o backup inteiro, o que num backup grande leva alguns minutos). Os arquivos podem ir para uma pasta de restauração, para uma pasta escolhida ou para os mesmos caminhos do original. Os bancos podem ir para um servidor de banco que já existe, para um **contêiner novo criado na hora** (mesma versão, volume de dados, senha gerada e mostrada uma vez) ou só virar arquivos de dump; o dump também pode ser baixado pelo navegador. Só administradores fazem isso, e fica na auditoria. Um job sem storage não tem como: os backups estão só no disco do servidor que se perdeu. Num storage de rede, o outro servidor precisa ter acesso (ex.: a exportação NFS liberada para o IP dele).

**Restaurei um banco MySQL/MariaDB com outro nome: por que as views agora são de outro usuário?** Numa cópia com outro nome (ex.: `vendas` → `vendas_rest`), as views, triggers, rotinas e eventos passam a pertencer ao usuário que fez a restauração (o configurado no job). O dono original costuma ter permissão só no banco original, e o MySQL recusaria as views no banco novo (`ERROR 1356`). Ao sobrescrever o próprio banco, os donos originais são mantidos (0.0.57).

**Excluí o agente e cadastrei de novo, mas ele não conecta e o log diz que o certificado do Server mudou. E agora?** Desde a 0.0.59, basta entregar o token novo ao agente: troque o `CORUJA_TOKEN` da stack (e recrie o contêiner) ou o `TOKEN` do `/etc/coruja-agent/coruja-agent.conf` (sem reiniciar). O agente se matricula de novo sozinho e troca a matrícula antiga pela nova. Num agente anterior à 0.0.59, apague só o `agent.json` (`/srv/coruja-agente/agent.json` no Docker, `/var/lib/coruja-agent/agent.json` no pacote) antes. Detalhes em [Matricular o agente de novo](INSTALACAO.md#matricular-o-agente-de-novo).

**Posso deixar o token antigo na stack depois da matrícula?** Pode. O agente guarda qual token usou e ignora esse; só um token **diferente** leva à rematrícula, e mesmo assim, no mesmo Server, só quando a credencial atual é recusada.

**Num job com várias etapas, dá para mandar cada etapa para um storage diferente?** Sim (0.0.58). No passo **Storage**, você escolhe o storage padrão das etapas e, no passo **Por etapa**, escolhe, para cada uma, o padrão, outro storage (com pasta e retenção próprias) ou nenhum (fica só no agente). Exemplo: os arquivos no NAS, o banco no Google Drive e as configurações só no agente. Detalhes em [Jobs com várias etapas](OPERACAO.md#jobs-com-várias-etapas).

**Cliquei em "medir agora" num storage e nada aconteceu. Por quê?** Até a 0.0.80, o espaço de um storage de rede só era medido por um agente que já gravasse nele (por um job), e o aviso de erro ia para o topo da página, fora da vista. Num storage ainda sem job, parecia que o botão não fazia nada. Desde a 0.0.81, o erro aparece na própria linha, e, num storage sem job, o botão abre uma janela para escolher o agente que mede (no NFS e no SMB, também a exportação/compartilhamento, quando há mais de um). Veja [DESTINOS.md](DESTINOS.md#espaço-ocupado-barra-da-tela-de-storages).

**O backup avisou "tipo de arquivo não suportado" em arquivos como `mysqld.sock` ou `postfix/private/smtp`. Perdi algo?** Não. Esses itens são **sockets** e **pipes**, pontos de conversa entre programas em execução: têm 0 bytes e não guardam dados, e o programa (MySQL, Postfix, Rspamd…) os recria ao iniciar. Desde a 0.0.93 (agente 0.0.93), os sockets deixam de gerar aviso (viram uma linha informativa no log) e os **pipes** entram no backup e são recriados na restauração, com dono e permissões originais. Só arquivos de dispositivo (raros fora de `/dev`) continuam como aviso.

**Dá para um grupo de pessoas ver só os seus servidores?** Sim, com as **equipes** (0.0.87). Em **Usuários › Equipes**, junte os agentes, os storages e as pessoas. Quem for marcado em **Pessoas** passa a ver só as equipes de que faz parte (0.0.89). Essas pessoas passam a ver e gerenciar só os agentes, jobs, histórico, restaurações e storages da equipe. O administrador continua vendo tudo.

**Dá para as equipes virem dos grupos do AD?** Sim (0.0.88). Em cada permissão do Active Directory, ou do login da empresa, escolha, clicando nas equipes embaixo da permissão, as equipes daquele grupo. A cada login, a pessoa recebe a soma das equipes das permissões dela, como o perfil.

**Cada equipe pode ter os próprios avisos e remetentes?** Pode (0.0.90). Em **Notificações**, o operador cadastra os remetentes (SMTP e bot), os destinatários e os resumos da equipe dele, e ninguém de outra equipe os vê. Sem remetente próprio, a equipe manda pelo padrão do sistema, sem ver a senha nem o token. O administrador vê os de todas.

**O operador pode cadastrar storages?** Pode (0.0.88). O storage nasce na equipe dele, e só a equipe o vê e usa.

**Um storage pode ser de mais de uma equipe?** Não. Cada equipe tem os próprios agentes, storages e jobs, sem nada compartilhado: pôr um storage numa equipe o tira da outra.

**E as cópias em outros storages, valem para todas as etapas?** Você decide (0.0.58): em cada cópia, **Etapas copiadas** fica em **Todas** (inclusive as etapas criadas depois) ou só nas que você marcar. Etapas sem storage, em pasta ou com a gravação direta não podem ter cópia e aparecem desabilitadas, com o motivo.

**Preciso atualizar os agentes para usar storage por etapa?** Não. Cada etapa já ia ao agente como um job completo, com o próprio storage e as próprias cópias; a mudança da 0.0.58 é só no Server e na interface.

**Dá para ver quanto falta de um backup?** Sim (0.0.60). Cada fase (compactar, conferir, enviar, reler do storage, cópias, bancos, teste de restauração) tem barra, percentual, velocidade e tempo restante, no Histórico e na lista de Jobs. Precisa do agente na 0.0.60; os antigos mostram o andamento só no envio.

**Um banco deu erro no dump. Os outros foram salvos?** Desde a 0.0.60, sim: cada banco é salvo e enviado por conta própria, e a execução termina com falha listando só os que não foram salvos. Se o erro é de uma view quebrada na origem (MySQL/MariaDB), o banco é salvo sem a view, com aviso, e o bloco **O que fazer** diz qual view corrigir.

**Por que não consigo marcar a pasta `/srv/coruja-agente` no seletor?** É a pasta de dados do agente (com a credencial dele e as senhas dos jobs), que nunca entra num backup. Ela aparece trancada desde a 0.0.60, assim como a pasta de backups. Marque a pasta de cima normalmente: as do agente ficam de fora sozinhas.

**Por que o caminho no storage é `Coruja Backup/<agente>/<job>/<agente>_<job>_<data>`? Não é repetido?** É a pasta automática do job, pensada para um storage que recebe backups de várias máquinas e jobs: cada job tem a sua pasta, e a retenção e os incrementais nunca se misturam. O nome de cada backup repete o agente e o job para continuar identificável quando é copiado para outro lugar. Se o compartilhamento já é exclusivo de uma máquina, a pasta do job pode ser só `Coruja Backup`. Antes de mudar a de um job com backups, veja [Onde os backups ficam](DESTINOS.md#onde-os-backups-ficam-a-pasta-do-job-no-storage).

**O agente funciona no Windows?** Sim (0.0.91), no Windows 10, 11 e no Windows Server 2016 ou mais novo. Em **Agentes › Novo agente**, escolha **Windows**: baixe o `coruja-agent-setup.exe`, cole o token e avance até o fim. Ele salva pastas e arquivos (inclusive os que estiverem abertos, pela cópia de sombra do Windows), bancos de dados instalados na máquina (SQL Server, MySQL, MariaDB, PostgreSQL e MongoDB, desde a 0.0.92) e roteadores MikroTik. Veja [Agente no Windows](INSTALACAO.md#agente-no-windows).

**Dá para salvar o SQL Server?** Sim (0.0.92), com um agente Windows na mesma máquina do SQL Server: do 2012 ao 2025, em qualquer edição (inclusive a Express). O agente entra pelo login do Windows da conta dele (Sistema Local) ou por um login SQL, como o `sa`, com usuário e senha. O backup é o nativo do SQL Server, em cópia avulsa (`COPY_ONLY`), conferido pelo próprio SQL Server e testado numa restauração de verdade num banco temporário. Veja [Bancos de dados no Windows](INSTALACAO.md#bancos-de-dados-no-windows-0092).

**O Testar conexão do SQL Server diz "sem permissão de backup". O que faço?** O login usado não pode fazer backup dos bancos listados. Com o login do Windows (usuário vazio), dê à conta do agente o papel `sysadmin` na instância; o aviso traz o comando pronto, com o nome da conta como o seu Windows a chama. Com um login SQL, dê a ele `sysadmin`, ou `db_backupoperator` em cada banco e `dbcreator`.

**O SQL Server usa um certificado autoassinado. Isso atrapalha?** Não. Sem porta TCP, o agente usa a memória compartilhada, que não passa pela rede nem usa certificado. Com a porta, a conexão vai criptografada para `127.0.0.1` e o certificado autoassinado é aceito.

**O Windows avisou que o instalador "não é reconhecido". É seguro?** O instalador ainda não tem assinatura digital, e o Windows avisa em todo programa assim. Baixe só da página de releases do projeto (ou pelo link do painel), confira o SHA-256 no `SHA256SUMS` da release se quiser, e clique em **Mais informações › Executar assim mesmo**.

**O que a coruja perto do relógio quer dizer?** É o estado do agente no Windows: **verde**, conectado ao Server; **azul**, backup ou restauração em andamento; **amarela**, rodando e esperando o Server conectar (confira a porta no firewall e o redirecionamento); **vermelha**, o serviço está parado. Clique nela para ver os detalhes, abrir o log ou reiniciar o agente.

**Dá para restaurar o backup de um servidor Linux num Windows (ou o contrário)?** Dá, numa pasta escolhida do agente de destino. O "local original" só vale entre máquinas do mesmo sistema (`/srv/app` não existe no Windows, e `C:\Users` não existe no Linux).

