package models

import "encoding/json"

// ---------------------------------------------------------------------------
// PROTOCOLE RÉSEAU
//
// Tous les messages sont des objets JSON de la forme :
//
//	{"type": "<type>", "data": { ... }}
//
// Le même format circule sur les deux transports :
//   - TCP       : un message par ligne (le '\n' sert de délimiteur, car TCP
//                 est un flux d'octets sans notion de message) ;
//   - WebSocket : un message par trame texte (le protocole WebSocket découpe
//                 déjà les messages).
// ---------------------------------------------------------------------------

// Types des messages envoyés par le CLIENT.
const (
	MsgHello         = "hello"          // connexion : pseudo + mot de passe
	MsgPing          = "ping"           // mesure du temps d'aller-retour
	MsgListSessions  = "list_sessions"  // demander la liste des sessions ouvertes
	MsgCreateSession = "create_session" // créer une session (on en devient l'hôte)
	MsgJoinSession   = "join_session"   // rejoindre une session avec son code
	MsgQuickJoin     = "quick_join"     // rejoindre n'importe quelle session (ou en créer une)
	MsgLeaveSession  = "leave_session"  // quitter la session
	MsgStartSession  = "start_session"  // lancer la partie (hôte uniquement)
	MsgInput         = "input"          // direction du jetpack
	MsgEmote         = "emote"          // message rapide (0..3)
	MsgRanking       = "ranking"        // demander le classement
	MsgBye           = "bye"            // déconnexion propre
)

// Types des messages envoyés par le SERVEUR.
const (
	MsgWelcome   = "welcome"    // réponse à hello
	MsgError     = "error"      // erreur (code + texte)
	MsgPong      = "pong"       // réponse à ping
	MsgSessions  = "sessions"   // liste des sessions ouvertes (lobby)
	MsgSession   = "session"    // état de MA session (salle d'attente)
	MsgLeft      = "left"       // tu as quitté la session
	MsgCountdown = "countdown"  // 3, 2, 1...
	MsgGameStart = "game_start" // la partie commence (carte, joueurs, durée)
	MsgItems     = "items"      // objets présents (envoyé seulement s'ils changent)
	MsgState     = "state"      // instantané du monde, 20 fois par seconde
	MsgEvent     = "event"      // évènement de jeu (dépôt, météore, comète...)
	MsgGameOver  = "game_over"  // fin de partie : résultats
	// La réponse au classement réutilise le type "ranking".
)

// Envelope est un message reçu : le type, puis les données brutes qui seront
// décodées selon le type par la couche parsing.
type Envelope struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data,omitempty"`
}

// Outgoing est un message à envoyer.
type Outgoing struct {
	Type string `json:"type"`
	Data any    `json:"data,omitempty"`
}

// ---- Requêtes du client ----------------------------------------------------

// HelloReq : connexion. Le compte est créé automatiquement s'il n'existe pas.
type HelloReq struct {
	Name     string `json:"name"`
	Password string `json:"password"`
	Client   string `json:"client"` // "terminal", "web" ou "bot"
}

// PingReq : le client envoie l'heure (ms) qu'il récupère dans le pong.
// RTT est le dernier aller-retour qu'il a mesuré : le serveur l'enregistre.
type PingReq struct {
	ID  int64   `json:"id"`
	T   int64   `json:"t"`
	RTT float64 `json:"rtt"`
}

// CreateSessionReq : création d'une session de 1 à 4 joueurs.
type CreateSessionReq struct {
	Name       string `json:"name"`
	MaxPlayers int    `json:"maxPlayers"`
}

// JoinSessionReq : rejoindre une session avec son code à 4 caractères.
type JoinSessionReq struct {
	Code string `json:"code"`
}

// InputReq : direction voulue (vecteur, chaque composante entre -1 et 1) et
// turbo. Le serveur garde la dernière valeur reçue jusqu'à la suivante.
type InputReq struct {
	DX    float64 `json:"dx"`
	DY    float64 `json:"dy"`
	Boost bool    `json:"boost"`
}

// EmoteReq : message rapide (0 = Salut, 1 = Suivez-moi, 2 = À l'aide, 3 = Bien joué).
type EmoteReq struct {
	ID int `json:"id"`
}

// RankingReq : classement trié par "best", "total", "wins" ou "avg".
type RankingReq struct {
	By    string `json:"by"`
	Limit int    `json:"limit"`
}

// ---- Réponses du serveur ---------------------------------------------------

// ServerInfo décrit la configuration du serveur.
type ServerInfo struct {
	Name     string `json:"name"`
	Version  string `json:"version"`
	Storage  string `json:"storage"`
	TickRate int    `json:"tickRate"`
	Duration int    `json:"duration"`
}

// Welcome : réponse à hello.
type Welcome struct {
	Player    Player     `json:"player"`
	Created   bool       `json:"created"` // true si le compte vient d'être créé
	Transport string     `json:"transport"`
	Server    ServerInfo `json:"server"`
}

// ErrorMsg : erreur renvoyée au client.
type ErrorMsg struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Pong : réponse à ping (T est recopié tel quel).
type Pong struct {
	ID     int64 `json:"id"`
	T      int64 `json:"t"`
	Server int64 `json:"server"` // heure du serveur (ms)
}

// SessionsMsg : liste des sessions ouvertes.
type SessionsMsg struct {
	Sessions []SessionInfo `json:"sessions"`
}

// LeftMsg : confirmation de sortie de session.
type LeftMsg struct {
	Reason string `json:"reason"`
}

// CountdownMsg : compte à rebours avant le départ.
type CountdownMsg struct {
	Seconds int `json:"seconds"`
}

// EmoteMsg : message rapide diffusé aux membres de la session.
type EmoteMsg struct {
	PlayerID int64 `json:"playerId"`
	ID       int   `json:"id"`
}

// RankingMsg : tableau de classement.
type RankingMsg struct {
	By   string       `json:"by"`
	Rows []RankingRow `json:"rows"`
	You  *RankingRow  `json:"you,omitempty"` // ta ligne, même si tu n'es pas dans le top
}
