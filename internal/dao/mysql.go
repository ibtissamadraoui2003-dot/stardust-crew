package dao

// Implémentation MySQL : comptes, sessions, scores et classement.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"

	"stardust/internal/models"
)

// DefaultMySQLDB est le nom de la base utilisé si le DSN n'en précise pas.
const DefaultMySQLDB = "stardust"

// MySQL implémente PlayerDAO, SessionDAO et ScoreDAO.
type MySQL struct {
	db     *sql.DB
	dbName string
}

// schema : tables créées automatiquement au démarrage (voir aussi sql/schema.sql).
var schema = []string{
	`CREATE TABLE IF NOT EXISTS players (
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
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,

	`CREATE TABLE IF NOT EXISTS game_sessions (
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
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,

	`CREATE TABLE IF NOT EXISTS session_scores (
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
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,

	// Vue de classement : RANK() est une fonction de fenêtrage (MySQL 8+).
	`CREATE OR REPLACE VIEW v_ranking AS
		SELECT RANK() OVER (ORDER BY best_score DESC) AS rang,
		       username, best_score, total_score, games_played, wins, missions_won,
		       ROUND(total_score / games_played) AS avg_score
		FROM players
		WHERE games_played > 0`,
}

var identRe = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

// OpenMySQL se connecte à MySQL, crée la base et les tables si nécessaire.
// Exemple de DSN : root:motdepasse@tcp(127.0.0.1:3306)/stardust
func OpenMySQL(ctx context.Context, dsn string) (*MySQL, error) {
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		return nil, fmt.Errorf("DSN MySQL invalide (%v) ; format attendu : utilisateur:motdepasse@tcp(127.0.0.1:3306)/stardust", err)
	}
	if cfg.DBName == "" {
		cfg.DBName = DefaultMySQLDB
	}
	if !identRe.MatchString(cfg.DBName) {
		return nil, fmt.Errorf("nom de base MySQL invalide : %q", cfg.DBName)
	}
	cfg.ParseTime = true       // DATETIME → time.Time
	cfg.Loc = time.UTC         // toutes les dates sont stockées en UTC
	cfg.ClientFoundRows = true // UPDATE renvoie les lignes trouvées (pas seulement modifiées)
	if cfg.Timeout == 0 {
		cfg.Timeout = 5 * time.Second
	}

	// 1) Connexion SANS base, pour la créer si elle n'existe pas encore.
	admin := cfg.Clone()
	admin.DBName = ""
	createErr := withDB(admin, func(db *sql.DB) error {
		_, err := db.ExecContext(ctx, "CREATE DATABASE IF NOT EXISTS `"+cfg.DBName+"` CHARACTER SET utf8mb4")
		return err
	})

	// 2) Connexion à la base elle-même.
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return nil, err
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(16)
	db.SetMaxIdleConns(8)
	db.SetConnMaxLifetime(5 * time.Minute)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		if createErr != nil {
			err = createErr // l'erreur de la 1re connexion est souvent la plus parlante
		}
		return nil, err
	}

	m := &MySQL{db: db, dbName: cfg.DBName}
	for _, stmt := range schema {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			db.Close()
			return nil, fmt.Errorf("création du schéma MySQL : %w", err)
		}
	}
	return m, nil
}

// withDB ouvre une connexion temporaire.
func withDB(cfg *mysql.Config, fn func(*sql.DB) error) error {
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return err
	}
	db := sql.OpenDB(connector)
	defer db.Close()
	return fn(db)
}

// Close ferme le pool de connexions.
func (m *MySQL) Close() error { return m.db.Close() }

// DBName renvoie le nom de la base utilisée.
func (m *MySQL) DBName() string { return m.dbName }

func isDuplicate(err error) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && me.Number == 1062 // ER_DUP_ENTRY
}

// ---- PlayerDAO ---------------------------------------------------------------

const playerCols = `id, username, password_hash, is_bot, created_at, last_login,
	games_played, wins, missions_won, total_score, best_score, total_dust, total_crystals`

func scanPlayer(row interface{ Scan(...any) error }) (*models.Player, error) {
	var p models.Player
	var last sql.NullTime
	err := row.Scan(&p.ID, &p.Name, &p.PasswordHash, &p.IsBot, &p.CreatedAt, &last,
		&p.Stats.GamesPlayed, &p.Stats.Wins, &p.Stats.MissionsWon, &p.Stats.TotalScore,
		&p.Stats.BestScore, &p.Stats.TotalDust, &p.Stats.TotalCrystals)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if last.Valid {
		p.LastLogin = last.Time
	}
	return &p, nil
}

// CreatePlayer insère un nouveau compte. Le pseudo est unique (la collation
// par défaut de MySQL ignore la casse : « Nova » et « nova » sont le même pseudo).
func (m *MySQL) CreatePlayer(ctx context.Context, name, passwordHash string, isBot bool) (*models.Player, error) {
	now := time.Now().UTC()
	res, err := m.db.ExecContext(ctx,
		`INSERT INTO players (username, password_hash, is_bot, created_at, last_login) VALUES (?, ?, ?, ?, ?)`,
		name, passwordHash, isBot, now, now)
	if err != nil {
		if isDuplicate(err) {
			return nil, ErrDuplicate
		}
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return &models.Player{ID: id, Name: name, PasswordHash: passwordHash, IsBot: isBot, CreatedAt: now, LastLogin: now}, nil
}

// FindPlayerByName cherche un compte par pseudo.
func (m *MySQL) FindPlayerByName(ctx context.Context, name string) (*models.Player, error) {
	return scanPlayer(m.db.QueryRowContext(ctx, `SELECT `+playerCols+` FROM players WHERE username = ?`, name))
}

// GetPlayer cherche un compte par identifiant.
func (m *MySQL) GetPlayer(ctx context.Context, id int64) (*models.Player, error) {
	return scanPlayer(m.db.QueryRowContext(ctx, `SELECT `+playerCols+` FROM players WHERE id = ?`, id))
}

// TouchLogin met à jour la date de dernière connexion.
func (m *MySQL) TouchLogin(ctx context.Context, id int64, at time.Time) error {
	_, err := m.db.ExecContext(ctx, `UPDATE players SET last_login = ? WHERE id = ?`, at.UTC(), id)
	return err
}

// ---- SessionDAO --------------------------------------------------------------

// CreateSession insère une session en attente de joueurs.
func (m *MySQL) CreateSession(ctx context.Context, rec models.SessionRecord) error {
	_, err := m.db.ExecContext(ctx,
		`INSERT INTO game_sessions (id, code, name, host_id, max_players, status, nb_players, created_at)
		 VALUES (?, ?, ?, ?, ?, 'waiting', 1, ?)`,
		rec.ID, rec.Code, rec.Name, rec.HostID, rec.MaxPlayers, rec.CreatedAt.UTC())
	return err
}

// StartSession passe la session à l'état « en jeu ».
func (m *MySQL) StartSession(ctx context.Context, id string, startedAt time.Time, nbPlayers int) error {
	_, err := m.db.ExecContext(ctx,
		`UPDATE game_sessions SET status = 'playing', started_at = ?, nb_players = ? WHERE id = ?`,
		startedAt.UTC(), nbPlayers, id)
	return err
}

// AbortSession marque une session abandonnée (plus personne avant la fin).
func (m *MySQL) AbortSession(ctx context.Context, id string, at time.Time) error {
	_, err := m.db.ExecContext(ctx,
		`UPDATE game_sessions SET status = 'aborted', ended_at = ? WHERE id = ? AND status IN ('waiting', 'playing')`,
		at.UTC(), id)
	return err
}

// RecentSessions renvoie les dernières sessions (jointures avec players pour
// les pseudos de l'hôte et du gagnant).
func (m *MySQL) RecentSessions(ctx context.Context, limit int) ([]models.SessionSummary, error) {
	rows, err := m.db.QueryContext(ctx, `
		SELECT s.id, s.code, s.name, h.username, s.nb_players, s.status, s.created_at, s.ended_at,
		       COALESCE(s.team_score, 0), COALESCE(s.mission_ok, FALSE), COALESCE(w.username, '')
		FROM game_sessions s
		JOIN players h      ON h.id = s.host_id
		LEFT JOIN players w ON w.id = s.winner_id
		ORDER BY s.created_at DESC
		LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.SessionSummary{}
	for rows.Next() {
		var s models.SessionSummary
		var ended sql.NullTime
		if err := rows.Scan(&s.ID, &s.Code, &s.Name, &s.HostName, &s.NbPlayers, &s.Status, &s.CreatedAt,
			&ended, &s.TeamScore, &s.MissionOK, &s.WinnerName); err != nil {
			return nil, err
		}
		if ended.Valid {
			t := ended.Time
			s.EndedAt = &t
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ---- ScoreDAO ----------------------------------------------------------------

// SaveResults enregistre une partie terminée dans UNE transaction : soit tout
// est écrit (session + scores + statistiques des joueurs), soit rien.
func (m *MySQL) SaveResults(ctx context.Context, res *models.SessionResult) (err error) {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	var winner sql.NullInt64
	if w := res.Winner(); w != nil {
		winner = sql.NullInt64{Int64: w.PlayerID, Valid: true}
	}
	var started sql.NullTime
	if !res.StartedAt.IsZero() {
		started = sql.NullTime{Time: res.StartedAt.UTC(), Valid: true}
	}

	// 1) La session passe à « finished ».
	r, err := tx.ExecContext(ctx, `
		UPDATE game_sessions
		SET status = 'finished', nb_players = ?, started_at = ?, ended_at = ?, duration_s = ?,
		    team_score = ?, mission_goal = ?, mission_ok = ?, end_reason = ?, winner_id = ?
		WHERE id = ?`,
		len(res.Players), started, res.EndedAt.UTC(), res.Duration,
		res.TeamScore, res.MissionGoal, res.MissionSuccess, res.EndReason, winner, res.SessionID)
	if err != nil {
		return fmt.Errorf("mise à jour de la session : %w", err)
	}
	if n, _ := r.RowsAffected(); n == 0 {
		// La ligne n'existe pas (base indisponible à la création) : on l'insère.
		_, err = tx.ExecContext(ctx, `
			INSERT INTO game_sessions (id, code, name, host_id, max_players, status, nb_players, created_at,
			                           started_at, ended_at, duration_s, team_score, mission_goal, mission_ok,
			                           end_reason, winner_id)
			VALUES (?, ?, ?, ?, ?, 'finished', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			res.SessionID, res.Code, res.Name, res.HostID, res.MaxPlayers, len(res.Players), res.CreatedAt.UTC(),
			started, res.EndedAt.UTC(), res.Duration, res.TeamScore, res.MissionGoal, res.MissionSuccess,
			res.EndReason, winner)
		if err != nil {
			return fmt.Errorf("insertion de la session : %w", err)
		}
	}

	if len(res.Players) == 0 {
		return tx.Commit()
	}

	// 2) Une ligne de score par joueur (INSERT multi-lignes).
	var sb strings.Builder
	args := make([]any, 0, len(res.Players)*14)
	sb.WriteString(`INSERT INTO session_scores (session_id, player_id, slot, transport, score, place, won,
		left_early, dust, crystals, comets, deposits, hits, avg_rtt_ms) VALUES `)
	for i, p := range res.Players {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString("(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)")
		var rtt sql.NullFloat64
		if p.RTT.Samples > 0 {
			rtt = sql.NullFloat64{Float64: p.RTT.Avg, Valid: true}
		}
		args = append(args, res.SessionID, p.PlayerID, p.Slot, p.Transport, p.Score, p.Place, p.Won,
			p.LeftEarly, p.Dust, p.Crystals, p.Comets, p.Deposits, p.Hits, rtt)
	}
	if _, err = tx.ExecContext(ctx, sb.String(), args...); err != nil {
		return fmt.Errorf("insertion des scores : %w", err)
	}

	// 3) Statistiques cumulées de chaque joueur.
	for _, p := range res.Players {
		won, mission := 0, 0
		if p.Won {
			won = 1
		}
		if res.MissionSuccess && !p.LeftEarly {
			mission = 1
		}
		if _, err = tx.ExecContext(ctx, `
			UPDATE players
			SET games_played   = games_played + 1,
			    wins           = wins + ?,
			    missions_won   = missions_won + ?,
			    total_score    = total_score + ?,
			    best_score     = GREATEST(best_score, ?),
			    total_dust     = total_dust + ?,
			    total_crystals = total_crystals + ?
			WHERE id = ?`,
			won, mission, p.Score, p.Score, p.Dust, p.Crystals, p.PlayerID); err != nil {
			return fmt.Errorf("mise à jour des statistiques de %s : %w", p.Name, err)
		}
	}
	return tx.Commit()
}

// rankingExpr associe chaque critère (déjà validé par une liste blanche) à
// son expression SQL : aucune donnée du client n'est concaténée telle quelle.
var rankingExpr = map[string]string{
	"best":  "best_score",
	"total": "total_score",
	"wins":  "wins",
	"avg":   "(total_score / games_played)",
}

func rankingQuery(by string) (string, error) {
	expr, ok := rankingExpr[by]
	if !ok {
		return "", fmt.Errorf("critère de classement inconnu : %q", by)
	}
	return `SELECT RANK() OVER (ORDER BY ` + expr + ` DESC) AS pos,
		       id, username, is_bot, best_score, total_score, games_played, wins, missions_won,
		       CAST(ROUND(total_score / games_played) AS SIGNED) AS avg_score
		FROM players
		WHERE games_played > 0`, nil
}

func scanRanking(rows *sql.Rows) (models.RankingRow, error) {
	var r models.RankingRow
	err := rows.Scan(&r.Position, &r.PlayerID, &r.Name, &r.IsBot, &r.BestScore, &r.TotalScore,
		&r.Games, &r.Wins, &r.Missions, &r.AvgScore)
	return r, err
}

// Ranking renvoie le haut du classement. RANK() donne la même place aux
// joueurs ex æquo.
func (m *MySQL) Ranking(ctx context.Context, by string, limit int) ([]models.RankingRow, error) {
	q, err := rankingQuery(by)
	if err != nil {
		return nil, err
	}
	rows, err := m.db.QueryContext(ctx, q+` ORDER BY pos, best_score DESC, total_score DESC, username LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.RankingRow{}
	for rows.Next() {
		r, err := scanRanking(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// PlayerRanking renvoie la ligne de classement d'un joueur (sous-requête :
// on classe tout le monde, puis on garde sa ligne).
func (m *MySQL) PlayerRanking(ctx context.Context, playerID int64, by string) (*models.RankingRow, error) {
	q, err := rankingQuery(by)
	if err != nil {
		return nil, err
	}
	rows, err := m.db.QueryContext(ctx, `SELECT * FROM (`+q+`) AS r WHERE r.id = ?`, playerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, ErrNotFound
	}
	r, err := scanRanking(rows)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// PlayerHistory renvoie les dernières parties d'un joueur.
func (m *MySQL) PlayerHistory(ctx context.Context, playerID int64, limit int) ([]models.HistoryRow, error) {
	rows, err := m.db.QueryContext(ctx, `
		SELECT s.id, s.code, s.name, s.ended_at, sc.score, sc.place, s.nb_players, sc.transport,
		       COALESCE(s.mission_ok, FALSE)
		FROM session_scores sc
		JOIN game_sessions s ON s.id = sc.session_id
		WHERE sc.player_id = ? AND s.ended_at IS NOT NULL
		ORDER BY s.ended_at DESC
		LIMIT ?`, playerID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.HistoryRow{}
	for rows.Next() {
		var h models.HistoryRow
		if err := rows.Scan(&h.SessionID, &h.Code, &h.Name, &h.EndedAt, &h.Score, &h.Place, &h.NbPlayers,
			&h.Transport, &h.MissionOK); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// Health : ping + nombre de lignes des tables.
func (m *MySQL) Health(ctx context.Context) models.DBHealth {
	h := models.DBHealth{Name: "MySQL", Role: "comptes, sessions, scores, classement", Counts: map[string]int64{}}
	start := time.Now()
	if err := m.db.PingContext(ctx); err != nil {
		h.Error = err.Error()
		return h
	}
	h.LatencyMs = float64(time.Since(start).Microseconds()) / 1000
	var p, s, sc int64
	err := m.db.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM players), (SELECT COUNT(*) FROM game_sessions), (SELECT COUNT(*) FROM session_scores)`).
		Scan(&p, &s, &sc)
	if err != nil {
		h.Error = err.Error()
		return h
	}
	h.OK = true
	h.Counts["players"], h.Counts["game_sessions"], h.Counts["session_scores"] = p, s, sc
	return h
}
