// Package parsing est la couche « Parsing » de l'architecture : elle transforme
// les octets reçus par la couche transport en requêtes TYPÉES et VALIDÉES, et
// les réponses en octets JSON.
//
// Aucune donnée venant du réseau n'atteint la couche métier sans passer ici :
// pseudo trop long, code de session mal formé, nombre de joueurs hors de
// [1, 4], direction NaN... tout est rejeté ou corrigé à cette étape.
package parsing

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"
	"unicode/utf8"

	"stardust/internal/models"
)

// MaxMessageSize est la taille maximale acceptée pour un message (octets).
const MaxMessageSize = 16 * 1024

// Error est une erreur de parsing, avec un code renvoyé au client.
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

func bad(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

var (
	nameRe = regexp.MustCompile(`^[\p{L}\p{N}_\-]{3,16}$`)
	codeRe = regexp.MustCompile(`^[A-Z0-9]{4}$`)
	// Critères de tri autorisés pour le classement (liste blanche : ils
	// servent ensuite à construire la requête SQL).
	rankingBy = map[string]bool{"best": true, "total": true, "wins": true, "avg": true}
	clients   = map[string]bool{"terminal": true, "web": true, "bot": true}
)

// Decode lit un message brut et renvoie son type et sa requête typée (un
// pointeur vers une structure de models, ou nil pour les messages sans données).
func Decode(raw []byte) (string, any, error) {
	if len(raw) == 0 {
		return "", nil, bad("bad_request", "message vide")
	}
	if len(raw) > MaxMessageSize {
		return "", nil, bad("too_big", "message trop gros (%d octets, maximum %d)", len(raw), MaxMessageSize)
	}
	var env models.Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return "", nil, bad("bad_json", "JSON invalide : %v", err)
	}

	switch env.Type {
	case models.MsgHello:
		var r models.HelloReq
		if err := decodeData(env.Data, &r); err != nil {
			return env.Type, nil, err
		}
		r.Name = strings.TrimSpace(r.Name)
		if !nameRe.MatchString(r.Name) {
			return env.Type, nil, bad("bad_name", "pseudo invalide : 3 à 16 lettres, chiffres, _ ou -")
		}
		if n := utf8.RuneCountInString(r.Password); n < 3 || n > 64 {
			return env.Type, nil, bad("bad_password", "mot de passe invalide : 3 à 64 caractères")
		}
		r.Client = strings.ToLower(strings.TrimSpace(r.Client))
		if !clients[r.Client] {
			r.Client = "terminal"
		}
		return env.Type, &r, nil

	case models.MsgPing:
		var r models.PingReq
		if err := decodeData(env.Data, &r); err != nil {
			return env.Type, nil, err
		}
		if !finite(r.RTT) || r.RTT < 0 || r.RTT > 60000 {
			r.RTT = 0
		}
		return env.Type, &r, nil

	case models.MsgListSessions, models.MsgQuickJoin, models.MsgLeaveSession,
		models.MsgStartSession, models.MsgBye:
		return env.Type, nil, nil // pas de données

	case models.MsgCreateSession:
		var r models.CreateSessionReq
		if err := decodeData(env.Data, &r); err != nil {
			return env.Type, nil, err
		}
		r.Name = strings.Join(strings.Fields(r.Name), " ") // espaces superflus
		if utf8.RuneCountInString(r.Name) > 24 {
			return env.Type, nil, bad("bad_session_name", "nom de session trop long (24 caractères maximum)")
		}
		if r.MaxPlayers == 0 {
			r.MaxPlayers = models.MaxPlayers
		}
		if r.MaxPlayers < models.MinPlayers || r.MaxPlayers > models.MaxPlayers {
			return env.Type, nil, bad("bad_max_players", "une session accueille de %d à %d joueurs", models.MinPlayers, models.MaxPlayers)
		}
		return env.Type, &r, nil

	case models.MsgJoinSession:
		var r models.JoinSessionReq
		if err := decodeData(env.Data, &r); err != nil {
			return env.Type, nil, err
		}
		r.Code = strings.ToUpper(strings.TrimSpace(r.Code))
		if !codeRe.MatchString(r.Code) {
			return env.Type, nil, bad("bad_code", "code de session invalide (4 lettres ou chiffres)")
		}
		return env.Type, &r, nil

	case models.MsgInput:
		var r models.InputReq
		if err := decodeData(env.Data, &r); err != nil {
			return env.Type, nil, err
		}
		if !finite(r.DX) || !finite(r.DY) {
			return env.Type, nil, bad("bad_input", "direction invalide")
		}
		r.DX, r.DY = clamp(r.DX, -1, 1), clamp(r.DY, -1, 1)
		if l := math.Hypot(r.DX, r.DY); l > 1 { // diagonale : on normalise
			r.DX, r.DY = r.DX/l, r.DY/l
		}
		return env.Type, &r, nil

	case models.MsgEmote:
		var r models.EmoteReq
		if err := decodeData(env.Data, &r); err != nil {
			return env.Type, nil, err
		}
		if r.ID < 0 || r.ID > 3 {
			return env.Type, nil, bad("bad_emote", "message rapide inconnu")
		}
		return env.Type, &r, nil

	case models.MsgRanking:
		var r models.RankingReq
		if err := decodeData(env.Data, &r); err != nil {
			return env.Type, nil, err
		}
		r.By = strings.ToLower(strings.TrimSpace(r.By))
		if r.By == "" {
			r.By = "best"
		}
		if !rankingBy[r.By] {
			return env.Type, nil, bad("bad_ranking", "tri inconnu %q (best, total, wins ou avg)", r.By)
		}
		if r.Limit <= 0 {
			r.Limit = 10
		}
		r.Limit = min(r.Limit, 50)
		return env.Type, &r, nil

	case "":
		return "", nil, bad("bad_request", "champ \"type\" manquant")
	default:
		return env.Type, nil, bad("unknown_type", "type de message inconnu : %q", env.Type)
	}
}

// Encode transforme une réponse en octets JSON : {"type": ..., "data": ...}.
func Encode(msgType string, data any) ([]byte, error) {
	return json.Marshal(models.Outgoing{Type: msgType, Data: data})
}

// ValidRankingBy indique si un critère de tri est autorisé (utilisé aussi par
// l'API REST).
func ValidRankingBy(by string) bool { return rankingBy[by] }

// decodeData décode la partie "data" (absente = valeurs par défaut).
func decodeData(data json.RawMessage, v any) error {
	if len(data) == 0 || string(data) == "null" {
		return nil
	}
	if err := json.Unmarshal(data, v); err != nil {
		return bad("bad_data", "données invalides : %v", err)
	}
	return nil
}

func finite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }

func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }
