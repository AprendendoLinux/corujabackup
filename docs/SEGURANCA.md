# Segurança

## Modelo de ameaças (resumo)
| Ameaça | Proteção |
| :--- | :--- |
| Alguém cria o administrador antes de você | Código de configuração por execução (nos logs) + limite de tentativas |
| Senha padrão (`admin`/`admin`) | Criada só na primeira subida (banco sem usuários); no primeiro login a troca é obrigatória e, até ela, a API só aceita a troca de senha |
| Adivinhar senhas | argon2id; limite de tentativas por IP e por usuário; mensagens iguais para "usuário" e "senha" errados |
| Roubo de senha | 2FA (TOTP) com códigos de recuperação e anti-reuso; política para exigir 2FA; sessões listáveis e revogáveis; dispositivo confiável por 30 dias só com o hash no banco, esquecido ao trocar a senha ou o 2FA |
| Sequestro de sessão / CSRF / XSS | Cookie `HttpOnly` + `SameSite=Strict` (+ `Secure` em HTTPS); cabeçalho CSRF e checagem de `Origin`; CSP restritiva; logo SVG servida isolada (`sandbox`); saída HTML sempre escapada |
| Vazamento do banco MySQL | Tokens de nuvem, senhas SMTP/Telegram e de bancos **cifrados** (AES-256-GCM); a chave fica na pasta `/data` (`/srv/coruja-server/data`), fora do banco |
| Vazamento de credenciais pela API/logs | Segredos nunca voltam pela API; erros passam por filtro que remove senha/token |
| Servidor falso se passando pelo Server | O agente **fixa a impressão digital** do certificado (vem dentro do token de matrícula): sem "confiar no primeiro uso" |
| Token de matrícula roubado | Uso único, expira (até 7 dias), só o hash é guardado; revogar um agente derruba o canal na hora |
| Server comprometido pedindo coisas ao agente | Listas de permissão no agente (`CORUJA_ALLOWED_PATHS`, `CORUJA_ALLOWED_CONTAINERS`, `CORUJA_BACKUP_ROOTS`); nomes de arquivo validados; veja "Gravação no servidor" |
| Arquivo malicioso no backup (restauração) | Extração bloqueia `..`, caminhos absolutos e escrita através de links; nunca sobrescreve |
| Injeção de comando nos jobs de banco | Sem shell com dados do usuário: argumentos em lista, nomes validados, segredos por variável de ambiente |
| Operador de uma equipe vendo ou mexendo no que é de outra (0.0.87) | Escopo calculado a cada pedido; toda rota com item no caminho passa por um guarda que responde 404 fora da equipe; listas, painel e PDF filtrados; agente e storages do corpo do job conferidos; o canal com os agentes recusa agente fora do escopo; teste que percorre todas as rotas |
| Dependências vulneráveis | `govulncheck` e `npm audit` no CI (semanal e a cada PR) |

### Equipes (0.0.87)

O escopo de quem não vê todas as equipes é recalculado a cada pedido (`store.ScopeOf`). Ele vale para:
- os agentes da equipe;
- os storages da equipe (cada storage fica em uma equipe só; nada é compartilhado).

As proteções são três, independentes:
1. **Guarda nas rotas:** toda rota de operador ou leitor com um item no caminho passa por `guard`, que responde 404 fora do escopo, igual a um item inexistente.
2. **Ids no corpo:** as listas filtram pelo escopo, e o job novo ou editado confere o agente, o storage, as cópias e as etapas.
3. **Canal dos agentes:** `agentsrv.Call` e o download recusam um agente fora do escopo do pedido.

O teste `TestEquipesNenhumaRotaVazaOutraEquipe` lê as rotas do código. Ele falha se uma rota nova com item no caminho não tiver guarda, e confere o 404 de cada uma.

O administrador e quem tem **Todas as equipes** não têm escopo. A restauração em outro agente continua só para administradores.

Desde a 0.0.88, os usuários do AD e do login da empresa recebem as equipes das permissões a cada login, como o perfil, e não podem ser mudados à mão. O operador cadastra storages, que nascem na equipe dele; as rotas de acessos, reautorização e exclusão passam pelo guarda de equipe, e o teste e a reautorização de um storage salvo conferem o id do corpo contra o escopo.

### Notificações por equipe (0.0.90)

Os remetentes, destinatários e resumos têm `team_id` (0 = do sistema, só o administrador vê). As rotas de notificação aceitam operadores e passam pelo guarda de equipe (`resChannel`, `resSender`, `resAgent`, `resJob`); as listas e o histórico de envios são filtrados pelo escopo.

- **Segredos do sistema:** o operador não recebe a configuração do remetente padrão do sistema (servidor, usuário, se há senha, token), só se ele existe. O teste de um remetente só reaproveita a senha ou o token gravados de um remetente visível; com o id 0 (o padrão do sistema), o operador é recusado no e-mail, porque escolhe o servidor do teste e receberia a senha. No Telegram, o teste dos IDs pode usar o bot da equipe ou o do sistema: o token só vai ao Telegram.
- **Envio:** o remetente escolhido num destinatário só vale se for da mesma equipe (ou do sistema); senão, vale o padrão da equipe e, sem ele, o do sistema. O padrão do sistema nunca é o de uma equipe, e é o único que manda os códigos do 2FA por e-mail.
- **Vínculos:** um destinatário de equipe só pode ser responsável por agentes e roteadores dela e só recebe avisos dos jobs dela; um resumo de equipe só vai para destinatários dela. Mudar o agente de equipe (ou o job de agente) apaga os vínculos que deixaram de caber (`PruneNotifyLinks`). Quando o operador grava os responsáveis ou os avisos, os destinatários que ele não vê continuam.

## O que **não** está coberto (leia)
- **Quem controla o Server controla os agentes:** ele define o que será salvo e para onde. Por isso as **listas de permissão do agente** existem: use-as.
- **`docker.sock` = controle total do Docker do host.** Desde a 0.0.33 o socket é **obrigatório** no agente em contêiner (ele não sobe sem o socket); no pacote `.deb`/`.rpm` (0.0.36) é opcional, e o agente só usa o Docker se ele estiver instalado na máquina. Proteja a máquina do agente como a do próprio Docker e restrinja `CORUJA_ALLOWED_CONTAINERS` aos contêineres de banco.
- O agente roda como **root** (precisa ler arquivos de outros donos). O compose reduz as capacidades a `DAC_READ_SEARCH` e `DAC_OVERRIDE`.
- As credenciais de banco ficam em texto no disco do **agente** (`/var/lib/coruja-agent/jobs.json`, permissão 600): quem controla o agente já alcança o banco.
- Os backups em `/backups` e na nuvem **não são cifrados por este sistema** (a segurança vale a da pasta e da conta). Se precisar de criptografia do arquivo, cifre a pasta/volume ou use a criptografia do provedor.
- O Server não faz limitação de taxa geral na API (só no login/matrícula): coloque-o atrás de um proxy se for exposto à internet.

## Checklist de endurecimento
- [ ] HTTPS na interface (proxy reverso com `CORUJA_TRUST_PROXY=true`, ou `CORUJA_TLS_CERT/KEY`).
- [ ] Porta `8080` acessível só a quem administra; a porta de cada agente (padrão `23847`) acessível só ao IP do Server (firewall).
- [ ] Primeiro acesso com `admin`/`admin` feito logo após a instalação (senha padrão trocada) antes de expor a porta 8080.
- [ ] 2FA ativo e **exigido** (Segurança > Exigir 2FA); sessão curta (ex.: 8 h).
- [ ] Backup do banco **e** da pasta `/data` (`/srv/coruja-server/data`) guardados **fora** do servidor (veja Operação).
- [ ] Agentes com `CORUJA_ALLOWED_PATHS` / `CORUJA_ALLOWED_CONTAINERS` e `/host` montado só com o necessário.
- [ ] Contas de nuvem com acesso mínimo (Google: escopo `drive.file`; OneDrive: `Files.ReadWrite`).
- [ ] Imagens fixadas por versão (nunca `latest` em produção) e atualizadas com o [CHANGELOG](../CHANGELOG.md) em mãos.
- [ ] Revisar a página Auditoria periodicamente; usuários em perfis mínimos (Operador/Somente leitura).

Para relatar uma vulnerabilidade, veja [SECURITY.md](../SECURITY.md).

## Exceção do Dropbox

No Google Drive e no OneDrive o agente recebe só o endereço de uma sessão de envio. O Dropbox não oferece isso para arquivos grandes, então o Server emite para o agente um **token de curta duração (cerca de 4 horas)** com o único escopo `files.content.write`, restrito à pasta do aplicativo. Esse escopo permite gravar e também **apagar** arquivos dessa pasta: um agente comprometido poderia remover backups da conta Dropbox durante a validade do token. Atenuantes: o Dropbox mantém os arquivos apagados recuperáveis por um período (conforme o plano da conta), e o token não lê o conteúdo nem alcança o restante do Dropbox. Se isso não for aceitável, use outro destino para esse job.

## Destinos de rede

Em SFTP, FTP, SMB e pasta local o **agente recebe as credenciais do destino** (exceção à regra de que credenciais ficam só no Server): sem isso ele não conseguiria gravar numa rede que o Server não alcança. Use uma conta exclusiva para backups, com acesso apenas à pasta de destino. Um agente comprometido pode ler, alterar e apagar o que essa conta alcança; se o armazenamento oferecer snapshots ou imutabilidade, habilite. Veja [DESTINOS.md](DESTINOS.md).

## Navegação de pastas pela interface
Para "clicar e selecionar", o Server pede ao agente a listagem de uma pasta.
- O que trafega: **nomes** de pastas e arquivos e o tamanho dos arquivos, nunca o conteúdo. Nada é guardado no Server.
- Quem pode: perfis **Operador** e **Administrador** (os mesmos que já podem criar um job com qualquer caminho permitido e baixar o resultado). Somente leitura não navega.
- No agente: a listagem fica presa à raiz do host (ou à pasta de backups), **não segue atalhos** e respeita `CORUJA_ALLOWED_PATHS` (só aparecem os itens permitidos e o caminho até eles).
- Pastas de destino: nas nuvens quem lista é o Server; nos destinos de rede, o agente do job, com as mesmas credenciais usadas no envio.

## Gravação no servidor (`/host-rw`)
Para a **pasta do backup local** ser escolhida no painel, o agente precisa gravar no servidor. A stack padrão monta `/:/host-rw`.
- **O que muda no risco:** com essa montagem, quem dominar o **contêiner do agente** pode alterar qualquer arquivo do servidor, o que equivale a root nele. Sem ela, o agente só grava em `/backups` e `/destinos` (e storages "pasta local" com pasta escolhida deixam de funcionar).
- **O que o agente faz com ela:** grava somente os arquivos de backup (`<agente>_<job>_AAAA-MM-DD_HHh-MMm-SSs.tar.gz`, ou a pasta `<agente>_<job>_AAAA-MM-DD_HHh-MMm-SSs/` no backup em pasta, e temporários) na pasta escolhida, e a retenção só apaga arquivos e pastas com esse padrão e o nome do job. A origem continua sendo lida por `/host`, somente leitura. Atalhos e `/`, `/proc`, `/sys`, `/dev` e `/run` não são aceitos.
- **Server comprometido:** ele pode mandar gravar backups em outra pasta permitida. `CORUJA_BACKUP_ROOTS`, definido na stack do agente, limita isso e não pode ser mudado pelo painel.
- **Para não conceder a permissão:** remova a linha `/:/host-rw`; o backup local fica na pasta padrão do agente.

## Credenciais do agente fora dos backups
A pasta de dados do agente guarda a credencial dele e a definição dos jobs, que pode conter senhas de bancos e de destinos de rede (arquivos com permissão 600). Ela **nunca entra na origem de um backup**, mesmo quando o `/` inteiro é selecionado. Consequência: para recuperar um agente perdido, matricule-o de novo com um token novo.

Isso vale só para essa pasta. Um backup de pastas do sistema continua levando os outros segredos do servidor que estiverem nelas (inclusive o arquivo da stack, se tiver senhas ou token); trate o destino como um local confidencial.

## Conexão do Server com os agentes
Desde a 0.0.17 é o Server quem abre a conexão TCP com cada agente, no IP e na porta cadastrados na interface. O resto não mudou:
- **O agente confere o Server primeiro:** antes de qualquer outra coisa, ele faz o handshake TLS 1.3 como cliente e exige o certificado cuja impressão digital veio no token de matrícula. Quem não tiver a chave privada do Server não passa daí (testado com um "Server" impostor). Um ataque de interceptação na rede também não.
- **O Server confere o agente:** na primeira conexão, pelo token de uso único; depois, pela credencial do agente (o Server guarda só o hash).
- **Porta aberta no agente:** é uma superfície nova. O agente limita os handshakes simultâneos, derruba conexões que não concluem o TLS em 15 s e não registra no log cada tentativa estranha. Desde a 0.0.91, o instalador do Windows e o pacote .deb/.rpm liberam a porta no firewall da máquina para **qualquer origem** (o padrão escolhido para a instalação funcionar de primeira): quem não for o Server não passa do TLS. Para reduzir a superfície, restrinja a regra ao IP de saída do Server (no Windows, `coruja-agent firewall liberar <porta> <IP>`; no Linux, uma regra do firewalld ou do ufw só para esse IP).
- **Quem cadastra o endereço:** Operador ou Administrador. O Server só tenta um handshake TLS nesse endereço; não envia dados a quem não for o agente.

## Agente no Windows (0.0.91)
- **Serviço como Sistema Local:** o agente precisa ler qualquer arquivo das unidades (inclusive os de outros usuários) e criar cópias de sombra, o que só o Sistema e os administradores podem. É o equivalente ao root do agente Linux; as restrições `CORUJA_ALLOWED_PATHS` e `CORUJA_BACKUP_ROOTS` valem igual (aceitam `C:\Dados`).
- **Pasta do agente fechada:** `C:\ProgramData\Coruja Backup\Agente` (configuração com o token, credencial, senhas dos jobs, backups locais e log) fica só para o Sistema e os Administradores, sem herdar as permissões do `ProgramData` (onde qualquer usuário lê). O ícone da bandeja lê só o estado do agente, numa pasta separada (`C:\ProgramData\Coruja Backup\Estado`), sem segredos; ele roda como o usuário, sem privilégios, e o que precisa de administrador (abrir o log, reiniciar o serviço) passa pela confirmação do Windows.
- **Firewall:** o instalador libera a porta do agente para qualquer origem, como o pacote Linux: a conexão continua exigindo o certificado do Server fixado no token (TLS 1.3). Para restringir, `coruja-agent firewall liberar <porta> <IP do Server>`.
- **Instalador sem assinatura digital:** por enquanto o `.exe` não é assinado, e o Windows avisa ao abrir. Baixe só da página de releases do projeto e confira o SHA-256 no `SHA256SUMS` da release.
- **Liberar permissões numa restauração:** no Windows, dá controle total aos Usuários autenticados da máquina no que foi restaurado (a lista de acesso vale para o que está dentro).
- **SQL Server (0.0.92):** quem grava e lê o `.bak` é o serviço do SQL Server, não o agente. Por isso, durante o backup e a restauração, a pasta temporária do trabalho (dentro da pasta fechada do agente) ganha uma permissão para a conta do serviço da instância (`NT SERVICE\MSSQL$NOME` ou `NT SERVICE\MSSQLSERVER`, e a conta configurada no serviço, se for outra), e a pasta é apagada no fim. Nenhuma outra pasta do agente é aberta.
- **Login do SQL Server:** com o usuário vazio, o agente entra como a conta dele (Sistema Local), que precisa ser `sysadmin` para salvar todos os bancos. Quem preferir não dar esse papel ao Sistema Local pode usar um login SQL só para o backup (`db_backupoperator` em cada banco e `dbcreator` para os testes de restauração). A senha fica cifrada no Server, como as dos outros bancos. A conexão local usa a memória compartilhada; com a porta TCP, vai criptografada para `127.0.0.1`.

## Login pelo Active Directory

Em **Usuários › Active Directory**, o administrador liga o login pelo AD, sem editar arquivos:

- **Conexão:** servidor, segurança (**LDAPS** na 636, recomendado; **StartTLS** na 389; ou sem criptografia, só para testes, porque a senha trafega aberta), domínio e uma conta de consulta (usuários e grupos são procurados no domínio inteiro). Uma conta comum do AD basta: o Coruja só lê o diretório. A senha dessa conta fica **cifrada** no banco (o mesmo cofre das senhas de storages e nuvens), nunca volta para a tela e nunca vai para logs nem para a auditoria.
- **Testar conexão** mostra cada etapa (nome do servidor, porta, TLS, login da conta, base) e diz qual falhou: DNS, firewall ou porta errada, certificado não confiável, vencido ou com outro nome, senha errada, conta bloqueada ou expirada, base inexistente.
- **Permissões:** na árvore (OUs, contêineres, grupos e usuários) ou pela busca, cada grupo ou usuário recebe um perfil: Administrador, Operador ou Somente leitura. A permissão fica presa ao `objectGUID`, então mover ou renomear o objeto no AD não a quebra. Grupos dentro de grupos contam; com mais de uma permissão vale o **maior** perfil; sem nenhuma, a pessoa não entra. **Conferir o acesso de um usuário** mostra o perfil que um login receberia, e por quê, sem pedir a senha dele.

**No login:** a pessoa digita `usuario`, `DOMINIO\usuario` ou `usuario@dominio`. O Coruja acha o usuário com a conta de consulta, confere se está ativo, confere a senha entrando no AD com ela e lê os grupos. Uma senha vazia é recusada antes de falar com o AD (no LDAP, ela viraria um login anônimo). Conta desativada, bloqueada ou com senha vencida é recusada com o motivo; senha errada, com a mensagem de sempre. O usuário é criado no Coruja no primeiro login, marcado **AD**, e o perfil e o nome são atualizados a cada login. A senha dele é a do AD (não é guardada no Coruja), e nem ele nem um administrador a trocam pelo Coruja. O 2FA do Coruja continua disponível e segue a política de **Segurança**. Bloquear o usuário no Coruja vale mesmo que o AD o libere.

**Mudanças:** alterar ou remover uma permissão, desligar o login pelo AD ou apontar para outro servidor ou domínio encerra as sessões de quem entrou pelo AD (o novo perfil vale no próximo login), menos a de quem fez a mudança: o perfil dele é conferido na hora no AD, e ele só sai se perder o próprio acesso. A remoção de alguém de um grupo, feita no próprio AD, vale no próximo login dele.

**Porta de emergência:** os usuários **locais** continuam entrando, mesmo com o AD fora do ar, e um usuário local tem prioridade sobre um do AD com o mesmo login. O Coruja sempre mantém pelo menos um **administrador local** ativo (um administrador do AD não substitui), para não ficar sem acesso se o AD cair.

## Login federado (OAuth / OpenID Connect)

Em **Usuários › OAuth / OpenID Connect**, o administrador liga o login pelo serviço de login da empresa, com modelos para **AD FS** (Windows Server), **Microsoft Entra ID**, **Google**, **Keycloak** ou qualquer provedor OpenID Connect (**Outro**). Cada provedor entra de um destes dois jeitos (campo **Como as pessoas entram**):

- **Usuário e senha na tela do Coruja** (padrão, menos no Google): a pessoa digita o login e a senha no formulário de sempre, e o Coruja os manda ao **endpoint de token** do provedor (`grant_type=password`, com o ID e o segredo do cliente) pela conexão TLS que ele mesmo abre. Quem confere a senha é o provedor; o Coruja **não grava** a senha, só recebe o ID token (com a assinatura conferida, como no outro modo) e, com ele, quem a pessoa é e os grupos. O **domínio do login** (opcional) completa quem digita só o usuário: `maria` vira `maria@empresa.com.br`, como o AD FS e o Entra ID esperam. Ordem na tela de login: usuário local; depois o AD (se ligado); depois os provedores no modo senha, na ordem em que foram criados (quem já entrou por um provedor vai direto a ele). Quem digita `usuario@dominio` só é enviado aos provedores daquele domínio (o **domínio do login** ou os domínios permitidos), para a senha de uma empresa nunca ir ao provedor de outra; com mais de um provedor no modo senha, configure o domínio de cada um. Senha errada conta no limite de tentativas como qualquer login; provedor fora do ar ou cliente sem o fluxo de senha liberado **não** contam e aparecem com o motivo. Contas que exigem o **MFA do provedor** (ou acesso condicional, no Entra ID) não entram por este modo: a mensagem pede o modo botão. No Keycloak, o cliente precisa de **Direct access grants**; no AD FS (aplicativo de servidor), o fluxo já vem liberado.
- **Botão (pelo site do provedor):** o provedor ganha um botão **Entrar com…** na tela de login, e a senha (e o MFA do provedor) é digitada no site dele, nunca no Coruja. É o único modo do Google.

- **Endereço de retorno** (modo botão): sai do endereço público do sistema (**Administração › Sistema**): `https://seu-endereco/auth/oidc/callback`. É o que se cadastra no provedor. Sem o endereço público, nenhum provedor no modo botão pode ser ligado.
- **Protocolo:** fluxo de código de autorização com **PKCE (S256)**, `state` e `nonce` aleatórios e de uso único, presos ao navegador que começou o login (um cookie só do login, que expira em 10 minutos). O ID token tem a **assinatura conferida** pelas chaves públicas do provedor (RS256/384/512, PS256/384/512 e ES256/384/512; `none` e HMAC são sempre recusados, mesmo que o provedor publique uma chave simétrica), além de emissor, público (o ID do cliente), validade (com 2 minutos de tolerância de relógio) e `nonce`. As chaves são relidas sozinhas quando o provedor as troca (rotação). Só a biblioteca padrão do Go, sem dependência nova.
- **Segredo do cliente:** a configuração inteira fica **cifrada** no banco (o mesmo cofre das senhas de storages e nuvens). O segredo nunca volta para a tela e nunca vai para logs nem para a auditoria.
- **Testar conexão** confere a configuração do provedor (descoberta), as chaves de assinatura e as credenciais do cliente (sem login: um código falso no provedor diz se o ID e o segredo foram aceitos). **Testar login** (só administradores) faz um login de verdade no provedor (no modo senha, com um usuário e senha digitados ali mesmo) e mostra o que ele mandou: login, nome, e-mail, os **grupos** e o perfil que a conta receberia, com botões para dar acesso direto. Nenhuma sessão é aberta no teste.
- **Permissões:** por **grupo** (exatamente como o provedor manda: nome no AD FS, ID do objeto no Entra ID, caminho como `/TI` no Keycloak), por **usuário** (login ou e-mail) ou por **domínio** do e-mail (útil para o Google, que não manda grupos). Usuário e domínio só valem com o **e-mail confirmado** pelo provedor. Vale o **maior** perfil; sem nenhuma permissão, a pessoa não entra. O provedor também pode aceitar **só e-mails de certos domínios** (no Google, isso também limita a escolha de contas ao domínio do Workspace).

**No login:** o usuário é criado no Coruja no primeiro login, marcado **SSO**, preso ao identificador da pessoa no provedor (`sub`, que não muda se ela trocar de nome ou de e-mail); login, nome, e-mail e perfil são atualizados a cada login. Ele não tem senha no Coruja (a senha é a do provedor), e nem ele nem um administrador a trocam pelo Coruja. O 2FA do Coruja continua disponível (e segue a política de **Segurança**): quem o ativou digita o código depois da senha (ou de voltar do provedor); para desativá-lo, basta o código. Bloquear o usuário no Coruja vale mesmo que o provedor o libere. Se o login já for de outro usuário do Coruja (local, do AD ou de outro provedor), o login é recusado com o motivo.

**Mudanças:** alterar ou remover uma permissão, desligar o provedor ou trocar o emissor, o cliente ou a declaração do login encerra as sessões de quem entrou por ele. Remover o provedor desativa os usuários dele (o histórico e a auditoria continuam com o nome deles).

**Porta de emergência:** como no AD, os usuários **locais** continuam entrando mesmo com o provedor fora do ar, e o Coruja sempre mantém pelo menos um **administrador local** ativo.

## Dispositivo confiável no 2FA (0.0.89)

Na tela do código, **Confiar neste dispositivo por 30 dias** grava um token aleatório num cookie próprio (`coruja_dispositivo`, HttpOnly, SameSite=Strict, Secure no HTTPS); o Server guarda só o SHA-256, preso ao usuário e com validade de 30 dias. Nos logins seguintes desse usuário nesse navegador, o código não é pedido; a senha (local, do AD ou do provedor) continua sendo conferida sempre, e cada login sem o código fica na auditoria (`login.2fa_dispositivo`). Trocar a senha ou mexer no 2FA (ativar, desativar, recriar, reset pelo administrador ou pela linha de comando) apaga todos os dispositivos do usuário; em **Minha conta**, **Esquecer todos** faz o mesmo. Não marque em computador compartilhado.

## Verificação em duas etapas por e-mail

Além do aplicativo autenticador, cada usuário pode receber o código do 2FA **por e-mail** (Minha conta › Verificação em duas etapas). A opção só aparece quando há um remetente de e-mail configurado (Notificações › Remetentes); o código sai sempre pelo remetente **padrão**.

- **Ativar:** o código vai ao e-mail informado, e digitar o código confirma que o endereço é da pessoa. Para quem entra pelo AD, o e-mail é o do AD. São gerados códigos de recuperação, como no aplicativo.
- **Login:** depois da senha, um código de 6 dígitos chega por e-mail. Ele vale **10 minutos**, serve **uma vez** e aceita no máximo 5 tentativas; um novo pedido (**Reenviar**, no máximo um por minuto) invalida o anterior. Só o hash do código fica no banco.
- Com o 2FA por e-mail ativo, o e-mail da conta não pode ser trocado (o código iria para outro lugar): é preciso desativar antes. Desativar pede a senha e um código novo.
- Se o e-mail não chegar (SMTP fora do ar, remetente removido), a pessoa entra com um **código de recuperação**, e um administrador pode zerar o 2FA dela em Usuários. Ao remover o remetente, a tela avisa quantos usuários usam o 2FA por e-mail.
- O aplicativo autenticador continua sendo o método mais seguro (não depende da caixa de e-mail).
