package business

import (
	"context"
	"fmt"
	"log"

	"stardust/internal/dao"
	"stardust/internal/models"
)

// ScoreService enregistre les résultats des parties.
//
// MySQL est la source de vérité des scores (transaction : session + scores +
// statistiques). Le rapport détaillé part ensuite dans MongoDB ; s'il échoue,
// les scores restent valides (on le signale seulement dans les journaux).
type ScoreService struct {
	store *dao.Store
}

// NewScoreService crée le service des scores.
func NewScoreService(store *dao.Store) *ScoreService {
	return &ScoreService{store: store}
}

// Save enregistre une partie terminée et complète les résultats avec :
// NewBest (nouveau record personnel) et RankPos (place au classement général).
func (s *ScoreService) Save(ctx context.Context, res *models.SessionResult) error {
	for i := range res.Players {
		p := &res.Players[i]
		if acc, err := s.store.Players.GetPlayer(ctx, p.PlayerID); err == nil {
			p.NewBest = p.Score > 0 && p.Score > acc.Stats.BestScore
		}
	}

	if err := s.store.Scores.SaveResults(ctx, res); err != nil {
		return fmt.Errorf("enregistrement des scores : %w", err)
	}

	for i := range res.Players {
		p := &res.Players[i]
		if row, err := s.store.Scores.PlayerRanking(ctx, p.PlayerID, "best"); err == nil {
			p.RankPos = row.Position
		}
	}

	if err := s.store.Reports.SaveReport(ctx, res); err != nil {
		log.Printf("[mongo] rapport de la partie %s non enregistré : %v", res.Code, err)
	}
	return nil
}
