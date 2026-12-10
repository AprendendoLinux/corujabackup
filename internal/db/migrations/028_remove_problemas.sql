-- 0.0.63: a área de Problemas (027) foi retirada do sistema: sai a tabela e a marcação nas execuções.
ALTER TABLE runs DROP INDEX idx_runs_problem_checked, DROP COLUMN problem_checked;
DROP TABLE IF EXISTS problems;
