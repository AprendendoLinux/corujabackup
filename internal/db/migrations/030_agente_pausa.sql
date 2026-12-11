-- Coruja Backup · migração 030: aviso de offline por agente e pausa do servidor (0.0.70).
-- offline_alert = 0: o servidor é desligado de propósito, sem rotina (backups manuais): ficar offline não gera aviso.
-- paused_at: servidor em manutenção (ex.: com defeito). Os jobs dele saem da agenda (sem backups automáticos nem
-- "perdidos") e o offline não avisa; "Executar agora" continua funcionando. resumed_at: quando voltou da pausa (os
-- horários anteriores não são cobrados como perdidos).
ALTER TABLE agents
  ADD COLUMN offline_alert TINYINT(1) NOT NULL DEFAULT 1,
  ADD COLUMN paused_at DATETIME(3) NULL,
  ADD COLUMN paused_by VARCHAR(255) NOT NULL DEFAULT '',
  ADD COLUMN resumed_at DATETIME(3) NULL;
