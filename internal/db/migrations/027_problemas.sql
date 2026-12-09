-- Coruja Backup · migração 027: área de Problemas (0.0.61).
-- Um problema é aberto sozinho quando um job falha, termina com aviso ou perde o horário (um problema aberto por job),
-- ou quando um agente fica fora do ar; é resolvido sozinho quando o job volta a dar certo ou o agente volta. Guarda o
-- que mudou no meio do caminho (versão do agente e do Server, job alterado) e uma nota opcional da equipe.
CREATE TABLE problems (
  id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
  kind VARCHAR(10) NOT NULL,                    -- job | agent
  job_id BIGINT NULL,
  agent_id BIGINT NULL,
  job_name VARCHAR(255) NOT NULL DEFAULT '',    -- nomes da época: o problema continua legível se o job/agente for excluído
  agent_name VARCHAR(100) NOT NULL DEFAULT '',
  severity VARCHAR(10) NOT NULL DEFAULT 'failed', -- failed | warning | missed | offline (a pior vista enquanto aberto)
  status VARCHAR(10) NOT NULL DEFAULT 'open',   -- open | resolved
  first_seen_at TIMESTAMP NOT NULL,
  last_seen_at TIMESTAMP NOT NULL,
  occurrences INT NOT NULL DEFAULT 1,
  first_run_id BIGINT NULL,
  last_run_id BIGINT NULL,
  first_error TEXT NULL,
  last_error TEXT NULL,
  agent_version_open VARCHAR(40) NOT NULL DEFAULT '',
  server_version_open VARCHAR(40) NOT NULL DEFAULT '',
  resolved_at TIMESTAMP NULL,
  resolved_how VARCHAR(20) NOT NULL DEFAULT '', -- run_ok | agent_back | job_deleted | agent_deleted | manual
  resolved_run_id BIGINT NULL,
  agent_version_resolved VARCHAR(40) NOT NULL DEFAULT '',
  server_version_resolved VARCHAR(40) NOT NULL DEFAULT '',
  job_changed_at TIMESTAMP NULL,                -- o job foi alterado enquanto o problema estava aberto
  note TEXT NULL,
  note_by VARCHAR(100) NOT NULL DEFAULT '',
  note_at TIMESTAMP NULL,
  KEY idx_problems_status (status, last_seen_at),
  KEY idx_problems_job (job_id, status),
  KEY idx_problems_agent (agent_id, kind, status),
  CONSTRAINT fk_problems_job FOREIGN KEY (job_id) REFERENCES jobs (id) ON DELETE SET NULL,
  CONSTRAINT fk_problems_agent FOREIGN KEY (agent_id) REFERENCES agents (id) ON DELETE SET NULL,
  CONSTRAINT fk_problems_first_run FOREIGN KEY (first_run_id) REFERENCES runs (id) ON DELETE SET NULL,
  CONSTRAINT fk_problems_last_run FOREIGN KEY (last_run_id) REFERENCES runs (id) ON DELETE SET NULL,
  CONSTRAINT fk_problems_resolved_run FOREIGN KEY (resolved_run_id) REFERENCES runs (id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- execuções já analisadas pelo rastreador; as dos últimos 30 dias entram na análise (o histórico recente já aparece)
ALTER TABLE runs ADD COLUMN problem_checked TINYINT(1) NOT NULL DEFAULT 0;
UPDATE runs SET problem_checked = 1 WHERE COALESCE(finished_at, scheduled_for, created_at) < NOW() - INTERVAL 30 DAY;
CREATE INDEX idx_runs_problem_checked ON runs (problem_checked, status);
