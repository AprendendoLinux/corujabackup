-- Coruja Backup · migração 024: destinatários por agente.
-- As listas de destinatários de um agente recebem, além das da estratégia (ou do job), os avisos a cada job dos jobs
-- desse agente e o aviso de agente offline dele. Excluir o agente ou a lista apaga a ligação.
CREATE TABLE agent_notify (
  agent_id BIGINT NOT NULL,
  channel_id BIGINT NOT NULL,
  PRIMARY KEY (agent_id, channel_id),
  KEY idx_agent_notify_channel (channel_id),
  CONSTRAINT fk_agent_notify_agent FOREIGN KEY (agent_id) REFERENCES agents (id) ON DELETE CASCADE,
  CONSTRAINT fk_agent_notify_channel FOREIGN KEY (channel_id) REFERENCES notification_channels (id) ON DELETE CASCADE
) ENGINE=InnoDB;
