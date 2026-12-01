-- Coruja Backup · migração 021: estratégia de notificação.
-- Regras "gerenciadas" (managed = job | summary | offline) são a estratégia global montada na tela Notificações ›
-- Estratégia: a cada job, resumo consolidado e agente offline. As regras antigas (managed = '') continuam valendo.
ALTER TABLE notification_rules ADD COLUMN managed VARCHAR(10) NOT NULL DEFAULT '';

-- Ajuste de um job: usar o padrão (sem linha), personalizar (mode=custom: eventos e listas próprios) ou não notificar (off).
CREATE TABLE job_notify (
  job_id BIGINT NOT NULL PRIMARY KEY,
  mode VARCHAR(8) NOT NULL,
  events VARCHAR(60) NOT NULL DEFAULT '',
  channel_ids TEXT NOT NULL,
  CONSTRAINT fk_job_notify_job FOREIGN KEY (job_id) REFERENCES jobs (id) ON DELETE CASCADE
) ENGINE=InnoDB;
