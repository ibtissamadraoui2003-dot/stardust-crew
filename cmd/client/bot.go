package main

// BOTS : des astronautes pilotés par une petite IA. Ils servent à remplir une
// session (on peut jouer « à 4 » tout seul) et à TESTER LES TRANSPORTS : les
// mêmes bots peuvent jouer en TCP puis en WebSocket, et le résumé final
// compare les temps d'aller-retour et le trafic.
//
//	go run ./cmd/client -bots 4                    4 bots jouent ensemble (session créée par le 1er)
//	go run ./cmd/client -bots 3 -join K7QX         3 bots rejoignent la session K7QX
//	go run ./cmd/client -bots 4 -transport ws      la même chose en WebSocket

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"math/rand/v2"
	"os"
	"os/signal"
	"strings"
	"sync"
	"time"

	"stardust/internal/models"
)

var botNames = []string{"Bot-Vega", "Bot-Orion", "Bot-Lyra", "Bot-Nova", "Bot-Sirius", "Bot-Rigel", "Bot-Altair", "Bot-Deneb"}

const botPassword = "stardust-bot"

// botReport : bilan d'un bot pour le résumé final.
type botReport struct {
	name      string
	transport string
	scores    []int
	places    []string
	rtt       models.RTTStats
	msgsIn    int64
	msgsOut   int64
	bytesIn   int64
	bytesOut  int64
	err       string
}

// botCoord : le premier bot de chaque groupe de 4 crée la session et donne
// le code aux autres.
type botCoord struct {
	mu    sync.Mutex
	codes map[int]chan string
}

func (c *botCoord) ch(group int) chan string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.codes[group] == nil {
		c.codes[group] = make(chan string, 4)
	}
	return c.codes[group]
}

// runBots lance cfg.bots bots et affiche un résumé quand ils ont fini.
func runBots(cfg clientConfig) error {
	stop := make(chan struct{})
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	go func() { <-sig; close(stop) }()

	log.SetFlags(log.Ltime)
	mode := "créent leur propre session"
	switch {
	case cfg.join != "":
		mode = "rejoignent la session " + strings.ToUpper(cfg.join)
	case cfg.quick:
		mode = "font une partie rapide"
	}
	log.Printf("%d bot(s) en %s qui %s (Ctrl+C pour arrêter)", cfg.bots, strings.ToUpper(cfg.transport), mode)

	coord := &botCoord{codes: map[int]chan string{}}
	reports := make([]botReport, cfg.bots)
	var wg sync.WaitGroup
	for i := 0; i < cfg.bots; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			reports[i] = runBot(i, cfg, coord, stop)
		}(i)
		time.Sleep(150 * time.Millisecond)
	}
	wg.Wait()
	printBotSummary(cfg, reports)
	return nil
}

func runBot(i int, cfg clientConfig, coord *botCoord, stop <-chan struct{}) (rep botReport) {
	base := botNames[i%len(botNames)]
	if i >= len(botNames) {
		base += fmt.Sprint(i/len(botNames) + 1)
	}
	name, variant := base, 1
	rep = botReport{name: name, transport: cfg.transport}
	logf := func(format string, args ...any) {
		if !cfg.quiet {
			log.Printf("[%s] "+format, append([]any{name}, args...)...)
		}
	}

	conn, err := Dial(cfg.transport, cfg.host, cfg.tcpPort, cfg.httpPort)
	if err != nil {
		rep.err = err.Error()
		log.Printf("[%s] %v", name, err)
		return rep
	}
	defer func() {
		rep.name = name
		rep.rtt = conn.RTTStats()
		rep.msgsIn, rep.msgsOut, rep.bytesIn, rep.bytesOut = conn.Counters()
		conn.Close()
	}()
	conn.Send(models.MsgHello, models.HelloReq{Name: name, Password: botPassword, Client: "bot"})

	group, leader := i/4, i%4 == 0
	groupSize := min(4, cfg.bots-group*4)
	ownSessions := cfg.join == "" && !cfg.quick
	brain := &brain{rng: rand.New(rand.NewPCG(uint64(time.Now().UnixNano()), uint64(i)))}
	var game *gameView
	var myID int64
	lastCode, published, games := "", false, 0
	ai := time.NewTicker(100 * time.Millisecond)
	defer ai.Stop()

	enterLobby := func(first bool) {
		switch {
		case first && cfg.join != "":
			conn.Send(models.MsgJoinSession, models.JoinSessionReq{Code: strings.ToUpper(cfg.join)})
		case first && ownSessions && leader:
			conn.Send(models.MsgCreateSession, models.CreateSessionReq{MaxPlayers: groupSize})
		case first && ownSessions:
			go func() { // attend le code du chef de groupe
				select {
				case code := <-coord.ch(group):
					conn.Send(models.MsgJoinSession, models.JoinSessionReq{Code: code})
				case <-stop:
				case <-time.After(30 * time.Second):
					conn.Send(models.MsgQuickJoin, nil)
				}
			}()
		default:
			conn.Send(models.MsgQuickJoin, nil)
		}
	}

	for {
		select {
		case <-stop:
			return rep
		case <-conn.Done():
			rep.err = conn.Reason()
			return rep
		case <-ai.C:
			if game != nil && game.hasState {
				dx, dy, boost := brain.decide(game)
				brain.send(conn, dx, dy, boost)
			}
		case env := <-conn.In():
			switch env.Type {
			case models.MsgWelcome:
				var w models.Welcome
				_ = json.Unmarshal(env.Data, &w)
				myID = w.Player.ID
				logf("connecté en %s", strings.ToUpper(cfg.transport))
				enterLobby(true)
			case models.MsgSession:
				var s models.SessionInfo
				if json.Unmarshal(env.Data, &s) != nil {
					break
				}
				if s.Code != lastCode {
					lastCode = s.Code
					logf("dans la session %s « %s » (%d/%d)", s.Code, s.Name, len(s.Players), s.MaxPlayers)
				}
				if ownSessions && leader && !published && s.HostID == myID {
					published = true
					for k := 1; k < groupSize; k++ {
						coord.ch(group) <- s.Code
					}
				}
			case models.MsgGameStart:
				var s models.GameStart
				if json.Unmarshal(env.Data, &s) == nil {
					game = newGameView(s)
					brain.reset()
					logf("départ ! (%d astronautes)", len(s.Players))
				}
			case models.MsgState, models.MsgItems, models.MsgEvent, models.MsgEmote:
				if game != nil {
					if ev := game.apply(env); ev != nil {
						brain.onEvent(conn, ev, myID)
					}
				}
			case models.MsgGameOver:
				var o models.GameOver
				if json.Unmarshal(env.Data, &o) != nil {
					break
				}
				game = nil
				games++
				for _, r := range o.Results {
					if r.PlayerID == myID {
						rep.scores = append(rep.scores, r.Score)
						rep.places = append(rep.places, fmt.Sprintf("%d/%d", r.Place, len(o.Results)))
						logf("fin de partie : %d pts, %s sur %d (équipe %d/%d)", r.Score, ordinal(r.Place), len(o.Results), o.TeamScore, o.MissionGoal)
					}
				}
				if cfg.games > 0 && games >= cfg.games {
					return rep
				}
				time.AfterFunc(3*time.Second, func() { conn.Send(models.MsgQuickJoin, nil) })
			case models.MsgError:
				var e models.ErrorMsg
				_ = json.Unmarshal(env.Data, &e)
				switch e.Code {
				case "already_online", "wrong_password":
					// pseudo déjà utilisé par un autre bot (autre terminal) : on en essaie un autre
					if variant++; variant > 9 {
						rep.err = e.Message
						return rep
					}
					name = fmt.Sprintf("%s%d", base, variant)
					conn.Send(models.MsgHello, models.HelloReq{Name: name, Password: botPassword, Client: "bot"})
				case "session_not_found", "session_full", "session_started":
					log.Printf("[%s] %s", name, e.Message)
					rep.err = e.Message
					return rep
				default:
					logf("erreur : %s", e.Message)
				}
			}
		}
	}
}

// ordinal : 1er, 2e, 3e...
func ordinal(n int) string {
	if n == 1 {
		return "1er"
	}
	return fmt.Sprintf("%de", n)
}

func printBotSummary(cfg clientConfig, reports []botReport) {
	fmt.Println()
	fmt.Printf("Résumé des bots — transport %s\n", strings.ToUpper(cfg.transport))
	fmt.Println("  BOT           PARTIES  SCORES        PLACES   RTT moy.   RTT max   MSG REÇUS  MSG ENVOYÉS  OCTETS REÇUS")
	var sum float64
	n := 0
	for _, r := range reports {
		scores := strings.Trim(strings.Join(strings.Fields(fmt.Sprint(r.scores)), " "), "[]")
		fmt.Printf("  %-13s %7d  %-12s  %-7s  %6.2f ms  %6.2f ms  %9d  %11d  %10.1f Ko\n", r.name, len(r.scores), scores,
			strings.Join(r.places, " "), r.rtt.Avg, r.rtt.Max, r.msgsIn, r.msgsOut, float64(r.bytesIn)/1024)
		if r.err != "" {
			fmt.Printf("                ↳ %s\n", r.err)
		}
		if r.rtt.Samples > 0 {
			sum += r.rtt.Avg
			n++
		}
	}
	if n > 0 {
		fmt.Printf("  RTT moyen de tous les bots en %s : %.3f ms\n", strings.ToUpper(cfg.transport), sum/float64(n))
	}
	fmt.Println("  (comparaison complète : http://" + cfg.host + fmt.Sprintf(":%d/classement", cfg.httpPort) + " ou mongo/requetes.js)")
}

// ---- Intelligence artificielle ----------------------------------------------------

type vec struct{ x, y float64 }

func (a vec) add(b vec) vec      { return vec{a.x + b.x, a.y + b.y} }
func (a vec) sub(b vec) vec      { return vec{a.x - b.x, a.y - b.y} }
func (a vec) mul(k float64) vec  { return vec{a.x * k, a.y * k} }
func (a vec) dot(b vec) float64  { return a.x*b.x + a.y*b.y }
func (a vec) length() float64    { return math.Hypot(a.x, a.y) }
func (a vec) perp() vec          { return vec{-a.y, a.x} }
func (a vec) dist(b vec) float64 { return a.sub(b).length() }
func (a vec) unit() vec {
	if l := a.length(); l > 1e-9 {
		return vec{a.x / l, a.y / l}
	}
	return vec{}
}

type brain struct {
	rng       *rand.Rand
	dx, dy    float64
	boost     bool
	lastSent  time.Time
	wander    vec
	wanderEnd time.Time
}

func (b *brain) reset() { b.dx, b.dy, b.boost, b.lastSent = 0, 0, false, time.Time{} }

// send n'envoie la direction que si elle a changé (ou toutes les 1,5 s) : la
// direction est arrondie à 16 caps pour éviter d'inonder le réseau.
func (b *brain) send(conn *Conn, dx, dy float64, boost bool) {
	if dx != 0 || dy != 0 {
		a := math.Round(math.Atan2(dy, dx)/(math.Pi/8)) * (math.Pi / 8)
		dx, dy = math.Round(math.Cos(a)*1000)/1000, math.Round(math.Sin(a)*1000)/1000
	}
	if dx == b.dx && dy == b.dy && boost == b.boost && time.Since(b.lastSent) < 1500*time.Millisecond {
		return
	}
	b.dx, b.dy, b.boost, b.lastSent = dx, dy, boost, time.Now()
	conn.Send(models.MsgInput, models.InputReq{DX: dx, DY: dy, Boost: boost})
}

// onEvent : quelques messages rapides pour l'ambiance.
func (b *brain) onEvent(conn *Conn, ev *models.GameEvent, me int64) {
	switch {
	case ev.Kind == models.EvMission && b.rng.Float64() < 0.4:
		conn.Send(models.MsgEmote, models.EmoteReq{ID: 3})
	case ev.Kind == models.EvHit && ev.PlayerID == me && b.rng.Float64() < 0.3:
		conn.Send(models.MsgEmote, models.EmoteReq{ID: 2})
	case ev.Kind == models.EvComet && ev.PlayerID == me:
		conn.Send(models.MsgEmote, models.EmoteReq{ID: 3})
	}
}

// decide choisit la direction : aller chercher l'objet le plus rentable, ou
// rentrer à la station (soute pleine, oxygène bas, fin de partie), en évitant
// le trou noir et les météores.
func (b *brain) decide(g *gameView) (float64, float64, bool) {
	me := g.me()
	if me == nil || me.Gone || me.Stun > 0 {
		return 0, 0, false
	}
	st := &g.state
	pos, vel := vec{me.X, me.Y}, vec{me.VX, me.VY}
	hole := vec{st.Hole.X, st.Hole.Y}
	station := vec{g.start.Station.X, g.start.Station.Y}
	dSta := pos.dist(station)
	cargo := len(me.Cargo)
	full := cargo >= g.start.CargoMax

	needO2 := me.O2 < 22+dSta/140
	endSoon := cargo > 0 && st.Left < dSta/240+2.5

	var target vec
	best, found := 0.0, false
	for _, it := range g.items {
		p := vec{it.X, it.Y}
		d, hd := p.dist(pos), p.dist(hole)
		if hd < st.Hole.Core+40 {
			continue // trop près de l'horizon
		}
		var v float64
		switch it.Kind {
		case models.ItemDust:
			if full {
				continue
			}
			v = 10
		case models.ItemCrystal:
			if full || (it.TTL > 0 && it.TTL < d/250) {
				continue
			}
			v = 40
		case models.ItemOxygen:
			if me.O2 > 65 {
				continue
			}
			v = 30
		}
		if hd < 120 {
			v *= 0.6
		}
		if s := v / (d + 70); s > best {
			best, target, found = s, p, true
		}
	}
	for _, c := range st.Comets {
		p := vec{c.X, c.Y}
		d := p.dist(pos)
		if s := 100 / (d + 70) * 1.2; s > best {
			best, target, found = s, p.add(vec{c.VX, c.VY}.mul(d/300)), true
		}
	}

	goHome := full || needO2 || endSoon || (cargo >= 3 && best < 0.04)
	switch {
	case goHome:
		target = station
	case !found:
		if time.Now().After(b.wanderEnd) {
			b.wander = vec{100 + b.rng.Float64()*800, 80 + b.rng.Float64()*440}
			b.wanderEnd = time.Now().Add(3 * time.Second)
		}
		target = b.wander
	}

	// Vitesse voulue vers la cible, corrigée de la vitesse actuelle (inertie).
	to := target.sub(pos)
	dir := to.unit().mul(280).sub(vel).unit()

	// Éviter le trou noir.
	if away := pos.sub(hole); away.length() < 190 {
		dir = dir.add(away.unit().mul((1 - away.length()/190) * 3))
	}
	// Esquiver les météores : on calcule le point de passage le plus proche
	// dans la seconde qui vient, et on s'écarte perpendiculairement.
	for _, m := range st.Meteors {
		mp, mv := vec{m.X, m.Y}, vec{m.VX, m.VY}
		r, rv := mp.sub(pos), mv.sub(vel)
		vv := rv.dot(rv)
		if vv < 1 {
			continue
		}
		t := -r.dot(rv) / vv
		if t < 0 || t > 1.2 {
			continue
		}
		if r.add(rv.mul(t)).length() < m.R+13+22 {
			side := mv.unit().perp()
			if side.dot(pos.sub(mp)) < 0 {
				side = side.mul(-1)
			}
			dir = dir.add(side.mul(2.2))
		}
	}
	dir = dir.unit()
	boost := to.length() > 260 && me.O2 > 55 && !needO2
	return dir.x, dir.y, boost
}
