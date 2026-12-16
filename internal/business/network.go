package business

import (
	"context"
	"log"
	"time"

	"stardust/internal/dao"
	"stardust/internal/models"
)

// NetworkService enregistre les mesures réseau de chaque connexion terminée
// (MongoDB) et produit la comparaison entre les deux transports.
type NetworkService struct {
	dao dao.NetworkDAO
}

// NewNetworkService crée le service réseau.
func NewNetworkService(d dao.NetworkDAO) *NetworkService {
	return &NetworkService{dao: d}
}

// RecordConnection enregistre une connexion terminée (en arrière-plan).
func (n *NetworkService) RecordConnection(c models.ConnectionLog) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := n.dao.SaveConnection(ctx, &c); err != nil {
			log.Printf("[mongo] mesures de connexion non enregistrées : %v", err)
		}
	}()
}

// TransportStats compare TCP et WebSocket (agrégation MongoDB).
func (n *NetworkService) TransportStats(ctx context.Context) ([]models.TransportStat, error) {
	return n.dao.TransportStats(ctx)
}
