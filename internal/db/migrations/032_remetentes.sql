-- Coruja Backup · migração 032: vários remetentes (0.0.83).
-- Cada servidor SMTP (kind 'mail') e cada bot do Telegram (kind 'telegram') é um remetente, com a configuração cifrada
-- (config). Um de cada tipo é o padrão (is_default): é o usado pelos destinatários sem remetente escolhido e pelas
-- mensagens do sistema (códigos do 2FA por e-mail). O SMTP e o bot de antes (em settings) são copiados para cá na
-- subida do Server (em Go, porque só ele decifra), e o padrão continua espelhado em settings: uma volta para a 0.0.82
-- segue enviando.
CREATE TABLE notify_senders (
  id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
  kind VARCHAR(10) NOT NULL,
  name VARCHAR(100) NOT NULL,
  config MEDIUMTEXT NOT NULL,
  is_default TINYINT(1) NOT NULL DEFAULT 0,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  UNIQUE KEY uq_senders_name (kind, name)
);
