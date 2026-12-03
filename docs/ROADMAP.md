# Roadmap

- [x] **Fase 0 – Fundação (0.0.1):** repositório, Server/Agente Go, UI React com temas, MySQL + migrações, Docker, CI.
- [x] **Fase 1 – Núcleo do Server (0.0.2):** usuários e perfis (login, 2FA), matrícula de agentes por token, canal gRPC/TLS, API REST.
- [x] **Fase 2 – Agente e arquivos (0.0.3):** cadastro/status de clients, jobs de pastas (tar+gzip), agendamento com fuso, batimento, fila local.
- [x] **Fase 3 – Conectores de nuvem (0.0.4):** interface `Provider`, OneDrive, Google Drive, verificação por hash, retenção segura.
- [x] **Fase 4 – Bancos de dados (0.0.5):** MySQL/MariaDB, PostgreSQL, MongoDB; teste de restauração automatizado.
- [x] **Fase 5 – Interface completa (0.0.6):** servidores, jobs, histórico, logs ao vivo, temas, logo personalizada, restauração.
- [x] **Fase 6 – Notificações e relatórios (0.0.7):** e-mail, Telegram, PDF A4, configurados pela interface.
- [x] **Fase 7 – Endurecimento e publicação (0.0.8):** TLS, auditoria, limites, documentação, imagens no GitHub Packages.
- [x] **Fase 8 – Pacotes de temas (0.0.9):** temas importáveis (`.zip`) aplicados à interface, ao e-mail e ao PDF; `docs/TEMAS.md`; pacotes de exemplo.
- [x] **Fase 9, parte 1 – Nuvens com um clique (0.0.10):** login por popup no Google Drive, OneDrive e Dropbox (conector novo), tela de escolha de destino com ícones; os três validados com contas reais.
- [x] **Fase 9, parte 2 – Destinos de rede (0.0.12):** SFTP, FTP/FTPS, SMB e pasta local/volume do host (NFS e iSCSI).
- [x] **Usabilidade (0.0.13):** seleção de pastas e arquivos por clique (origem, exclusões e destinos), endereço público do canal dos agentes e botões de copiar funcionando em `http://IP`.
- [x] **Pasta local pelo painel (0.0.14):** servidor inteiro visível, pasta do backup local escolhida na interface com o espaço livre, e o que é do agente (backups, destinos e credenciais) fora dos backups.
- [x] **Clareza da interface (0.0.15):** a máquina do backup é sempre chamada de agente; pastas, arquivos, atalhos e padrões identificados nas listas.
- [x] **Interface nova (0.0.16):** menu lateral, ícones, modais próprios, assistentes de job e agente, execução ao vivo, temas só por pacote com modo claro e escuro, créditos configuráveis e foto do usuário.
- [x] **Conexão invertida (0.0.17):** o Server conecta nos agentes (cadastro com IP e porta; porta padrão 23847); a stack do agente só publica a porta e leva o token.
- [x] **Agenda por cliques e partições (0.0.18):** agenda sem cron, partições com uso na escolha da pasta local, retenção em opções e Storages.
- [x] **NFS, pasta local livre e gravação direta (0.0.19):** NFSv3 por cliente embutido no agente (sem montar nada), pasta local escolhida no navegador de pastas, opção de gravar o backup direto no storage (sem arquivo no agente) e nome e sobrenome dos usuários.
- [ ] **Fase 9, parte 3:** ~~vários destinos por job~~ (0.0.47); SharePoint.
- [x] **Período à escolha (0.0.20):** seletor com atalhos e calendário no Painel e no Histórico.
- [x] **Fase 10, parte 1 – Full + incrementais (0.0.21):** full no dia da semana escolhido, incrementais por data/tamanho/inode com lista do que foi apagado, retenção por cadeia, restauração da cadeia em ordem e "Executar backup full agora".
- [x] **Fase 10, parte 2 – MikroTik (0.0.22):** jobs de MikroTik pelo agente via SSH: export `.rsc` (com ou sem dados sensíveis) e arquivo `.backup` cifrado com senha; impressão digital fixada; restauração testada num RouterOS real (docs/MIKROTIK.md).
- [x] **Fase 11, parte 1 – Restauração de arquivos (0.0.23):** página Restaurar com linha do tempo, navegação no estado de cada backup (inclusive incrementais), versões de um arquivo e restauração só do que for marcado (pasta de restauração ou local original).
- [x] **0.0.25:** instalação do agente guiada (compose ou docker run), cancelamento imediato com estado "Cancelando" e tamanho das pastas no seletor.
- [x] **Fase 11, parte 2 – Restauração de bancos e downloads (0.0.24):** restaurar bancos pela interface (num banco novo ou sobrescrevendo), "Restaurar esta versão", download de arquivos e pastas (.zip) pelo navegador e tamanho das pastas.
- [x] **0.0.29:** backup em pasta com os arquivos abertos (pasta do agente e storages de rede), com links físicos nos incrementais.
- [x] **Domínio próprio (0.0.42):** site e retorno do login das nuvens em `corujabackup.com.br`; página **Sistema** com o endereço de retorno e o endereço público configuráveis.
- [x] **Acesso e avisos (0.0.43):** login pelo Active Directory (perfis por grupo, grupos aninhados), remetentes centralizados (SMTP e bot do Telegram) com listas de destinatários, 2FA por e-mail, estratégia de notificação (a cada job, resumo consolidado em horários, agente offline, ajuste por job) e relatórios novos (resumo executivo, gráficos, PDF completo e logs anexados), sempre com a identidade visual do tema.
- [x] **Login federado (0.0.44):** OAuth / OpenID Connect com modelos para AD FS, Microsoft Entra ID, Google e Keycloak; teste de login com os grupos recebidos e permissões por grupo, usuário ou domínio. Validado com um Keycloak real; AD FS, Entra ID e Google aguardam validação com contas reais.
- [x] **Amazon S3 (0.0.45):** AWS e compatíveis (Wasabi, Backblaze B2, Cloudflare R2, MinIO), envio direto do agente em partes conferidas pelo S3, bucket escolhido no job com região automática; validado na AWS real. Página Storages reorganizada (resumo, busca, filtros e lista compacta).
- [x] **Login federado pela tela de login (0.0.46):** usuário e senha da empresa digitados na própria tela do Coruja e conferidos pelo provedor (AD FS, Entra ID, Keycloak), com domínio do login e envio só ao provedor do domínio; o botão continua para quem usa o MFA do provedor e para o Google. Validado com um Keycloak real.
- [x] **Vários storages por job (0.0.47):** até 3 cópias do backup em outros storages (nuvens, rede, S3), cada uma conferida e com a própria retenção; cópia com falha vira aviso e preserva o arquivo do agente; incrementais conferem a cadeia nas cópias; restauração busca na cópia quando o principal não tem o arquivo. Validado com Google Drive, OneDrive e S3 reais.
- [x] **Desempenho em volumes grandes (0.0.48):** compressão e conferência em paralelo (metade dos núcleos), arquivos pequenos lidos à frente, hashes das nuvens durante o envio e pedaços maiores; backup completo da massa de teste de 295 s para 40–74 s (limitado pelo disco da VM de testes).
- [x] **Retrato compacto (0.0.49):** retrato e catálogo agrupados por pasta, em formato binário lido e gravado em fluxo (os antigos continuam legíveis); com 1 milhão de arquivos, o pico de memória caiu de 1,7 GiB para 436 MiB.
- [ ] **Fase 12 – Piloto:** instalação em ambiente real, só com autorização e em paralelo ao backup existente; validação com contas reais de nuvem e Telegram.

Decisões: formato próprio (compatível com `tar -xzf`) em vez de restic; NFS por cliente NFSv3 embutido no agente (sem privilégios) e iSCSI como "pasta local" num disco já montado no host; aplicativos OAuth registrados pelo mantenedor (pessoa física).
