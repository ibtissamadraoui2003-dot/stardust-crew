package models

import "time"

// Limites d'une session de jeu : de 1 à 4 joueurs.
const (
	MinPlayers = 1
	MaxPlayers = 4
)

// SessionStatus est l'état d'une session dans son cycle de vie :
//
//	waiting ──(l'hôte lance / session pleine)──► countdown ──► playing ──► finished
//	   └──────────────(tout le monde est parti)──────────────────────────► aborted
type SessionStatus string

const (
	StatusWaiting   SessionStatus = "waiting"
	StatusCountdown SessionStatus = "countdown"
	StatusPlaying   SessionStatus = "playing"
	StatusFinished  SessionStatus = "finished"
	StatusAborted   SessionStatus = "aborted"
)

// SessionRecord est la ligne insérée dans MySQL (`game_sessions`) à la
// création d'une session.
type SessionRecord struct {
	ID         string
	Code       string
	Name       string
	HostID     int64
	MaxPlayers int
	CreatedAt  time.Time
}

// SessionInfo est la vue d'une session envoyée aux clients (liste du lobby et
// salle d'attente).
type SessionInfo struct {
	ID         string          `json:"id"`
	Code       string          `json:"code"`
	Name       string          `json:"name"`
	Status     SessionStatus   `json:"status"`
	HostID     int64           `json:"hostId"`
	HostName   string          `json:"host"`
	MaxPlayers int             `json:"maxPlayers"`
	Players    []SessionPlayer `json:"players"`
	CreatedAt  time.Time       `json:"createdAt"`
}

// SessionPlayer est un membre d'une session.
type SessionPlayer struct {
	ID        int64   `json:"id"`
	Name      string  `json:"name"`
	Slot      int     `json:"slot"`      // 0..3 : couleur de la combinaison
	Transport string  `json:"transport"` // "tcp" ou "ws"
	RTT       float64 `json:"rtt"`       // dernier ping mesuré (ms)
	IsBot     bool    `json:"isBot"`
	Host      bool    `json:"host"`
}

// SessionSummary est une ligne de l'historique des sessions (MySQL).
type SessionSummary struct {
	ID         string     `json:"id"`
	Code       string     `json:"code"`
	Name       string     `json:"name"`
	HostName   string     `json:"host"`
	NbPlayers  int        `json:"players"`
	Status     string     `json:"status"`
	CreatedAt  time.Time  `json:"createdAt"`
	EndedAt    *time.Time `json:"endedAt,omitempty"`
	TeamScore  int        `json:"teamScore"`
	MissionOK  bool       `json:"missionOk"`
	WinnerName string     `json:"winner"`
}

// RTTStats résume les temps d'aller-retour (ping) d'une connexion, en ms.
type RTTStats struct {
	Avg     float64 `json:"avg" bson:"avg"`
	Min     float64 `json:"min" bson:"min"`
	Max     float64 `json:"max" bson:"max"`
	Samples int     `json:"samples" bson:"samples"`
}

// PlayerResult est le résultat d'un joueur à la fin d'une partie.
// Il est enregistré dans MySQL (`session_scores`) et dans le rapport MongoDB.
type PlayerResult struct {
	PlayerID     int64    `json:"id" bson:"playerId"`
	Name         string   `json:"name" bson:"name"`
	Slot         int      `json:"slot" bson:"slot"`
	Transport    string   `json:"transport" bson:"transport"`
	IsBot        bool     `json:"isBot" bson:"isBot"`
	Score        int      `json:"score" bson:"score"`
	Place        int      `json:"place" bson:"place"` // 1 = premier de la session
	Won          bool     `json:"won" bson:"won"`
	LeftEarly    bool     `json:"leftEarly" bson:"leftEarly"`
	NewBest      bool     `json:"newBest" bson:"newBest"`
	MissionBonus int      `json:"missionBonus" bson:"missionBonus"`
	RankPos      int      `json:"rankPos" bson:"-"` // place au classement général après la partie
	Dust         int      `json:"dust" bson:"dust"`
	Crystals     int      `json:"crystals" bson:"crystals"`
	Comets       int      `json:"comets" bson:"comets"`
	Bubbles      int      `json:"bubbles" bson:"bubbles"`
	Deposits     int      `json:"deposits" bson:"deposits"`
	BestDeposit  int      `json:"bestDeposit" bson:"bestDeposit"`
	Hits         int      `json:"hits" bson:"hits"`
	BlackHoles   int      `json:"blackHoles" bson:"blackHoles"`
	Asphyxias    int      `json:"asphyxias" bson:"asphyxias"`
	Distance     float64  `json:"distance" bson:"distance"`
	RTT          RTTStats `json:"rtt" bson:"rtt"`
}

// TimelinePoint mémorise les scores à un instant de la partie (toutes les 10 s).
type TimelinePoint struct {
	T      float64        `json:"t" bson:"t"`
	Team   int            `json:"team" bson:"team"`
	Scores map[string]int `json:"scores" bson:"scores"`
}

// SessionResult est le bilan complet d'une partie terminée : il alimente la
// transaction MySQL (scores + statistiques) et le rapport MongoDB
// (collection `session_reports`, _id = identifiant de la session).
type SessionResult struct {
	SessionID      string          `json:"sessionId" bson:"_id"`
	Code           string          `json:"code" bson:"code"`
	Name           string          `json:"name" bson:"name"`
	HostID         int64           `json:"hostId" bson:"hostId"`
	MaxPlayers     int             `json:"maxPlayers" bson:"maxPlayers"`
	CreatedAt      time.Time       `json:"createdAt" bson:"createdAt"`
	StartedAt      time.Time       `json:"startedAt" bson:"startedAt"`
	EndedAt        time.Time       `json:"endedAt" bson:"endedAt"`
	Duration       float64         `json:"duration" bson:"durationS"`
	EndReason      string          `json:"reason" bson:"endReason"` // time_up, all_left, server_stop
	MissionGoal    int             `json:"missionGoal" bson:"missionGoal"`
	TeamScore      int             `json:"teamScore" bson:"teamScore"`
	MissionSuccess bool            `json:"missionSuccess" bson:"missionSuccess"`
	MissionAt      float64         `json:"missionAt" bson:"missionAt"` // seconde où l'objectif a été atteint (0 sinon)
	Players        []PlayerResult  `json:"players" bson:"players"`
	Timeline       []TimelinePoint `json:"timeline" bson:"timeline"`
	EventsCount    int             `json:"eventsCount" bson:"eventsCount"`
}

// Winner renvoie le gagnant de la partie (nil si personne ne gagne, par exemple
// en solo).
func (r *SessionResult) Winner() *PlayerResult {
	for i := range r.Players {
		if r.Players[i].Won {
			return &r.Players[i]
		}
	}
	return nil
}
