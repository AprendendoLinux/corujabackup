-- Coruja Backup · migração 017: em que storage ficou cada execução (nome do storage e, no SMB/NFS, o compartilhamento).
-- É uma foto do momento em que a execução terminou: trocar o storage do job depois não muda o histórico.
ALTER TABLE runs ADD COLUMN dest_name VARCHAR(255) NOT NULL DEFAULT '';
-- execuções anteriores: o melhor palpite é o storage que o job usa hoje
UPDATE runs r JOIN jobs j ON j.id = r.job_id JOIN cloud_accounts c ON c.id = j.cloud_account_id
  SET r.dest_name = LEFT(CONCAT(c.name, IF(j.dest_share <> '', CONCAT(' › ', j.dest_share), '')), 255)
  WHERE r.cloud_status <> 'none' AND r.dest_name = '';
