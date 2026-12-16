package models

// Structures du monde de jeu envoyées aux clients pendant une partie.

// Codes des objets.
const (
	ItemDust    = "dust"    // poussière d'étoile : 10 points, 1 place dans la soute
	ItemCrystal = "crystal" // cristal de quasar : 40 points, apparaît près du trou noir
	ItemOxygen  = "o2"      // bulle d'oxygène : +35 % d'O₂
)

// Phases de la partie.
const (
	PhaseNormal    = "normal"
	PhaseSupernova = "supernova" // les 20 dernières secondes
)

// Types d'évènements de jeu (message "event").
const (
	EvCollect      = "collect"       // objet ramassé
	EvBubble       = "bubble"        // bulle d'oxygène
	EvDeposit      = "deposit"       // soute vidée à la station : points marqués
	EvHit          = "hit"           // percuté par un météore : la soute se renverse
	EvBlackHole    = "blackhole"     // aspiré par le trou noir
	EvAsphyxia     = "asphyxia"      // plus d'oxygène
	EvCrystalSpawn = "crystal_spawn" // un cristal apparaît
	EvCometSpawn   = "comet_spawn"   // une comète dorée traverse la carte
	EvComet        = "comet"         // comète attrapée
	EvMission      = "mission"       // objectif d'équipe atteint
	EvSupernova    = "supernova"     // début de la phase finale
	EvPlayerLeft   = "player_left"   // un joueur a quitté la partie
)

// Station est la station spatiale où l'on dépose sa récolte.
type Station struct {
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	R    float64 `json:"r"`    // rayon de la station
	Dock float64 `json:"dock"` // rayon de la zone d'amarrage
}

// GamePlayer : un astronaute de la partie.
type GamePlayer struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Slot      int    `json:"slot"`
	Transport string `json:"transport"`
	IsBot     bool   `json:"isBot"`
}

// GameStart : envoyé une fois au début de la partie.
type GameStart struct {
	SessionID string       `json:"sessionId"`
	Code      string       `json:"code"`
	Name      string       `json:"name"`
	Width     float64      `json:"width"`
	Height    float64      `json:"height"`
	Station   Station      `json:"station"`
	Duration  float64      `json:"duration"`
	TickRate  int          `json:"tickRate"`
	Goal      int          `json:"goal"`
	CargoMax  int          `json:"cargoMax"`
	Players   []GamePlayer `json:"players"`
	You       int64        `json:"you"`
}

// PlayerState : état d'un astronaute dans un instantané.
type PlayerState struct {
	ID     int64   `json:"id"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	VX     float64 `json:"vx"`
	VY     float64 `json:"vy"`
	O2     float64 `json:"o2"`
	Cargo  string  `json:"cargo"` // un caractère par objet : d = poussière, c = cristal
	Score  int     `json:"score"`
	Stun   float64 `json:"stun,omitempty"`   // secondes d'étourdissement restantes
	Inv    float64 `json:"inv,omitempty"`    // secondes d'invulnérabilité restantes
	Thrust bool    `json:"thrust,omitempty"` // le jetpack pousse
	Boost  bool    `json:"boost,omitempty"`  // turbo actif
	Docked bool    `json:"docked,omitempty"` // amarré à la station
	Gone   bool    `json:"gone,omitempty"`   // a quitté la partie
	RTT    float64 `json:"rtt"`
}

// ItemState : un objet à ramasser.
type ItemState struct {
	ID   int     `json:"id"`
	Kind string  `json:"k"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	TTL  float64 `json:"ttl,omitempty"` // durée de vie restante (cristaux, objets renversés)
}

// ItemsMsg : liste complète des objets (envoyée quand elle change).
type ItemsMsg struct {
	Items []ItemState `json:"items"`
}

// MeteorState : un météore.
type MeteorState struct {
	ID int     `json:"id"`
	X  float64 `json:"x"`
	Y  float64 `json:"y"`
	VX float64 `json:"vx"`
	VY float64 `json:"vy"`
	R  float64 `json:"r"`
}

// CometState : une comète dorée.
type CometState struct {
	ID int     `json:"id"`
	X  float64 `json:"x"`
	Y  float64 `json:"y"`
	VX float64 `json:"vx"`
	VY float64 `json:"vy"`
}

// HoleState : le trou noir (il tourne lentement autour de la station).
type HoleState struct {
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	Core  float64 `json:"core"`  // horizon : le toucher = être aspiré
	Range float64 `json:"range"` // rayon d'attraction
}

// StateMsg : instantané du monde envoyé à chaque tick.
type StateMsg struct {
	Tick    int           `json:"tick"`
	T       float64       `json:"t"`    // temps écoulé (s)
	Left    float64       `json:"left"` // temps restant (s)
	Team    int           `json:"team"` // points déposés par toute l'équipe
	Goal    int           `json:"goal"`
	Mission bool          `json:"mission"` // objectif atteint
	Phase   string        `json:"phase"`
	Players []PlayerState `json:"players"`
	Meteors []MeteorState `json:"meteors"`
	Comets  []CometState  `json:"comets"`
	Hole    HoleState     `json:"hole"`
}

// GameEvent : évènement ponctuel (affiché par les clients).
type GameEvent struct {
	Kind     string  `json:"kind"`
	PlayerID int64   `json:"playerId,omitempty"`
	Name     string  `json:"name,omitempty"`
	Item     string  `json:"item,omitempty"`
	Value    int     `json:"value,omitempty"`
	Count    int     `json:"count,omitempty"`
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
}

// GameOver : fin de partie.
type GameOver struct {
	SessionID      string         `json:"sessionId"`
	Code           string         `json:"code"`
	Name           string         `json:"name"`
	Reason         string         `json:"reason"`
	Duration       float64        `json:"duration"`
	MissionGoal    int            `json:"missionGoal"`
	TeamScore      int            `json:"teamScore"`
	MissionSuccess bool           `json:"missionSuccess"`
	Results        []PlayerResult `json:"results"`
	Saved          bool           `json:"saved"` // résultats bien enregistrés en base
}
