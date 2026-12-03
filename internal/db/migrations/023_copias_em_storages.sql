-- Coruja Backup · migração 023: vários storages por job (0.0.47).
-- Além do storage principal (colunas cloud_* e dest_* de jobs), o job pode mandar o mesmo arquivo a outros storages:
-- cada cópia tem o storage, o acesso e o local (rede), a pasta e a retenção dela. Jobs com várias etapas guardam as
-- cópias no principal, e as etapas as herdam. O resultado de cada cópia, em cada execução, fica em run_copies.
CREATE TABLE job_copies (
  id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
  job_id BIGINT NOT NULL,
  pos INT NOT NULL DEFAULT 0,
  cloud_account_id BIGINT NOT NULL,
  cloud_folder VARCHAR(500) NOT NULL DEFAULT '',
  cloud_keep INT NOT NULL DEFAULT 0,
  cloud_keep_days INT NOT NULL DEFAULT 0,
  dest_access_id BIGINT NULL,
  dest_share VARCHAR(1024) NOT NULL DEFAULT '',
  dest_base VARCHAR(1024) NOT NULL DEFAULT '',
  created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
  KEY idx_copies_job (job_id, pos),
  CONSTRAINT fk_copies_job FOREIGN KEY (job_id) REFERENCES jobs (id) ON DELETE CASCADE,
  CONSTRAINT fk_copies_cloud FOREIGN KEY (cloud_account_id) REFERENCES cloud_accounts (id) ON DELETE RESTRICT,
  CONSTRAINT fk_copies_access FOREIGN KEY (dest_access_id) REFERENCES dest_accesses (id) ON DELETE RESTRICT
) ENGINE=InnoDB;

CREATE TABLE run_copies (
  run_id BIGINT NOT NULL,
  copy_id BIGINT NOT NULL,
  cloud_account_id BIGINT NOT NULL DEFAULT 0,
  label VARCHAR(200) NOT NULL DEFAULT '',
  status VARCHAR(10) NOT NULL DEFAULT '',
  path VARCHAR(1024) NOT NULL DEFAULT '',
  hash VARCHAR(255) NOT NULL DEFAULT '',
  verified_by VARCHAR(40) NOT NULL DEFAULT '',
  error TEXT NULL,
  PRIMARY KEY (run_id, copy_id),
  CONSTRAINT fk_run_copies_run FOREIGN KEY (run_id) REFERENCES runs (id) ON DELETE CASCADE
) ENGINE=InnoDB;
