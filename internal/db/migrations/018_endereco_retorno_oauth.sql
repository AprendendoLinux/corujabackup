-- Coruja Backup · migração 018: endereço de retorno do login das nuvens por popup (Google Drive, OneDrive, Dropbox) vira
-- configuração (Administração › Sistema), em vez de ficar no código. A instalação nasce com o endereço do projeto, que é o
-- cadastrado nos aplicativos de login do Coruja Backup; quem já tiver um valor gravado mantém o seu.
INSERT IGNORE INTO settings (k, v) VALUES ('oauth.broker_url', 'https://corujabackup.com.br');
