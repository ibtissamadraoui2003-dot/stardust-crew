// Package dao est la couche d'accès aux données (Data Access Object).
//
// La couche métier ne connaît que les INTERFACES définies ici ; elle ignore
// quelle base se trouve derrière. Trois implémentations existent :
//
//	MySQL   (mysql.go)  → PlayerDAO, SessionDAO, ScoreDAO   : données relationnelles
//	MongoDB (mongo.go)  → EventDAO, ReportDAO, NetworkDAO   : documents et journaux
//	Mémoire (memory.go) → les six interfaces, pour les tests et le mode -storage memory
//
// Pourquoi deux bases ?
//   - MySQL garde ce qui doit être cohérent et interrogé en SQL : comptes,
//     sessions, scores, classement (contraintes d'unicité, clés étrangères,
//     transactions, agrégats, fonctions de fenêtrage).
//   - MongoDB garde ce qui est volumineux et de forme variable : le journal
//     des évènements de jeu, le rapport complet de chaque partie (un document
//     imbriqué) et les mesures réseau de chaque connexion.
package dao

import (
	"context"
	"errors"
	"time"

	"stardust/internal/models"
)

// Erreurs communes à toutes les implémentations.
var (
	ErrNotFound  = errors.New("introuvable")
	ErrDuplicate = errors.New("existe déjà")
)

// ---- Interfaces MySQL --------------------------------------------------------

// PlayerDAO gère les comptes joueurs (table players).
type PlayerDAO interface {
	CreatePlayer(ctx context.Context, name, passwordHash string, isBot bool) (*models.Player, error)
	FindPlayerByName(ctx context.Context, name string) (*models.Player, error)
	GetPlayer(ctx context.Context, id int64) (*models.Player, error)
	TouchLogin(ctx context.Context, id int64, at time.Time) error
}

// SessionDAO gère le cycle de vie des sessions (table game_sessions).
type SessionDAO interface {
	CreateSession(ctx context.Context, rec models.SessionRecord) error
	StartSession(ctx context.Context, id string, startedAt time.Time, nbPlayers int) error
	AbortSession(ctx context.Context, id string, at time.Time) error
	RecentSessions(ctx context.Context, limit int) ([]models.SessionSummary, error)
}

// ScoreDAO enregistre les résultats et calcule le classement
// (tables session_scores + players).
type ScoreDAO interface {
	// SaveResults enregistre une partie terminée dans UNE transaction :
	// session finie + une ligne de score par joueur + statistiques cumulées.
	SaveResults(ctx context.Context, res *models.SessionResult) error
	Ranking(ctx context.Context, by string, limit int) ([]models.RankingRow, error)
	PlayerRanking(ctx context.Context, playerID int64, by string) (*models.RankingRow, error)
	PlayerHistory(ctx context.Context, playerID int64, limit int) ([]models.HistoryRow, error)
}

// ---- Interfaces MongoDB ------------------------------------------------------

// EventDAO journalise les évènements de jeu (collection events).
type EventDAO interface {
	InsertEvents(ctx context.Context, events []models.Event) error
	SessionEvents(ctx context.Context, sessionID string, limit int) ([]models.Event, error)
}

// ReportDAO stocke le rapport complet de chaque partie (collection session_reports).
type ReportDAO interface {
	SaveReport(ctx context.Context, res *models.SessionResult) error
	GetReport(ctx context.Context, sessionID string) (*models.SessionResult, error)
}

// NetworkDAO stocke les mesures réseau de chaque connexion (collection
// connections) et les agrège par transport.
type NetworkDAO interface {
	SaveConnection(ctx context.Context, c *models.ConnectionLog) error
	TransportStats(ctx context.Context) ([]models.TransportStat, error)
}

// ---- Store : regroupe les DAO utilisés par la couche métier -----------------

// healthChecker est implémentée par chaque base capable de se diagnostiquer.
type healthChecker interface {
	Health(ctx context.Context) models.DBHealth
}

// Store regroupe tous les DAO.
type Store struct {
	Players  PlayerDAO
	Sessions SessionDAO
	Scores   ScoreDAO
	Events   EventDAO
	Reports  ReportDAO
	Network  NetworkDAO
	Kind     string // "mysql+mongodb" ou "memory"

	checkers []healthChecker
	closers  []func(context.Context) error
}

// NewDBStore assemble le Store « production » : MySQL + MongoDB.
func NewDBStore(my *MySQL, mg *Mongo) *Store {
	return &Store{
		Players: my, Sessions: my, Scores: my,
		Events: mg, Reports: mg, Network: mg,
		Kind:     "mysql+mongodb",
		checkers: []healthChecker{my, mg},
		closers:  []func(context.Context) error{func(context.Context) error { return my.Close() }, mg.Close},
	}
}

// NewMemoryStore assemble un Store entièrement en mémoire (rien n'est conservé
// à l'arrêt du serveur).
func NewMemoryStore() *Store {
	m := NewMemory()
	return &Store{
		Players: m, Sessions: m, Scores: m,
		Events: m, Reports: m, Network: m,
		Kind:     "memory",
		checkers: []healthChecker{m},
	}
}

// Health interroge toutes les bases.
func (s *Store) Health(ctx context.Context) []models.DBHealth {
	out := make([]models.DBHealth, 0, len(s.checkers))
	for _, c := range s.checkers {
		out = append(out, c.Health(ctx))
	}
	return out
}

// Close ferme proprement les connexions aux bases.
func (s *Store) Close(ctx context.Context) error {
	var errs []error
	for _, c := range s.closers {
		if err := c(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
