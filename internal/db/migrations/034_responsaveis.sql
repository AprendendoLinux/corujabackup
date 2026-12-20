-- Coruja Backup · migração 034: responsáveis e avisos por job (0.0.85).
-- job_recipients: quem recebe o aviso de cada execução de um job e em quais eventos (failed, warning, ok).
-- router_notify: os responsáveis por um roteador MikroTik com backup individual (job MikroTik sem job principal).
-- agent_notify passa a ser a lista de responsáveis por um agente (offline, "voltou" e o agente nos resumos); a coluna
-- events dela deixa de ser usada. job_notify guarda os anexos do aviso do job (e o espelho do formato antigo).
-- A conversão do que a estratégia fazia (a cada job, offline e o escopo dos resumos) roda em Go, na subida do Server.
CREATE TABLE job_recipients (
  job_id BIGINT NOT NULL,
  channel_id BIGINT NOT NULL,
  events VARCHAR(60) NOT NULL,
  PRIMARY KEY (job_id, channel_id),
  KEY idx_job_recipients_channel (channel_id),
  CONSTRAINT fk_job_recipients_job FOREIGN KEY (job_id) REFERENCES jobs (id) ON DELETE CASCADE,
  CONSTRAINT fk_job_recipients_channel FOREIGN KEY (channel_id) REFERENCES notification_channels (id) ON DELETE CASCADE
) ENGINE=InnoDB;

CREATE TABLE router_notify (
  job_id BIGINT NOT NULL,
  channel_id BIGINT NOT NULL,
  PRIMARY KEY (job_id, channel_id),
  KEY idx_router_notify_channel (channel_id),
  CONSTRAINT fk_router_notify_job FOREIGN KEY (job_id) REFERENCES jobs (id) ON DELETE CASCADE,
  CONSTRAINT fk_router_notify_channel FOREIGN KEY (channel_id) REFERENCES notification_channels (id) ON DELETE CASCADE
) ENGINE=InnoDB;

ALTER TABLE job_notify
  ADD COLUMN attach_pdf TINYINT(1) NOT NULL DEFAULT 1,
  ADD COLUMN attach_logs TINYINT(1) NOT NULL DEFAULT 1;
