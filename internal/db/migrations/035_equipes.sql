-- 0.0.87: equipes. Uma equipe agrupa agentes e storages, sem nada compartilhado: cada agente e cada storage ficam em no
-- máximo uma equipe (os jobs seguem o agente). O usuário com all_teams = 1 (o padrão, como até a 0.0.86) enxerga tudo; com 0, só as equipes de user_teams.
-- O administrador sempre enxerga tudo.
CREATE TABLE teams (
  id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
  name VARCHAR(100) NOT NULL,
  created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
  UNIQUE KEY uq_team_name (name)
) ENGINE=InnoDB;

CREATE TABLE team_storages (
  team_id BIGINT NOT NULL,
  cloud_account_id BIGINT NOT NULL,
  PRIMARY KEY (cloud_account_id), -- um storage fica em uma equipe só
  KEY ix_tstor_team (team_id),
  CONSTRAINT fk_tstor_team FOREIGN KEY (team_id) REFERENCES teams (id) ON DELETE CASCADE,
  CONSTRAINT fk_tstor_cloud FOREIGN KEY (cloud_account_id) REFERENCES cloud_accounts (id) ON DELETE CASCADE
) ENGINE=InnoDB;

CREATE TABLE user_teams (
  user_id BIGINT NOT NULL,
  team_id BIGINT NOT NULL,
  PRIMARY KEY (user_id, team_id),
  CONSTRAINT fk_uteam_user FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE,
  CONSTRAINT fk_uteam_team FOREIGN KEY (team_id) REFERENCES teams (id) ON DELETE CASCADE
) ENGINE=InnoDB;

ALTER TABLE agents ADD COLUMN team_id BIGINT NULL,
  ADD CONSTRAINT fk_agent_team FOREIGN KEY (team_id) REFERENCES teams (id) ON DELETE SET NULL;

ALTER TABLE enrollment_tokens ADD COLUMN team_id BIGINT NULL,
  ADD CONSTRAINT fk_enroll_team FOREIGN KEY (team_id) REFERENCES teams (id) ON DELETE SET NULL;

ALTER TABLE users ADD COLUMN all_teams TINYINT(1) NOT NULL DEFAULT 1;
