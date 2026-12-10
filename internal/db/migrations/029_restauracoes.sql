-- Coruja Backup · migração 029: restaurações com registro próprio (0.0.65).
-- Cada restauração (arquivos, bancos, dumps, extração no agente, MikroTik no equipamento e downloads) tem quem pediu, o
-- backup usado, onde foi feita, o andamento, o resultado e o log; até a 0.0.64, as linhas iam para o log do backup.
-- run_id e job_id ficam nulos se o backup ou o job forem apagados: o registro continua, com os nomes guardados.
CREATE TABLE restores (
  id BIGINT AUTO_INCREMENT PRIMARY KEY,
  uid CHAR(36) NOT NULL,
  kind VARCHAR(20) NOT NULL,
  run_id BIGINT NULL,
  job_id BIGINT NULL,
  job_name VARCHAR(255) NOT NULL DEFAULT '',
  job_kind VARCHAR(12) NOT NULL DEFAULT '',
  backup_name VARCHAR(255) NOT NULL DEFAULT '',
  backup_at DATETIME(3) NULL,
  source_agent_id BIGINT NOT NULL DEFAULT 0,
  source_agent_name VARCHAR(100) NOT NULL DEFAULT '',
  agent_id BIGINT NOT NULL DEFAULT 0,
  agent_name VARCHAR(100) NOT NULL DEFAULT '',
  user_id BIGINT NOT NULL DEFAULT 0,
  username VARCHAR(100) NOT NULL DEFAULT '',
  what VARCHAR(1000) NOT NULL DEFAULT '',
  destination VARCHAR(1000) NOT NULL DEFAULT '',
  status ENUM('queued','running','ok','failed','canceled') NOT NULL DEFAULT 'queued',
  phase VARCHAR(20) NOT NULL DEFAULT '',
  progress_pct INT NOT NULL DEFAULT 0,
  progress VARCHAR(1000) NOT NULL DEFAULT '',
  bytes BIGINT NOT NULL DEFAULT 0,
  items BIGINT NOT NULL DEFAULT 0,
  error TEXT NULL,
  cancel_requested_at DATETIME(3) NULL,
  started_at DATETIME(3) NULL,
  finished_at DATETIME(3) NULL,
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  UNIQUE KEY uq_restores_uid (uid),
  KEY idx_restores_created (created_at),
  KEY idx_restores_job (job_id, created_at),
  KEY idx_restores_run (run_id),
  KEY idx_restores_agent (agent_id, status),
  CONSTRAINT fk_restores_run FOREIGN KEY (run_id) REFERENCES runs (id) ON DELETE SET NULL,
  CONSTRAINT fk_restores_job FOREIGN KEY (job_id) REFERENCES jobs (id) ON DELETE SET NULL
) ENGINE=InnoDB;

CREATE TABLE restore_logs (
  restore_id BIGINT NOT NULL,
  seq INT NOT NULL,
  at DATETIME(3) NOT NULL,
  level VARCHAR(8) NOT NULL DEFAULT 'info',
  text VARCHAR(1000) NOT NULL,
  PRIMARY KEY (restore_id, seq),
  CONSTRAINT fk_restore_logs FOREIGN KEY (restore_id) REFERENCES restores (id) ON DELETE CASCADE
) ENGINE=InnoDB;
