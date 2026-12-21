-- Coruja Backup · migração 038: notificações por equipe (0.0.90).
-- Destinatários, remetentes e resumos passam a ter equipe: team_id 0 = do sistema (do administrador, como tudo era até
-- aqui); > 0 = da equipe, que só ela (e o administrador) vê. Os nomes ficam únicos dentro de cada equipe. Sem chave
-- estrangeira para teams: ao excluir uma equipe, o Server apaga os itens dela (em Go). O remetente padrão passa a ser
-- um por equipe e tipo; o do sistema (team_id 0) é o das equipes sem padrão próprio e o das mensagens do sistema.
ALTER TABLE notification_channels
  ADD COLUMN team_id BIGINT NOT NULL DEFAULT 0,
  DROP INDEX uq_channel_name,
  ADD UNIQUE KEY uq_channel_team_name (team_id, name);

ALTER TABLE notify_senders
  ADD COLUMN team_id BIGINT NOT NULL DEFAULT 0,
  DROP INDEX uq_senders_name,
  ADD UNIQUE KEY uq_senders_team_name (team_id, kind, name);

ALTER TABLE notification_rules
  ADD COLUMN team_id BIGINT NOT NULL DEFAULT 0,
  DROP INDEX uq_rule_name,
  ADD UNIQUE KEY uq_rule_team_name (team_id, name);
