-- Coruja Backup · migração 025: storage por etapa e cópias por etapa (0.0.58).
-- Num job com várias etapas, cada etapa pode ter o próprio storage (own_storage = 1) em vez de herdar o do principal, e
-- cada cópia em outro storage pode valer só para algumas etapas (steps: ids das etapas, em JSON; vazio = todas).
ALTER TABLE jobs ADD COLUMN own_storage TINYINT(1) NOT NULL DEFAULT 0;
ALTER TABLE job_copies ADD COLUMN steps VARCHAR(1000) NOT NULL DEFAULT '';
