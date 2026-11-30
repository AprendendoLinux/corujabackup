-- Coruja Backup · migração 016: storage de rede = equipamento (0.0.39).
-- O storage guarda só o equipamento (tipo, endereço, porta); as credenciais viram ACESSOS (vários por equipamento, cada
-- um com as permissões do seu usuário) e o compartilhamento SMB / exportação NFS e a pasta base vão para o job.
-- A conversão dos storages existentes (config cifrada) é feita pelo Server ao iniciar: dest_layout marca os convertidos.
CREATE TABLE dest_accesses (
  id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
  cloud_account_id BIGINT NOT NULL,
  label VARCHAR(100) NOT NULL,
  config MEDIUMTEXT NOT NULL,
  summary VARCHAR(255) NOT NULL DEFAULT '',
  created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
  UNIQUE KEY uq_access_label (cloud_account_id, label),
  CONSTRAINT fk_access_cloud FOREIGN KEY (cloud_account_id) REFERENCES cloud_accounts (id) ON DELETE CASCADE
) ENGINE=InnoDB;
ALTER TABLE cloud_accounts
  ADD COLUMN dest_layout TINYINT NOT NULL DEFAULT 0;
ALTER TABLE jobs
  ADD COLUMN dest_access_id BIGINT NULL,
  ADD COLUMN dest_share VARCHAR(1024) NOT NULL DEFAULT '',
  ADD COLUMN dest_base VARCHAR(1024) NOT NULL DEFAULT '',
  ADD CONSTRAINT fk_jobs_access FOREIGN KEY (dest_access_id) REFERENCES dest_accesses (id) ON DELETE RESTRICT;
