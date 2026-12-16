// Package business est la couche MÉTIER : les règles du jeu et du serveur.
//
//	auth.go     comptes et mots de passe (inscription automatique)
//	sessions.go gestion des sessions de 1 à 4 joueurs (création, code, départ...)
//	game.go     moteur de jeu : physique, objets, dangers, score (20 ticks/s)
//	scores.go   enregistrement des résultats (MySQL + MongoDB)
//	ranking.go  classement et grades galactiques
//	events.go   journal asynchrone des évènements (MongoDB, par lots)
//	network.go  mesures réseau des connexions (comparaison TCP / WebSocket)
//
// Cette couche ne connaît ni le réseau ni le format JSON : elle reçoit des
// appels du contrôleur et lui renvoie des messages via l'interface Client.
// Elle ne connaît pas non plus les bases : seulement les interfaces DAO.
package business

// Error est une erreur « métier » destinée au joueur : un code stable (pour
// les programmes) et un message en français (pour l'écran).
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

// Erreurs métier.
var (
	ErrWrongPassword    = &Error{"wrong_password", "mot de passe incorrect pour ce pseudo"}
	ErrStorage          = &Error{"storage", "base de données indisponible, réessaie dans un instant"}
	ErrAlreadyInSession = &Error{"already_in_session", "tu es déjà dans une session"}
	ErrNotInSession     = &Error{"not_in_session", "tu n'es dans aucune session"}
	ErrSessionNotFound  = &Error{"session_not_found", "aucune session ouverte avec ce code"}
	ErrSessionFull      = &Error{"session_full", "cette session est complète"}
	ErrSessionStarted   = &Error{"session_started", "la partie de cette session a déjà commencé"}
	ErrNotHost          = &Error{"not_host", "seul l'hôte de la session peut lancer la partie"}
	ErrNotWaiting       = &Error{"not_waiting", "la session n'est plus en attente"}
	ErrShuttingDown     = &Error{"shutting_down", "le serveur s'arrête"}
)
