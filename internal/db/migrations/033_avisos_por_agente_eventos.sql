-- Coruja Backup · migração 033: o que cada destinatário de um agente recebe (0.0.84).
-- events: lista separada por vírgulas de offline, failed, warning e ok. Vazio = segue a estratégia (o comportamento até a
-- 0.0.83: os eventos do aviso a cada job, ou os do ajuste do job, e o aviso de offline).
ALTER TABLE agent_notify ADD COLUMN events VARCHAR(100) NOT NULL DEFAULT '';
