-- Coruja Backup · migração 026: andamento detalhado das execuções (0.0.60).
-- progress guarda, em JSON, o que o agente está fazendo agora: quanto já foi, o total, a unidade, o detalhe (ex.: o banco
-- em exportação), a velocidade, a estimativa e, num job com várias etapas, a etapa em andamento. Limpo no término.
ALTER TABLE runs ADD COLUMN progress VARCHAR(1000) NOT NULL DEFAULT '';
