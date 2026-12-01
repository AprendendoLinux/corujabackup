-- Coruja Backup · migração 020: remetentes centralizados (SMTP e bot do Telegram, na configuração cifrada "notify.mail" e
-- "notify.telegram") e 2FA por e-mail.
-- users.email: endereço do usuário (locais informam em Minha conta; os do AD vêm do atributo mail).
-- users.mfa_method: com o 2FA ativo (totp_enabled=1), qual método vale: totp (aplicativo) ou email (código por e-mail).
ALTER TABLE users
  ADD COLUMN email VARCHAR(254) NOT NULL DEFAULT '',
  ADD COLUMN mfa_method VARCHAR(8) NOT NULL DEFAULT 'totp';

-- código de uso único enviado por e-mail (login, ativação ou desativação do 2FA); só o hash fica guardado
CREATE TABLE mfa_email_codes (
  user_id BIGINT NOT NULL,
  purpose VARCHAR(8) NOT NULL,       -- login | enable | disable
  code_hash CHAR(64) NOT NULL,
  email VARCHAR(254) NOT NULL,       -- para onde foi (na ativação, o endereço que está sendo confirmado)
  attempts INT NOT NULL DEFAULT 0,
  sent_at DATETIME NOT NULL,
  expires_at DATETIME NOT NULL,
  PRIMARY KEY (user_id, purpose),
  CONSTRAINT fk_mfa_code_user FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
) ENGINE=InnoDB;
