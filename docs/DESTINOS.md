# Storages de rede e pasta local

Além das nuvens (Google Drive, OneDrive e Dropbox), o Coruja Backup grava em **SFTP**, **FTP/FTPS**, **SMB/CIFS**, **NFS** e numa **pasta local** da máquina do agente (outro disco, um volume iSCSI ou um HD USB já montados). Tudo é configurado na tela **Storages**: nada precisa ser montado na stack do agente.

## Equipamento, acessos e compartilhamento (0.0.39)

Um storage de rede é o **equipamento**: o NAS ou servidor (tipo, endereço, porta e as opções do servidor, como TLS no FTP, a impressão digital no SFTP e a conferência). Num mesmo equipamento costuma haver vários compartilhamentos, cada um com as permissões de um usuário, e por isso o storage se organiza assim:

- **Acessos:** cada storage tem um ou mais acessos, cada um com as credenciais de um usuário do equipamento (no NFS, o UID/GID de quem grava). No SFTP, cada acesso tem também a **sua pasta** no servidor (veja [SFTP](#sftp)). Em **Storages**, cada equipamento lista os acessos, com **Testar**, **Editar** (senha vazia mantém a atual), **Excluir** (só se nenhum job usar e não for o único) e **+ Acesso**. Credenciais novas valem para os jobs no próximo backup.
- **Compartilhamento no job:** o compartilhamento SMB ou a exportação NFS é escolhido em cada job, em **Storage**: escolha o acesso (se houver mais de um) e clique no campo do compartilhamento (**Procurar…**): abre uma janela com a lista que o equipamento devolve, com filtro, os compartilhamentos (SMB; os administrativos, como `C$`, ficam de fora) ou as exportações (NFS, como no `showmount -e`). Na mesma janela dá para digitar o nome. A pasta é escolhida dentro dele. No SFTP e no FTP não há compartilhamento: a **pasta base** (opcional) e a pasta do job ficam dentro do servidor (no SFTP, dentro da pasta do acesso).
- **Testes:** ao criar o storage ou um acesso, o teste entra no equipamento com o usuário e lista os compartilhamentos (SMB), as exportações (NFS) ou a pasta inicial (FTP). No SFTP, depois do login, o acesso só é salvo se passar no teste de gravação na pasta dele. No job, **Testar gravação** (na etapa Storage) faz o agente do job gravar, reler, renomear e apagar um arquivo pequeno na pasta final do job, com o acesso e o compartilhamento escolhidos, criando as pastas que faltarem: é a prova de que aquele usuário pode gravar ali. Listar compartilhamentos e exportações **exige agente 0.0.39**; com um agente mais antigo, digite o nome na mesma janela.
- **Atualização a partir da 0.0.38:** na primeira subida, o Server junta os storages antigos do mesmo equipamento (mesmo tipo, endereço, porta e opções do servidor) num só; credenciais iguais viram um acesso só; o compartilhamento e a pasta base de cada storage antigo vão para os jobs que o usavam. O caminho final de cada job fica **idêntico**: nenhum backup muda de lugar, as cadeias de incremental continuam e nada precisa ser reconfigurado. O storage que sobra fica com o nome do mais antigo do grupo.

## Onde os backups ficam: a pasta do job no storage

Cada job tem uma **pasta no storage** (em **Storage**, o campo **Pasta na exportação**, **Pasta no compartilhamento**, **Pasta no bucket** ou **Pasta no storage**, conforme o tipo). Deixada em branco, ela é preenchida sozinha com:

```
Coruja Backup/<agente>/<job>/
```

Num job "storage3" do agente "storage3", gravado em pasta aberta num NFS, o caminho fica assim:

```
/volume1/backup-storage3/                                   ← a exportação NFS (escolhida no job)
└── Coruja Backup/                                          ← tudo o que o Coruja grava fica aqui dentro
    └── storage3/                                           ← o agente
        └── storage3/                                       ← o job
            ├── storage3_storage3_2026-12-12_20h-53m-51s/   ← um backup (<agente>_<job>_data)
            └── storage3_storage3_2026-12-13_00h-01m-00s/   ← o incremental seguinte
```

Parece repetitivo quando o agente e o job têm o mesmo nome, mas cada nível tem uma razão:

- **`Coruja Backup/`** separa o que é do Coruja do resto do compartilhamento, que muitas vezes é usado por outras ferramentas e pessoas.
- **`<agente>/<job>/`**: um mesmo storage costuma receber backups de várias máquinas e de vários jobs. Cada job ter a **própria pasta** garante que nomes nunca se misturem, e que a **retenção** e a **cadeia de incrementais** (os links físicos para a pasta anterior) só olhem os backups daquele job. Achar o backup de uma máquina no meio de dezenas fica imediato.
- **`<agente>_<job>_<data>`** no nome de cada backup: um arquivo ou uma pasta copiados para outro lugar, ou anexados a um chamado, continuam dizendo de onde vieram e de quando são.

**Dá para mudar.** Quando a exportação ou o compartilhamento já é exclusivo de uma máquina (por exemplo, `backup-storage3` só para o storage3), a pasta do job pode ser só `Coruja Backup`, ou qualquer outra. Os jobs de **várias etapas** usam a pasta do job principal, e cada etapa tem nomes próprios.

**Cuidado ao mudar a pasta de um job que já tem backups.** Os backups antigos **não são movidos**: continuam na pasta anterior. A retenção e os incrementais passam a olhar só a pasta nova: o próximo incremental vira um full, e as cópias antigas deixam de ser apagadas pela retenção. Prefira mudar num dia de full e mover ou apagar a pasta antiga à mão quando não precisar mais dela.

## Quem faz o quê

Um NAS ou servidor interno normalmente só é alcançado pela rede do agente. Por isso, nesses storages **o agente** grava, confere e aplica a retenção. O Server guarda a configuração **cifrada** e a entrega ao agente pelo canal TLS (no agente ela fica em arquivo com permissão 600). Para testar um storage, escolha o agente que vai acessá-lo.

Cada envio segue a ordem: grava como `nome.coruja-part` → confere → renomeia → **só então** aplica a retenção (que nunca apaga o arquivo mais novo e só mexe nos arquivos do próprio job). Se algo falhar no meio (inclusive um cancelamento), o temporário é apagado e os backups antigos ficam intactos.

| Conferência | O que faz |
| :--- | :--- |
| **Completa** (padrão) | Relê o arquivo do storage e compara o SHA-256. Dobra o tráfego. |
| **Rápida** | Compara só o tamanho. |

## Espaço ocupado (barra da tela de Storages)

Nos storages de rede (NFS, SMB, SFTP e pasta local), quem alcança o equipamento é o agente: um NFS costuma liberar só alguns IPs. Por isso, o Server pede a medição a um agente conectado que **já grava** no storage, pelo acesso e pela pasta de um job. Isso acontece 1 minuto depois de o Server subir e, depois, a cada 15 minutos. O S3 não tem teto, e o FTP não informa o espaço.

- **↻ (medir agora):** mede na hora pelo mesmo caminho. Se não der, o motivo aparece **na própria linha do storage** (0.0.81), com o atalho **medir por outro agente**.
- **Storage sem job (0.0.81):** ninguém grava nele ainda, então o "medir agora" abre uma janela para escolher o **agente** (e o **acesso**, se houver mais de um).
  - No NFS e no SMB, o agente lista as exportações/compartilhamentos que o acesso alcança. Com uma só, ele mede nela; com várias, a janela pergunta em qual medir.
  - O resultado fica gravado na barra. Quando um job passar a usar o storage, a medição a cada 15 minutos segue sozinha.

## Como gravar: gerar no agente ou direto no storage

Nos storages desta página (não nas nuvens), o job escolhe **como gravar**:

- **Gerar no agente e depois enviar** (padrão): o `.tar.gz` é gerado e conferido na pasta do backup local, depois enviado. Permite manter cópias no agente, para restaurar mais rápido.
- **Gravar direto no storage:** o `.tar.gz` vai em fluxo para o storage, **sem arquivo no agente**. Útil quando a máquina do agente tem pouco espaço livre. Na conferência completa, o arquivo é relido do storage e conferido pelo SHA-256 **e** pela estrutura do tar (todos os itens legíveis) antes de receber o nome final; a retenção só roda depois disso.
  - Jobs de banco ainda fazem o dump numa pasta temporária do agente (apagada ao final); só o pacote final vai direto.
  - Se a rede cair no meio, o backup daquela execução falha (não há cópia local para reenviar depois). A próxima execução agendada tenta de novo.
  - Exige agente **0.0.19** ou mais novo.

## Formato: .tar.gz ou pasta com os arquivos abertos (0.0.29)

Nos jobs de pastas e arquivos, **Storage → Formato do backup**:

- **Compactado (.tar.gz)** (padrão): um arquivo por execução, como sempre. Vale também nas nuvens.
- **Pasta com os arquivos abertos:** cada execução vira uma pasta `<agente>_<job>_AAAA-MM-DD_HHh-MMm-SSs/` com a árvore original, arquivo por arquivo, gravada **direto** no storage (ou na pasta do backup local, num job sem storage). Dá para abrir e copiar sem o Coruja.
  - A pasta é gravada como `<nome>.coruja-part` e só recebe o nome final com tudo conferido. O **cancelamento** pedido no painel a apaga ou a mantém, conforme a escolha de quem parou ("manter o que já foi copiado", 0.0.98: a execução seguinte continua dela). Uma **falha** com mais de 1 GiB gravado, ou o agente parado no meio (reinício, atualização, desligamento), a **mantém**, e a execução seguinte **continua dela**: aproveita o que já está gravado e não mudou na origem desde o início da interrompida (conferido pelo SHA-256), regrava o resto e retira o que saiu da origem (0.0.72 a 0.0.76).
  - Cada arquivo tem o SHA-256 calculado na leitura da origem e é conferido depois de gravado (relido do storage, na conferência completa).
  - **Incrementais:** o que não mudou vira um **link físico** para o arquivo da pasta anterior. Cada pasta continua completa por si. Pasta local, NFS e SFTP (servidor OpenSSH) têm link físico; **SMB e FTP não têm**, então cada pasta é uma cópia completa.
  - O catálogo `.coruja-catalogo.json.gz`, na raiz da pasta, guarda SHA-256, permissões, dono, data e links simbólicos de cada item (SMB e FTP não guardam esses dados). A restauração pelo Coruja confere cada arquivo e reaplica tudo.
  - A pasta de cada execução fica só com o dono (700) onde o storage permite. Com os arquivos abertos, quem tem acesso ao storage lê o conteúdo diretamente: proteja o storage de acordo.
  - A retenção conta pastas (e `.tar.gz` antigos do mesmo job). Nas nuvens, só `.tar.gz`. Exige agente **0.0.29**.

## SFTP
- Senha ou chave privada (sem frase-senha), em cada acesso.
- No primeiro teste, a **impressão digital** do servidor é mostrada para você confirmar e fica fixada. Se o servidor mudar de chave (reinstalação ou ataque), o envio é recusado; crie o storage de novo depois de conferir.
- **Uma pasta para cada acesso (0.0.55):** no mesmo servidor, cada acesso grava na sua pasta. Ex.: o acesso `snake` em `/mnt/dados/snake` e o acesso `matriz` em `/mnt/dados/matriz`. A lista de storages mostra a pasta ao lado de cada acesso.
  1. No cadastro do storage (primeiro acesso) ou em **+ Novo acesso**, teste o login (**Testar storage** ou **Testar acesso**).
  2. Em **Pasta deste acesso**, o agente mostra as pastas que o usuário enxerga: entre nelas, **↑ Subir**, volte à pasta inicial (**~**), vá à raiz (**/**) ou digite o caminho (se não existir, o teste a cria).
  3. Clique em **Testar gravação nesta pasta**: o agente grava, renomeia, relê, lista e apaga um arquivo pequeno ali, com o usuário do acesso. Sem permissão, o erro aparece na hora e o acesso não é salvo.
- **Trocar a pasta:** no lápis do acesso › **Trocar a pasta**, sem digitar a senha de novo. A pasta nova também passa pelo teste de gravação.
- **Nos jobs:** a pasta do job fica dentro da pasta do acesso escolhido; a **pasta base** do job (opcional) é relativa a ela. Comece com `/` para um caminho absoluto no servidor.
- **Da 0.0.54:** a pasta que ficava no storage passa sozinha para os acessos que ainda não tinham uma. Revise os acessos que devem gravar em outra pasta.

## FTP / FTPS
- Padrão: **FTPS explícito**. Há também o implícito (porta 990) e o FTP sem criptografia, que envia **senha e arquivos em texto puro** (use apenas em rede isolada).
- "Aceitar certificado autoassinado" cifra o tráfego, mas não verifica a identidade do servidor.
- Usa modo passivo: o servidor precisa liberar as portas passivas para o agente.

## SMB / CIFS
- SMB 2/3 com NTLM, direto do agente (não precisa montar nada nem de privilégios). No storage, informe o servidor; em cada acesso, usuário, senha e, se houver, domínio; no job, o compartilhamento.

## NFS
O agente fala **NFSv3 direto pela rede**, com um cliente embutido: não monta nada na máquina, não precisa de pacotes no host nem de privilégios extras no contêiner. No storage, informe o servidor; no job, a **exportação** (como aparece em `showmount -e`, ou escolhida em **Procurar…**).

No servidor NFS, libere o IP do agente em `/etc/exports` e recarregue com `exportfs -ra`:

```
/srv/backups  10.0.0.5(rw,sync,no_subtree_check)
```

- **Quem grava (UID/GID):** o NFS identifica quem grava por números. O padrão é 0 (root), mas com `root_squash` (o padrão dos servidores) o root vira "nobody". Informe no acesso o UID/GID do dono da pasta exportada, ou use `all_squash,anonuid=…,anongid=…` na exportação.
- **Portas:** o agente consulta o portmapper (porta 111) para achar o MOUNT e o NFS (normalmente 2049). Libere essas portas do agente até o servidor. Se o servidor não tiver portmapper, informe a porta do NFS.
- **Porta de origem:** a maioria das exportações só aceita clientes vindos de portas abaixo de 1024. O agente usa essas portas automaticamente (o Docker as libera dentro dos contêineres, mesmo com `cap_drop: ALL`). Se o agente rodar fora do Docker sem root, use a opção `insecure` na exportação.
- Só **NFSv3** com `sec=sys` (AUTH_SYS), que é o padrão de Linux, Synology, QNAP, TrueNAS e Windows Server. Não funcionam: servidores só NFSv4 (inclusive **AWS EFS** e **Azure Files NFS**) e exportações com Kerberos (`sec=krb5`, `krb5i`, `krb5p`).
- **Segurança:** no NFSv3 com `sec=sys`, o servidor confia no UID informado pelo cliente e os dados trafegam **sem criptografia**. Libere a exportação só para o IP do agente e use uma rede interna confiável (de preferência uma VLAN de backup).

## Amazon S3 e compatíveis (0.0.45)

AWS e qualquer serviço compatível com S3 (Wasabi, Backblaze B2, Cloudflare R2, MinIO, SeaweedFS...). O agente fala direto com o bucket, com a chave do storage, assinando cada requisição com AWS Signature V4. Nada passa pelo Server.

- **Storage:** serviço (AWS, ou o endereço e, se preciso, a região do compatível) e a classe de armazenamento (Standard, Intelligent-Tiering, Standard-IA, One Zone-IA ou Glacier Instant Retrieval; Glacier e Deep Archive são recusados porque a leitura não é imediata). O **acesso** é a chave: Access Key ID e Secret Access Key (cifrados no Server). O **bucket é escolhido no job**, numa lista com os buckets que a chave enxerga (permissão `s3:ListAllMyBuckets`; sem ela, o nome é digitado), e depois a pasta dentro dele. Na AWS, a região de cada bucket é descoberta sozinha.
- **Envio:** em partes de 16 MiB (crescem sozinhas para arquivos grandes, até ~5 TB), algumas ao mesmo tempo, com no máximo 64 MiB de memória. Cada parte vai assinada com o SHA-256 do próprio conteúdo e com o Content-MD5: o serviço recusa a parte se o que chegou não confere. Uma parte que falha por rede é reenviada.
- **Conferência:** por padrão, **pelo S3** (as partes já foram conferidas pelo serviço), sem baixar o arquivo de volta. Na AWS, reler o arquivo seria tráfego de saída, cobrado. A conferência completa (relê e compara o SHA-256) continua disponível.
- **Renomear e "link" (formato pasta aberta):** cópias feitas dentro do serviço; o que não mudou entre execuções não sobe de novo.
- **Restauração:** lê só o trecho necessário do arquivo (cabeçalho `Range`).
- **Teste:** o teste do acesso lista o bucket; o teste do storage grava, renomeia, relê, lista e apaga um arquivo pequeno. Erros comuns são explicados: chave inexistente, segredo errado, sem permissão, bucket inexistente, região errada (com a região certa) e relógio do agente errado.
- Exige agente **0.0.45** ou mais novo.

**Na AWS:** crie o bucket (bloqueio de acesso público ligado) e um usuário IAM só para o Coruja, sem acesso ao console, com uma política limitada ao bucket (a primeira linha só serve para listar os nomes dos buckets na hora de escolher; sem ela, digite o nome no job):

```json
{
  "Version": "2012-10-17",
  "Statement": [
    { "Effect": "Allow", "Action": ["s3:ListAllMyBuckets"], "Resource": "*" },
    { "Effect": "Allow", "Action": ["s3:ListBucket", "s3:GetBucketLocation", "s3:ListBucketMultipartUploads"],
      "Resource": "arn:aws:s3:::SEU-BUCKET" },
    { "Effect": "Allow", "Action": ["s3:PutObject", "s3:GetObject", "s3:DeleteObject", "s3:AbortMultipartUpload", "s3:ListMultipartUploadParts"],
      "Resource": "arn:aws:s3:::SEU-BUCKET/*" }
  ]
}
```

Depois gere uma chave de acesso do usuário ("aplicação executando fora da AWS"). Com o **versionamento** ligado no bucket, o que a retenção do Coruja apaga continua guardado como versão antiga: crie uma regra de ciclo de vida que expire as versões antigas depois de alguns dias, ou a conta cresce. Envios em partes interrompidos também ocupam espaço até serem cancelados: o Coruja cancela os que ele mesmo abandona, e uma regra de ciclo de vida que "exclui uploads incompletos" depois de 7 dias cobre o resto.

**Compatíveis:** informe o endereço (sem `https://`), a porta, se usa o formato `/bucket` (MinIO e servidores próprios) e, numa rede local isolada, se é sem HTTPS.

## Pasta local
Qualquer pasta da máquina do agente: outro disco, um volume **iSCSI** ou um **HD USB** já montados no host. Escolha o agente e a pasta no navegador de pastas, que mostra as partições e o espaço livre. Cada job grava numa subpasta dela.

- Usa a mesma montagem gravável da pasta do backup local (`- /:/host-rw`, padrão da stack) e respeita `CORUJA_BACKUP_ROOTS`, quando definido.
- O storage guarda o caminho; os jobs que o usarem gravam nesse mesmo caminho na máquina do **seu** agente.
- **iSCSI:** conecte o alvo no host (`open-iscsi`), formate e monte o dispositivo; depois escolha a pasta.
- Os backups gravados nessa pasta ficam fora das origens automaticamente (não entram em um backup do `/`).

> Se o disco **não estiver montado** no host, a pasta escolhida passa a ficar no disco do sistema (na pasta vazia do ponto de montagem). Escolha uma subpasta que só exista dentro do disco montado: se a montagem falhar, o teste e o backup acusam.

Storages "pasta local" antigos (criados antes da 0.0.19, dentro de `/destinos`) continuam funcionando.

## Cópias em outros storages (0.0.47)
Um job pode mandar o mesmo backup para até **3 storages além do principal** (regra 3-2-1: por exemplo, o NAS da empresa como principal e uma nuvem ou um bucket S3 como cópia fora do prédio). No passo **Outras cópias** do editor (até a 0.0.58, dentro do passo **Storage**), escolha o storage de cada cópia (e o acesso e o compartilhamento ou bucket, nos de rede e no S3), a pasta e a retenção.

- O backup é gerado no agente, vai ao principal e depois a cada cópia, uma por vez. Cada cópia é conferida como o principal e tem a própria retenção, aplicada só depois do envio conferido.
- Se uma cópia falha, a execução termina **com aviso** (o principal está bom) e o arquivo do agente fica guardado, mesmo com "não guardar no agente". O detalhe da execução mostra cada cópia com o caminho, ou o erro.
- Nos incrementais, a cadeia é conferida também nas cópias: se faltar uma parte numa delas, o backup vira full.
- Na restauração, se o arquivo não estiver mais no principal, o agente busca nas cópias. A página Restaurar confere cada backup também nas cópias, e **Baixar da nuvem** busca na cópia quando o principal não tem o arquivo.
- No detalhe da execução, a cópia que falhou tem **Reenviar à cópia**, e uma cópia criada depois do backup tem **Enviar a esta cópia** (enquanto o arquivo estiver no agente).
- As cópias valem no formato **.tar.gz** gerado no agente: o backup em pasta e a gravação direta no storage vão só para o principal. Exige agente 0.0.47.

### Num job com várias etapas (0.0.58)
Cada etapa pode gravar num storage diferente (o padrão do job, outro ou nenhum) e cada cópia escolhe as **Etapas copiadas** (todas ou só algumas). A cópia de uma etapa sai do arquivo gerado no agente depois do envio ao storage **daquela etapa**; por isso só entram etapas com storage, em `.tar.gz` e sem a gravação direta. Uma cópia não pode repetir o lugar do storage de uma etapa que ela copia. Passo a passo e exemplo em [OPERACAO › Jobs com várias etapas](OPERACAO.md#jobs-com-várias-etapas).

## Restauração
O Server não acessa storages de rede, então não há download direto pelo navegador. Na execução, use **Trazer do storage para o agente** (o arquivo é conferido pelo SHA-256) e depois **Extrair no agente**, ou copie o arquivo. Isso vale também para backups gravados direto no storage. Num backup em pasta, use **Navegar e restaurar** ou **Copiar a pasta para o agente**: o agente lê os arquivos direto do storage, conferindo cada um pelo catálogo.
