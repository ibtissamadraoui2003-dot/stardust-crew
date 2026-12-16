package business

import (
	"context"
	"errors"

	"stardust/internal/dao"
	"stardust/internal/models"
)

// HistoryService donne accès à l'historique : sessions passées (MySQL),
// rapports et journaux de partie (MongoDB), fiche d'un joueur.
type HistoryService struct {
	store   *dao.Store
	ranking *RankingService
}

// NewHistoryService crée le service d'historique.
func NewHistoryService(store *dao.Store, ranking *RankingService) *HistoryService {
	return &HistoryService{store: store, ranking: ranking}
}

// RecentSessions renvoie les dernières sessions enregistrées.
func (h *HistoryService) RecentSessions(ctx context.Context, limit int) ([]models.SessionSummary, error) {
	return h.store.Sessions.RecentSessions(ctx, limit)
}

// Report renvoie le rapport complet d'une partie.
func (h *HistoryService) Report(ctx context.Context, sessionID string) (*models.SessionResult, error) {
	return h.store.Reports.GetReport(ctx, sessionID)
}

// Events renvoie le journal d'une partie.
func (h *HistoryService) Events(ctx context.Context, sessionID string, limit int) ([]models.Event, error) {
	return h.store.Events.SessionEvents(ctx, sessionID, limit)
}

// PlayerCard : fiche publique d'un joueur.
type PlayerCard struct {
	Player  *models.Player      `json:"player"`
	Grade   string              `json:"grade"`
	Ranking *models.RankingRow  `json:"ranking,omitempty"`
	History []models.HistoryRow `json:"history"`
}

// Player renvoie la fiche d'un joueur (nil s'il n'existe pas).
func (h *HistoryService) Player(ctx context.Context, name string) (*PlayerCard, error) {
	p, err := h.store.Players.FindPlayerByName(ctx, name)
	if errors.Is(err, dao.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	card := &PlayerCard{Player: p, Grade: Grade(p.Stats.TotalScore)}
	if card.Ranking, err = h.ranking.Player(ctx, p.ID, "best"); err != nil {
		return nil, err
	}
	if card.History, err = h.ranking.History(ctx, p.ID, 10); err != nil {
		return nil, err
	}
	return card, nil
}
