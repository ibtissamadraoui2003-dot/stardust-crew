// Package models contient les structures de données partagées par toutes les
// couches : joueurs, sessions, résultats, classement, journaux et messages
// réseau. C'est la couche la plus basse : elle n'importe aucune autre couche.
package models

import "time"

// Player est un compte joueur (table MySQL `players`).
type Player struct {
	ID           int64       `json:"id"`
	Name         string      `json:"name"`
	PasswordHash string      `json:"-"` // jamais envoyé au client
	IsBot        bool        `json:"isBot"`
	CreatedAt    time.Time   `json:"createdAt"`
	LastLogin    time.Time   `json:"lastLogin"`
	Stats        PlayerStats `json:"stats"`
}

// PlayerStats regroupe les compteurs cumulés d'un joueur, mis à jour à la fin
// de chaque partie (dans la même transaction que l'enregistrement des scores).
type PlayerStats struct {
	GamesPlayed   int   `json:"games"`
	Wins          int   `json:"wins"`
	MissionsWon   int   `json:"missions"`
	TotalScore    int64 `json:"total"`
	BestScore     int   `json:"best"`
	TotalDust     int   `json:"dust"`
	TotalCrystals int   `json:"crystals"`
}

// RankingRow est une ligne du tableau de classement.
type RankingRow struct {
	Position   int    `json:"pos"`
	PlayerID   int64  `json:"id"`
	Name       string `json:"name"`
	IsBot      bool   `json:"isBot"`
	BestScore  int    `json:"best"`
	TotalScore int64  `json:"total"`
	Games      int    `json:"games"`
	Wins       int    `json:"wins"`
	Missions   int    `json:"missions"`
	AvgScore   int    `json:"avg"`
	Grade      string `json:"grade"` // titre galactique calculé d'après le score total
}

// HistoryRow est une partie de l'historique d'un joueur.
type HistoryRow struct {
	SessionID string    `json:"sessionId"`
	Code      string    `json:"code"`
	Name      string    `json:"name"`
	EndedAt   time.Time `json:"endedAt"`
	Score     int       `json:"score"`
	Place     int       `json:"place"`
	NbPlayers int       `json:"players"`
	Transport string    `json:"transport"`
	MissionOK bool      `json:"missionOk"`
}
