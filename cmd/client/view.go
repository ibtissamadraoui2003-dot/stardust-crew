package main

// État d'une partie vu par le client (partagé par l'interface terminal et
// les bots) et textes des évènements.

import (
	"encoding/json"
	"fmt"
	"time"

	"stardust/internal/models"
)

var emoteTexts = []string{"Salut !", "Suivez-moi !", "À l'aide !", "Bien joué !"}

type feedEntry struct {
	text  string
	color string
	at    time.Time
}

type emoteEntry struct {
	id int
	at time.Time
}

// gameView : ce que le client sait de la partie en cours.
type gameView struct {
	start    models.GameStart
	state    models.StateMsg
	hasState bool
	items    []models.ItemState
	players  map[int64]models.GamePlayer
	feed     []feedEntry
	emotes   map[int64]emoteEntry
}

func newGameView(s models.GameStart) *gameView {
	g := &gameView{start: s, players: map[int64]models.GamePlayer{}, emotes: map[int64]emoteEntry{}}
	for _, p := range s.Players {
		g.players[p.ID] = p
	}
	return g
}

// apply met à jour la vue avec un message de jeu. Renvoie l'évènement décodé
// (pour les bots) s'il s'agit d'un message "event".
func (g *gameView) apply(env models.Envelope) *models.GameEvent {
	switch env.Type {
	case models.MsgState:
		var st models.StateMsg
		if json.Unmarshal(env.Data, &st) == nil {
			g.state, g.hasState = st, true
		}
	case models.MsgItems:
		var it models.ItemsMsg
		if json.Unmarshal(env.Data, &it) == nil {
			g.items = it.Items
		}
	case models.MsgEvent:
		var ev models.GameEvent
		if json.Unmarshal(env.Data, &ev) == nil {
			if text, color := g.describe(ev); text != "" {
				g.feed = append(g.feed, feedEntry{text: text, color: color, at: time.Now()})
				if len(g.feed) > 6 {
					g.feed = g.feed[len(g.feed)-6:]
				}
			}
			return &ev
		}
	case models.MsgEmote:
		var em models.EmoteMsg
		if json.Unmarshal(env.Data, &em) == nil {
			g.emotes[em.PlayerID] = emoteEntry{id: em.ID, at: time.Now()}
			if em.ID >= 0 && em.ID < len(emoteTexts) {
				g.feed = append(g.feed, feedEntry{text: g.name(em.PlayerID) + " : « " + emoteTexts[em.ID] + " »",
					color: "\x1b[38;5;252m", at: time.Now()})
			}
		}
	}
	return nil
}

// me renvoie l'état de mon astronaute.
func (g *gameView) me() *models.PlayerState { return g.player(g.start.You) }

func (g *gameView) player(id int64) *models.PlayerState {
	for i := range g.state.Players {
		if g.state.Players[i].ID == id {
			return &g.state.Players[i]
		}
	}
	return nil
}

func (g *gameView) name(id int64) string {
	if p, ok := g.players[id]; ok {
		return p.Name
	}
	return "?"
}

// describe traduit un évènement en texte (et couleur) pour le fil d'actualité.
func (g *gameView) describe(ev models.GameEvent) (string, string) {
	const (
		gold   = "\x1b[38;5;220m"
		red    = "\x1b[38;5;203m"
		violet = "\x1b[38;5;177m"
		green  = "\x1b[38;5;120m"
		cyan   = "\x1b[38;5;87m"
	)
	who := ev.Name
	switch ev.Kind {
	case models.EvDeposit:
		s := fmt.Sprintf("%s dépose %d objet(s) : +%d", who, ev.Count, ev.Value)
		if g.start.CargoMax > 0 && ev.Count >= g.start.CargoMax {
			s += " — soute pleine ×1,5 !"
		}
		return s, green
	case models.EvCollect:
		if ev.Item == models.ItemCrystal {
			return who + " ramasse un cristal de quasar", violet
		}
	case models.EvHit:
		return fmt.Sprintf("%s percuté par un météore ! %d objet(s) renversé(s)", who, ev.Count), red
	case models.EvBlackHole:
		return fmt.Sprintf("%s aspiré par le trou noir ! (-15, %d objet(s) perdu(s))", who, ev.Count), red
	case models.EvAsphyxia:
		return who + " à court d'oxygène ! Rapatrié à la station (-15)", red
	case models.EvCrystalSpawn:
		return "Un cristal de quasar apparaît près du trou noir (+40)", violet
	case models.EvCometSpawn:
		return "Une COMÈTE DORÉE traverse le secteur ! (+100)", gold
	case models.EvComet:
		return who + " attrape la comète dorée : +100 !", gold
	case models.EvMission:
		return "MISSION ACCOMPLIE ! +100 pour chaque astronaute en fin de partie", cyan
	case models.EvSupernova:
		return "SUPERNOVA ! Le trou noir grossit, les météores se multiplient...", red
	case models.EvPlayerLeft:
		return who + " a quitté la partie", "\x1b[38;5;245m"
	}
	return "", ""
}
