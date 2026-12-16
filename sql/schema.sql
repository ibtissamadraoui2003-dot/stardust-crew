-- =====================================================================
-- Stardust Crew — schéma MySQL (référence)
--
-- Le serveur crée AUTOMATIQUEMENT la base et ces tables au démarrage
-- (internal/dao/mysql.go) : ce fichier sert à lire le schéma ou à le créer
-- à la main :  mysql -u root -p < sql/schema.sql
--
--   players         un compte par astronaute + statistiques cumulées
--   game_sessions   une ligne par session (1 à 4 joueurs) et son état
--   session_scores  le score de chaque joueur dans chaque session
--   v_ranking       vue du classement (fonction de fenêtrage RANK())
-- =====================================================================

CREATE DATABASE IF NOT EXISTS stardust CHARACTER SET utf8mb4;
USE stardust;

CREATE TABLE IF NOT EXISTS players (
  id             BIGINT       NOT NULL AUTO_INCREMENT,
  username       VARCHAR(16)  NOT NULL,
  password_hash  VARCHAR(160) NOT NULL,
  is_bot         BOOLEAN      NOT NULL DEFAULT FALSE,
  created_at     DATETIME(3)  NOT NULL,
  last_login     DATETIME(3)  NULL,
  games_played   INT          NOT NULL DEFAULT 0,
  wins           INT          NOT NULL DEFAULT 0,
  missions_won   INT          NOT NULL DEFAULT 0,
  total_score    BIGINT       NOT NULL DEFAULT 0,
  best_score     INT          NOT NULL DEFAULT 0,
  total_dust     INT          NOT NULL DEFAULT 0,
  total_crystals INT          NOT NULL DEFAULT 0,
  PRIMARY KEY (id),
  UNIQUE KEY uq_players_username (username),
  KEY idx_players_best (best_score),
  KEY idx_players_total (total_score)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS game_sessions (
  id           CHAR(36)     NOT NULL,
  code         CHAR(4)      NOT NULL,
  name         VARCHAR(24)  NOT NULL,
  host_id      BIGINT       NOT NULL,
  max_players  TINYINT      NOT NULL,
  status       ENUM('waiting','playing','finished','aborted') NOT NULL DEFAULT 'waiting',
  nb_players   TINYINT      NOT NULL DEFAULT 0,
  created_at   DATETIME(3)  NOT NULL,
  started_at   DATETIME(3)  NULL,
  ended_at     DATETIME(3)  NULL,
  duration_s   DECIMAL(6,1) NULL,
  team_score   INT          NULL,
  mission_goal INT          NULL,
  mission_ok   BOOLEAN      NULL,
  end_reason   VARCHAR(16)  NULL,
  winner_id    BIGINT       NULL,
  PRIMARY KEY (id),
  KEY idx_sessions_status (status),
  KEY idx_sessions_created (created_at),
  CONSTRAINT fk_sessions_host   FOREIGN KEY (host_id)   REFERENCES players (id),
  CONSTRAINT fk_sessions_winner FOREIGN KEY (winner_id) REFERENCES players (id),
  CONSTRAINT chk_sessions_max   CHECK (max_players BETWEEN 1 AND 4)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS session_scores (
  session_id  CHAR(36)     NOT NULL,
  player_id   BIGINT       NOT NULL,
  slot        TINYINT      NOT NULL,
  transport   ENUM('tcp','ws') NOT NULL,
  score       INT          NOT NULL,
  place       TINYINT      NOT NULL,
  won         BOOLEAN      NOT NULL DEFAULT FALSE,
  left_early  BOOLEAN      NOT NULL DEFAULT FALSE,
  dust        INT          NOT NULL DEFAULT 0,
  crystals    INT          NOT NULL DEFAULT 0,
  comets      INT          NOT NULL DEFAULT 0,
  deposits    INT          NOT NULL DEFAULT 0,
  hits        INT          NOT NULL DEFAULT 0,
  avg_rtt_ms  DECIMAL(8,2) NULL,
  PRIMARY KEY (session_id, player_id),
  KEY idx_scores_player (player_id),
  KEY idx_scores_score (score),
  CONSTRAINT fk_scores_session FOREIGN KEY (session_id) REFERENCES game_sessions (id) ON DELETE CASCADE,
  CONSTRAINT fk_scores_player  FOREIGN KEY (player_id)  REFERENCES players (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE OR REPLACE VIEW v_ranking AS
  SELECT RANK() OVER (ORDER BY best_score DESC) AS rang,
         username, best_score, total_score, games_played, wins, missions_won,
         ROUND(total_score / games_played) AS avg_score
  FROM players
  WHERE games_played > 0;
