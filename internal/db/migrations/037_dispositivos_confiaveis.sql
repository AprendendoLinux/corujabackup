-- 0.0.89: dispositivos confiáveis do 2FA. Quem marca "Confiar neste dispositivo por 30 dias" ao digitar o código não
-- precisa do segundo fator nesse navegador até expirar; o cookie leva o token e aqui fica só o hash (SHA-256).
CREATE TABLE trusted_devices (
  id CHAR(64) NOT NULL PRIMARY KEY,
  user_id BIGINT NOT NULL,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  expires_at DATETIME NOT NULL,
  last_used_at DATETIME NULL,
  ip VARCHAR(64) NOT NULL DEFAULT '',
  user_agent VARCHAR(255) NOT NULL DEFAULT '',
  KEY ix_tdev_user (user_id),
  CONSTRAINT fk_tdev_user FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
);
