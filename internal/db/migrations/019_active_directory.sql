-- Coruja Backup · migração 019: login pelo Active Directory.
-- Usuários do AD são criados no primeiro login (source='ad'), presos ao objectGUID (não muda se o usuário trocar de OU
-- ou de nome); o perfil vem das permissões abaixo, recalculado a cada login. A conexão (com a senha da conta de consulta
-- cifrada) fica na configuração "ad.config".
ALTER TABLE users
  ADD COLUMN source VARCHAR(8) NOT NULL DEFAULT 'local',
  ADD COLUMN ad_guid CHAR(36) NULL,
  ADD UNIQUE KEY uq_users_ad_guid (ad_guid);

CREATE TABLE ad_role_mappings (
  id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
  object_guid CHAR(36) NOT NULL,
  kind VARCHAR(8) NOT NULL,          -- group | user
  name VARCHAR(255) NOT NULL,
  dn VARCHAR(1024) NOT NULL,
  role VARCHAR(12) NOT NULL,         -- admin | operator | viewer
  created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  UNIQUE KEY uq_ad_mapping (object_guid)
) ENGINE=InnoDB;
