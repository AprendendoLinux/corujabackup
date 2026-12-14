-- Coruja Backup · migração 031: execução pulada (0.0.77).
-- 'skipped': o agente não rodou a execução agendada porque a anterior do mesmo job ainda estava em andamento (ou a fila de
-- backups estava cheia). Não é falha: não gera alerta nem entra nas contas de sucesso. As execuções antigas que os
-- agentes relataram como falha com o motivo "pulado: …" passam a ser puladas.
ALTER TABLE runs MODIFY status ENUM('queued','running','ok','warning','failed','canceled','missed','skipped') NOT NULL DEFAULT 'queued';
UPDATE runs SET status='skipped' WHERE status='failed' AND error LIKE 'pulado:%';
