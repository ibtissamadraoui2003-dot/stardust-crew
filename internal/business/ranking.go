package business

import (
	"context"
	"errors"

	"stardust/internal/dao"
	"stardust/internal/models"
)

// RankingService fournit le classement général.
type RankingService struct {
	scores dao.ScoreDAO
}

// NewRankingService crée le service de classement.
func NewRankingService(scores dao.ScoreDAO) *RankingService {
	return &RankingService{scores: scores}
}

// Grade renvoie le titre galactique correspondant au score total cumulé.
func Grade(total int64) string {
	switch {
	case total >= 10000:
		return "Amiral galactique"
	case total >= 4000:
		return "Commandant"
	case total >= 1500:
		return "Navigateur stellaire"
	case total >= 300:
		return "Pilote"
	default:
		return "Cadet de l'espace"
	}
}

// Top renvoie le haut du classement trié par "best", "total", "wins" ou "avg".
func (r *RankingService) Top(ctx context.Context, by string, limit int) ([]models.RankingRow, error) {
	rows, err := r.scores.Ranking(ctx, by, limit)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		rows[i].Grade = Grade(rows[i].TotalScore)
	}
	return rows, nil
}

// Player renvoie la ligne de classement d'un joueur (nil s'il n'a jamais joué).
func (r *RankingService) Player(ctx context.Context, playerID int64, by string) (*models.RankingRow, error) {
	row, err := r.scores.PlayerRanking(ctx, playerID, by)
	if errors.Is(err, dao.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	row.Grade = Grade(row.TotalScore)
	return row, nil
}

// History renvoie les dernières parties d'un joueur.
func (r *RankingService) History(ctx context.Context, playerID int64, limit int) ([]models.HistoryRow, error) {
	return r.scores.PlayerHistory(ctx, playerID, limit)
}
