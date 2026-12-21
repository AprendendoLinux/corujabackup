-- 0.0.88: equipes pelos grupos. Cada permissão do AD e do login federado diz, além do perfil, o que a pessoa enxerga:
-- todas as equipes (all_teams = 1, o padrão, como até a 0.0.87) ou só as equipes escolhidas (all_teams = 0 + as
-- linhas de ad_mapping_teams / fed_mapping_teams). A cada login, as equipes do usuário passam a ser a soma das
-- permissões que casaram, como o perfil.
ALTER TABLE ad_role_mappings ADD COLUMN all_teams TINYINT(1) NOT NULL DEFAULT 1;
ALTER TABLE fed_role_mappings ADD COLUMN all_teams TINYINT(1) NOT NULL DEFAULT 1;

CREATE TABLE ad_mapping_teams (
  mapping_id BIGINT NOT NULL,
  team_id BIGINT NOT NULL,
  PRIMARY KEY (mapping_id, team_id),
  CONSTRAINT fk_admt_map FOREIGN KEY (mapping_id) REFERENCES ad_role_mappings (id) ON DELETE CASCADE,
  CONSTRAINT fk_admt_team FOREIGN KEY (team_id) REFERENCES teams (id) ON DELETE CASCADE
) ENGINE=InnoDB;

CREATE TABLE fed_mapping_teams (
  mapping_id BIGINT NOT NULL,
  team_id BIGINT NOT NULL,
  PRIMARY KEY (mapping_id, team_id),
  CONSTRAINT fk_fedmt_map FOREIGN KEY (mapping_id) REFERENCES fed_role_mappings (id) ON DELETE CASCADE,
  CONSTRAINT fk_fedmt_team FOREIGN KEY (team_id) REFERENCES teams (id) ON DELETE CASCADE
) ENGINE=InnoDB;
