-- Coruja Backup · migração 022: login federado por OpenID Connect (AD FS, Microsoft Entra ID, Google, Keycloak...).
-- Cada provedor ganha um botão na tela de login. Os usuários são criados no primeiro login (source='oidc'), presos ao
-- identificador do usuário no provedor (sub), que não muda se a pessoa trocar de nome ou de e-mail. O perfil vem das
-- permissões do provedor (grupo, usuário ou domínio do e-mail), recalculado a cada login. A configuração fica em JSON,
-- com o segredo do cliente cifrado.
CREATE TABLE fed_providers (
  id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
  name VARCHAR(60) NOT NULL,
  kind VARCHAR(12) NOT NULL,         -- adfs | entra | google | keycloak | generic
  enabled BOOLEAN NOT NULL DEFAULT FALSE,
  config MEDIUMTEXT NOT NULL,
  created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP
) ENGINE=InnoDB;

CREATE TABLE fed_role_mappings (
  id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
  provider_id BIGINT NOT NULL,
  kind VARCHAR(8) NOT NULL,          -- group | user | domain
  value VARCHAR(255) NOT NULL,
  role VARCHAR(12) NOT NULL,         -- admin | operator | viewer
  created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
  UNIQUE KEY uq_fed_mapping (provider_id, kind, value),
  CONSTRAINT fk_fed_mapping_provider FOREIGN KEY (provider_id) REFERENCES fed_providers(id) ON DELETE CASCADE
) ENGINE=InnoDB;

ALTER TABLE users
  ADD COLUMN fed_provider_id BIGINT NULL,
  ADD COLUMN fed_subject VARCHAR(255) NULL,
  ADD UNIQUE KEY uq_users_fed (fed_provider_id, fed_subject);
