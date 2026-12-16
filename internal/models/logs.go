package models

import "time"

// Event est un évènement de jeu journalisé dans MongoDB (collection `events`).
// Le champ Data a un contenu libre selon le type : c'est exactement le genre
// de donnée « à schéma souple » pour laquelle une base document est adaptée.
type Event struct {
	SessionID string         `json:"sessionId" bson:"sessionId"`
	Code      string         `json:"code" bson:"code"`
	Type      string         `json:"type" bson:"type"`
	PlayerID  int64          `json:"playerId,omitempty" bson:"playerId,omitempty"`
	Player    string         `json:"player,omitempty" bson:"player,omitempty"`
	T         float64        `json:"t" bson:"t"` // seconde de jeu (0 hors partie)
	At        time.Time      `json:"at" bson:"at"`
	Data      map[string]any `json:"data,omitempty" bson:"data,omitempty"`
}

// ConnectionLog décrit une connexion terminée (collection `connections`) :
// c'est ce qui permet de comparer les deux transports (TCP / WebSocket).
type ConnectionLog struct {
	Transport      string    `json:"transport" bson:"transport"`
	Remote         string    `json:"remote" bson:"remote"`
	Client         string    `json:"client" bson:"client"` // terminal, web, bot
	PlayerID       int64     `json:"playerId" bson:"playerId"`
	Player         string    `json:"player" bson:"player"`
	ConnectedAt    time.Time `json:"connectedAt" bson:"connectedAt"`
	DisconnectedAt time.Time `json:"disconnectedAt" bson:"disconnectedAt"`
	DurationS      float64   `json:"durationS" bson:"durationS"`
	MsgsIn         int64     `json:"msgsIn" bson:"msgsIn"`
	MsgsOut        int64     `json:"msgsOut" bson:"msgsOut"`
	BytesIn        int64     `json:"bytesIn" bson:"bytesIn"`
	BytesOut       int64     `json:"bytesOut" bson:"bytesOut"`
	RTT            RTTStats  `json:"rtt" bson:"rtt"`
}

// TransportStat est le résultat de l'agrégation MongoDB qui compare les
// transports (une ligne par transport).
type TransportStat struct {
	Transport   string  `json:"transport" bson:"_id"`
	Connections int     `json:"connections" bson:"connections"`
	AvgRTT      float64 `json:"avgRtt" bson:"avgRtt"`
	MinRTT      float64 `json:"minRtt" bson:"minRtt"`
	MaxRTT      float64 `json:"maxRtt" bson:"maxRtt"`
	MsgsIn      int64   `json:"msgsIn" bson:"msgsIn"`
	MsgsOut     int64   `json:"msgsOut" bson:"msgsOut"`
	BytesIn     int64   `json:"bytesIn" bson:"bytesIn"`
	BytesOut    int64   `json:"bytesOut" bson:"bytesOut"`
}

// DBHealth décrit l'état d'une base de données (route /api/health).
type DBHealth struct {
	Name      string           `json:"name"`
	Role      string           `json:"role"`
	OK        bool             `json:"ok"`
	LatencyMs float64          `json:"latencyMs"`
	Error     string           `json:"error,omitempty"`
	Counts    map[string]int64 `json:"counts"`
}
