-- Coruja Backup · migração 015: jobs com várias etapas (arquivos, bancos e MikroTik no mesmo job).
-- Cada etapa é um job "filho" (parent_id = job principal), com o próprio arquivo de backup, cadeia, catálogo e restauração;
-- só o principal tem agenda. As execuções das etapas apontam para a execução do principal (group_uid).
ALTER TABLE jobs
  ADD COLUMN parent_id BIGINT NULL,
  ADD COLUMN step_label VARCHAR(60) NOT NULL DEFAULT '',
  ADD COLUMN step_pos INT NOT NULL DEFAULT 0,
  ADD CONSTRAINT fk_jobs_parent FOREIGN KEY (parent_id) REFERENCES jobs (id) ON DELETE CASCADE;
ALTER TABLE runs
  ADD COLUMN group_uid CHAR(36) NULL,
  ADD KEY ix_runs_group (group_uid);
