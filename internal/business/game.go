package business

// MOTEUR DE JEU de Stardust Crew.
//
// Le serveur fait autorité : les clients n'envoient que leur DIRECTION
// (message "input") ; c'est le serveur qui calcule les positions, les
// collisions, l'oxygène et les points. Un client modifié ne peut donc pas
// tricher sur son score.
//
// Règles :
//   - chaque astronaute a une soute de 5 places : poussière d'étoile (10 pts)
//     et cristaux de quasar (40 pts, apparaissent près du trou noir) ;
//   - les points ne comptent qu'une fois DÉPOSÉS à la station (zone d'amarrage) ;
//     soute pleine (5 objets) déposée d'un coup : ×1,5 ;
//   - l'oxygène baisse en permanence (plus vite en turbo) ; on le recharge à la
//     station ou avec les bulles d'O₂ ; à 0 : retour forcé à la station, soute
//     renversée et -15 pts ;
//   - un météore renverse la soute (les objets restent à ramasser... par tous) ;
//   - le trou noir tourne autour de la station et attire les astronautes
//     (sauf dans la zone d'amarrage, protégée) ; toucher son horizon = soute
//     perdue, retour à la station et -15 pts ;
//   - deux comètes dorées traversent la carte : +100 pts immédiats ;
//   - objectif d'équipe (4,5 pts/s par joueur) : si l'équipage dépose assez de
//     points, chacun gagne +100 pts de bonus en fin de partie ;
//   - les 20 dernières secondes : SUPERNOVA (trou noir plus grand et plus
//     fort, plus de météores, plus de cristaux).

import (
	"math"
	"math/rand/v2"
	"sort"
	"sync"
	"time"

	"stardust/internal/models"
)

// Constantes du monde (unités ≈ pixels du client web en taille réelle).
const (
	WorldW = 1000.0
	WorldH = 600.0

	stationX = WorldW / 2
	stationY = WorldH / 2
	stationR = 34.0
	dockR    = 62.0

	astroR        = 13.0  // rayon de collision (météores, trou noir)
	pickupReach   = 6.0   // les bras de l'astronaute : portée de ramassage en plus
	wallMargin    = 20.0  // distance minimale aux bords (le personnage reste visible)
	thrustAcc     = 430.0 // accélération du jetpack (unités/s²)
	boostAcc      = 720.0 // en turbo
	dragCoef      = 1.6   // frottement (la combinaison stabilise l'astronaute)
	maxSpeed      = 300.0
	maxBoostSpeed = 390.0
	absMaxSpeed   = 460.0 // près du trou noir, la gravité peut dépasser la vitesse max

	o2Max        = 100.0
	o2Drain      = 1.4  // %/s : environ 70 s d'autonomie
	o2BoostDrain = 4.5  // %/s supplémentaires en turbo
	o2Refill     = 45.0 // %/s amarré à la station
	o2Bubble     = 35.0
	o2Respawn    = 60.0

	CargoMax       = 5
	dustValue      = 10
	crystalValue   = 40
	cometValue     = 100
	fullCargoBonus = 1.5

	holeRange       = 240.0
	holeCore        = 24.0
	holeCoreNova    = 32.0
	holeG           = 820.0
	holeOrbitRX     = 350.0
	holeOrbitRY     = 205.0
	holeOrbitPeriod = 80.0 // secondes pour un tour complet autour de la station

	stunHit      = 1.2
	invHit       = 1.6
	stunHole     = 2.0
	stunAsphyxia = 2.5
	invRespawn   = 2.5
	penalty      = 15

	supernovaLast = 20.0
	MissionRate   = 4.5 // objectif d'équipe : 4,5 points par seconde et par joueur
	MissionBonus  = 100

	timelineStep = 10.0
)

// Participant : un joueur qui prend part à la partie.
type Participant struct {
	Client Client
	Slot   int
}

type astronaut struct {
	c         Client
	id        int64
	name      string
	slot      int
	transport string
	isBot     bool

	x, y, vx, vy float64
	inX, inY     float64
	boost        bool

	o2    float64
	cargo []byte // 'd' = poussière, 'c' = cristal
	score int

	stun, inv                   float64
	thrusting, boosting, docked bool
	gone                        bool
	rtt                         models.RTTStats

	dust, crystals, comets, bubbles, deposits, bestDeposit, hits, holes, asphyxias int
	dist                                                                           float64
}

type item struct {
	id   int
	kind string
	x, y float64
	ttl  float64 // 0 = permanent
}

type meteor struct {
	id                int
	x, y, vx, vy, rad float64
}

type comet struct {
	id            int
	x, y, vx, vy  float64
	alreadyCaught bool
}

// GameSetup : informations de la session transmises au moteur.
type GameSetup struct {
	SessionID string
	Code      string
	Name      string
	Duration  float64 // secondes
	TickRate  int
	Seed      uint64
}

// Game est l'état d'une partie. Toutes les méthodes publiques sont protégées
// par un verrou : la boucle de jeu et les entrées des joueurs (goroutines du
// réseau) y accèdent en même temps.
type Game struct {
	mu    sync.Mutex
	setup GameSetup
	rng   *rand.Rand

	t     float64
	tick  int
	phase string

	astros   []*astronaut
	byID     map[int64]*astronaut
	nPlayers int

	items      []*item
	itemsDirty bool
	meteors    []*meteor
	comets     []*comet
	nextID     int

	holeAngle, holeX, holeY, holeCoreR float64

	team, goal  int
	missionDone bool
	missionAt   float64

	dustTimer, o2Timer, crystalTimer, meteorTimer float64
	cometTimes                                    []float64

	pending     []models.GameEvent
	logs        []models.Event
	eventsCount int
	timeline    []models.TimelinePoint
	nextSample  float64
}

// NewGame prépare une partie : astronautes autour de la station, premiers objets.
func NewGame(setup GameSetup, participants []Participant) *Game {
	if setup.TickRate <= 0 {
		setup.TickRate = 20
	}
	g := &Game{
		setup:     setup,
		rng:       rand.New(rand.NewPCG(setup.Seed, setup.Seed^0x9e3779b97f4a7c15)),
		phase:     models.PhaseNormal,
		byID:      map[int64]*astronaut{},
		nPlayers:  len(participants),
		holeCoreR: holeCore,
	}
	g.holeAngle = g.rng.Float64() * 2 * math.Pi
	g.updateHole(0)
	g.goal = MissionGoal(setup.Duration, len(participants))

	for _, p := range participants {
		angle := float64(p.Slot)*math.Pi/2 + math.Pi/4
		a := &astronaut{
			c: p.Client, id: p.Client.PlayerID(), name: p.Client.PlayerName(), slot: p.Slot,
			transport: p.Client.Transport(), isBot: p.Client.IsBot(),
			x: stationX + math.Cos(angle)*85, y: stationY + math.Sin(angle)*85,
			o2: o2Max,
		}
		g.astros = append(g.astros, a)
		g.byID[a.id] = a
	}
	sort.Slice(g.astros, func(i, j int) bool { return g.astros[i].slot < g.astros[j].slot })

	// Objets de départ.
	for g.countKind(models.ItemDust) < g.dustTarget() {
		g.spawnDust()
	}
	for g.countKind(models.ItemOxygen) < g.o2Target() {
		g.spawnOxygen()
	}
	g.meteorTimer = 3.5 // quelques secondes de calme au départ
	g.crystalTimer = 6
	if setup.Duration >= 40 {
		g.cometTimes = []float64{setup.Duration * 0.45, setup.Duration * 0.8}
	} else {
		g.cometTimes = []float64{setup.Duration * 0.5}
	}
	g.itemsDirty = true
	g.sample()
	g.nextSample = timelineStep
	return g
}

// MissionGoal calcule l'objectif d'équipe (arrondi à 50) : 4,5 points par
// seconde et par joueur, soit 550 en solo et 2 150 à 4 pour une partie de 2 min.
func MissionGoal(duration float64, players int) int {
	return max(100, int(math.Round(MissionRate*duration*float64(players)/50))*50)
}

// ---- Accès depuis le gestionnaire de sessions ---------------------------------

// StartInfo renvoie le message game_start pour un joueur.
func (g *Game) StartInfo(you int64) models.GameStart {
	g.mu.Lock()
	defer g.mu.Unlock()
	info := models.GameStart{
		SessionID: g.setup.SessionID, Code: g.setup.Code, Name: g.setup.Name,
		Width: WorldW, Height: WorldH,
		Station:  models.Station{X: stationX, Y: stationY, R: stationR, Dock: dockR},
		Duration: g.setup.Duration, TickRate: g.setup.TickRate, Goal: g.goal, CargoMax: CargoMax,
		You: you,
	}
	for _, a := range g.astros {
		info.Players = append(info.Players, models.GamePlayer{ID: a.id, Name: a.name, Slot: a.slot,
			Transport: a.transport, IsBot: a.isBot})
	}
	return info
}

// SetInput enregistre la direction voulue par un joueur.
func (g *Game) SetInput(playerID int64, dx, dy float64, boost bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if a, ok := g.byID[playerID]; ok && !a.gone {
		a.inX, a.inY, a.boost = dx, dy, boost
	}
}

// RemovePlayer retire un joueur qui quitte la partie (ou se déconnecte). Son
// score est conservé et enregistré avec la mention « parti avant la fin ».
func (g *Game) RemovePlayer(playerID int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	a, ok := g.byID[playerID]
	if !ok || a.gone {
		return
	}
	a.gone = true
	a.rtt = a.c.RTTStats()
	a.cargo = nil
	a.inX, a.inY = 0, 0
	g.emit(models.GameEvent{Kind: models.EvPlayerLeft, PlayerID: a.id, Name: a.name, X: a.x, Y: a.y}, nil)
}

// ActiveCount renvoie le nombre de joueurs encore en jeu.
func (g *Game) ActiveCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for _, a := range g.astros {
		if !a.gone {
			n++
		}
	}
	return n
}

// Over indique si le temps est écoulé.
func (g *Game) Over() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.t >= g.setup.Duration
}

// TickOutput : ce qu'un tick produit (à diffuser et à journaliser).
type TickOutput struct {
	State  models.StateMsg
	Items  *models.ItemsMsg // nil si les objets n'ont pas changé
	Events []models.GameEvent
	Logs   []models.Event
}

// Step fait avancer la simulation de dt secondes et renvoie le résultat du tick.
func (g *Game) Step(dt float64) TickOutput {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.t < g.setup.Duration {
		g.step(dt)
	}
	out := TickOutput{State: g.snapshot(), Events: g.pending, Logs: g.logs}
	if g.itemsDirty {
		out.Items = g.itemsMsg()
		g.itemsDirty = false
	}
	g.pending, g.logs = nil, nil
	return out
}

// Items renvoie la liste complète des objets.
func (g *Game) Items() *models.ItemsMsg {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.itemsMsg()
}

// ---- Simulation ----------------------------------------------------------------

func (g *Game) step(dt float64) {
	g.t += dt
	g.tick++

	if g.phase == models.PhaseNormal && g.setup.Duration-g.t <= g.supernovaWindow() {
		g.phase = models.PhaseSupernova
		g.emit(models.GameEvent{Kind: models.EvSupernova, X: g.holeX, Y: g.holeY}, nil)
	}
	g.updateHole(dt)

	gMul := 1.0
	if g.phase == models.PhaseSupernova {
		gMul = 1.35
	}
	for _, a := range g.astros {
		if !a.gone {
			g.stepAstronaut(a, dt, gMul)
		}
	}
	g.moveHazards(dt)
	g.ageItems(dt)
	g.spawn(dt)

	if g.t >= g.nextSample {
		g.sample()
		g.nextSample += timelineStep
	}
}

func (g *Game) supernovaWindow() float64 {
	return math.Min(supernovaLast, g.setup.Duration*0.2)
}

// updateHole : le trou noir décrit une ellipse autour de la station.
func (g *Game) updateHole(dt float64) {
	g.holeAngle += 2 * math.Pi * dt / holeOrbitPeriod
	g.holeX = stationX + holeOrbitRX*math.Cos(g.holeAngle)
	g.holeY = stationY + holeOrbitRY*math.Sin(g.holeAngle)
	target := holeCore
	if g.phase == models.PhaseSupernova {
		target = holeCoreNova
	}
	g.holeCoreR += (target - g.holeCoreR) * math.Min(1, dt*1.5)
}

func (g *Game) stepAstronaut(a *astronaut, dt, gMul float64) {
	// 1) Poussée du jetpack (sauf si étourdi).
	var ax, ay float64
	a.thrusting, a.boosting = false, false
	if a.stun > 0 {
		a.stun = math.Max(0, a.stun-dt)
	} else if math.Hypot(a.inX, a.inY) > 0.01 {
		power := thrustAcc
		if a.boost && a.o2 > 5 {
			power, a.boosting = boostAcc, true
		}
		ax, ay = a.inX*power, a.inY*power
		a.thrusting = true
	}

	// 2) Gravité du trou noir : d'autant plus forte qu'on est proche. La zone
	//    d'amarrage de la station est protégée (bouclier anti-gravité).
	hx, hy := g.holeX-a.x, g.holeY-a.y
	hd := math.Hypot(hx, hy)
	shielded := math.Hypot(a.x-stationX, a.y-stationY) < dockR
	if hd < holeRange && hd > 1 && !shielded {
		f := holeG * gMul * math.Pow(1-hd/holeRange, 1.6)
		ax += hx / hd * f
		ay += hy / hd * f
	}

	// 3) Intégration (Euler semi-implicite) avec frottement.
	a.vx += (ax - dragCoef*a.vx) * dt
	a.vy += (ay - dragCoef*a.vy) * dt
	limit := maxSpeed
	if a.boosting {
		limit = maxBoostSpeed
	}
	if hd < holeRange {
		limit = absMaxSpeed
	}
	if sp := math.Hypot(a.vx, a.vy); sp > limit {
		a.vx, a.vy = a.vx/sp*limit, a.vy/sp*limit
	}
	nx, ny := a.x+a.vx*dt, a.y+a.vy*dt
	a.dist += math.Hypot(nx-a.x, ny-a.y)
	a.x, a.y = nx, ny

	// 4) Bords de la carte : rebond amorti.
	if a.x < wallMargin {
		a.x, a.vx = wallMargin, math.Abs(a.vx)*0.5
	} else if a.x > WorldW-wallMargin {
		a.x, a.vx = WorldW-wallMargin, -math.Abs(a.vx)*0.5
	}
	if a.y < wallMargin {
		a.y, a.vy = wallMargin, math.Abs(a.vy)*0.5
	} else if a.y > WorldH-wallMargin {
		a.y, a.vy = WorldH-wallMargin, -math.Abs(a.vy)*0.5
	}

	// 5) Oxygène et station.
	drain := o2Drain
	if a.boosting {
		drain += o2BoostDrain
	}
	a.o2 -= drain * dt
	a.docked = math.Hypot(a.x-stationX, a.y-stationY) < dockR
	if a.docked {
		a.o2 += o2Refill * dt
		if len(a.cargo) > 0 {
			g.deposit(a)
		}
	}
	a.o2 = math.Min(o2Max, a.o2)
	if a.inv > 0 {
		a.inv = math.Max(0, a.inv-dt)
	}

	// 6) Ramassage des objets.
	kept := g.items[:0]
	for _, it := range g.items {
		if math.Hypot(it.x-a.x, it.y-a.y) < astroR+pickupReach+itemRadius(it.kind) && g.collect(a, it) {
			g.itemsDirty = true
			continue
		}
		kept = append(kept, it)
	}
	g.items = kept

	// 7) Comètes dorées.
	for _, c := range g.comets {
		if !c.alreadyCaught && math.Hypot(c.x-a.x, c.y-a.y) < astroR+pickupReach+14 {
			c.alreadyCaught = true
			a.score += cometValue
			g.team += cometValue
			a.comets++
			g.emit(models.GameEvent{Kind: models.EvComet, PlayerID: a.id, Name: a.name, Value: cometValue, X: c.x, Y: c.y},
				map[string]any{"points": cometValue})
			g.checkMission()
		}
	}

	// 8) Dangers.
	if a.inv <= 0 {
		for _, m := range g.meteors {
			if math.Hypot(m.x-a.x, m.y-a.y) < astroR+m.rad {
				g.hitByMeteor(a, m)
				break
			}
		}
	}
	if math.Hypot(g.holeX-a.x, g.holeY-a.y) < g.holeCoreR+astroR*0.4 {
		g.swallow(a)
	} else if a.o2 <= 0 {
		g.asphyxia(a)
	}
}

func itemRadius(kind string) float64 {
	switch kind {
	case models.ItemCrystal:
		return 10
	case models.ItemOxygen:
		return 11
	default:
		return 8
	}
}

// collect : ramasser un objet. Renvoie false si la soute est pleine.
func (g *Game) collect(a *astronaut, it *item) bool {
	switch it.kind {
	case models.ItemOxygen:
		a.o2 = math.Min(o2Max, a.o2+o2Bubble)
		a.bubbles++
		g.emit(models.GameEvent{Kind: models.EvBubble, PlayerID: a.id, Name: a.name, Item: it.kind, X: it.x, Y: it.y}, nil)
		return true
	case models.ItemDust, models.ItemCrystal:
		if len(a.cargo) >= CargoMax {
			return false
		}
		if it.kind == models.ItemCrystal {
			a.cargo = append(a.cargo, 'c')
			a.crystals++
		} else {
			a.cargo = append(a.cargo, 'd')
			a.dust++
		}
		g.emit(models.GameEvent{Kind: models.EvCollect, PlayerID: a.id, Name: a.name, Item: it.kind,
			Count: len(a.cargo), X: it.x, Y: it.y}, map[string]any{"item": it.kind, "cargo": len(a.cargo)})
		return true
	}
	return false
}

// deposit : la soute est vidée à la station, les points sont marqués.
func (g *Game) deposit(a *astronaut) {
	n, pts := len(a.cargo), 0
	for _, c := range a.cargo {
		if c == 'c' {
			pts += crystalValue
		} else {
			pts += dustValue
		}
	}
	full := n >= CargoMax
	if full {
		pts = int(math.Round(float64(pts) * fullCargoBonus))
	}
	a.score += pts
	g.team += pts
	a.deposits++
	a.bestDeposit = max(a.bestDeposit, pts)
	a.cargo = a.cargo[:0]
	g.emit(models.GameEvent{Kind: models.EvDeposit, PlayerID: a.id, Name: a.name, Value: pts, Count: n, X: a.x, Y: a.y},
		map[string]any{"points": pts, "items": n, "full": full})
	g.checkMission()
}

func (g *Game) checkMission() {
	if !g.missionDone && g.team >= g.goal {
		g.missionDone, g.missionAt = true, g.t
		g.emit(models.GameEvent{Kind: models.EvMission, Value: g.team, X: stationX, Y: stationY},
			map[string]any{"team": g.team, "goal": g.goal})
	}
}

// spill : la soute se renverse, les objets flottent autour de l'astronaute
// (n'importe qui peut les ramasser pendant 18 s).
func (g *Game) spill(a *astronaut) int {
	n := len(a.cargo)
	for _, c := range a.cargo {
		kind := models.ItemDust
		if c == 'c' {
			kind = models.ItemCrystal
		}
		ang := g.rng.Float64() * 2 * math.Pi
		r := 24 + g.rng.Float64()*26
		g.addItem(kind, clampF(a.x+math.Cos(ang)*r, 12, WorldW-12), clampF(a.y+math.Sin(ang)*r, 12, WorldH-12), 18)
	}
	a.cargo = a.cargo[:0]
	return n
}

func (g *Game) hitByMeteor(a *astronaut, m *meteor) {
	a.stun, a.inv = stunHit, invHit
	a.vx += m.vx * 0.9
	a.vy += m.vy * 0.9
	a.hits++
	n := g.spill(a)
	g.emit(models.GameEvent{Kind: models.EvHit, PlayerID: a.id, Name: a.name, Count: n, X: a.x, Y: a.y},
		map[string]any{"spilled": n})
}

func (g *Game) swallow(a *astronaut) {
	lost := len(a.cargo)
	a.cargo = a.cargo[:0]
	a.score = max(0, a.score-penalty)
	a.holes++
	g.emit(models.GameEvent{Kind: models.EvBlackHole, PlayerID: a.id, Name: a.name, Count: lost, Value: -penalty, X: a.x, Y: a.y},
		map[string]any{"lost": lost})
	g.respawn(a, stunHole)
}

func (g *Game) asphyxia(a *astronaut) {
	n := g.spill(a)
	a.score = max(0, a.score-penalty)
	a.asphyxias++
	g.emit(models.GameEvent{Kind: models.EvAsphyxia, PlayerID: a.id, Name: a.name, Count: n, Value: -penalty, X: a.x, Y: a.y},
		map[string]any{"spilled": n})
	g.respawn(a, stunAsphyxia)
	a.o2 = o2Respawn
}

// respawn : l'équipe de secours ramène l'astronaute à la station.
func (g *Game) respawn(a *astronaut, stun float64) {
	ang := g.rng.Float64() * 2 * math.Pi
	a.x, a.y = stationX+math.Cos(ang)*44, stationY+math.Sin(ang)*44
	a.vx, a.vy = 0, 0
	a.stun, a.inv = stun, invRespawn
}

// moveHazards déplace météores et comètes et retire ceux qui sortent.
func (g *Game) moveHazards(dt float64) {
	const margin = 80.0
	out := func(x, y float64) bool {
		return x < -margin || x > WorldW+margin || y < -margin || y > WorldH+margin
	}
	ms := g.meteors[:0]
	for _, m := range g.meteors {
		m.x += m.vx * dt
		m.y += m.vy * dt
		if !out(m.x, m.y) {
			ms = append(ms, m)
		}
	}
	g.meteors = ms
	cs := g.comets[:0]
	for _, c := range g.comets {
		c.x += c.vx * dt
		c.y += c.vy * dt
		if !c.alreadyCaught && !out(c.x, c.y) {
			cs = append(cs, c)
		}
	}
	g.comets = cs
}

// ageItems fait vieillir les objets temporaires (cristaux, objets renversés).
func (g *Game) ageItems(dt float64) {
	kept := g.items[:0]
	for _, it := range g.items {
		if it.ttl > 0 {
			it.ttl -= dt
			if it.ttl <= 0 {
				g.itemsDirty = true
				continue
			}
		}
		kept = append(kept, it)
	}
	g.items = kept
}

// ---- Apparitions ------------------------------------------------------------

func (g *Game) dustTarget() int { return 14 + 4*g.nPlayers }
func (g *Game) o2Target() int   { return 2 + g.nPlayers/2 }

func (g *Game) countKind(kind string) int {
	n := 0
	for _, it := range g.items {
		if it.kind == kind {
			n++
		}
	}
	return n
}

func (g *Game) addItem(kind string, x, y, ttl float64) {
	g.nextID++
	g.items = append(g.items, &item{id: g.nextID, kind: kind, x: x, y: y, ttl: ttl})
	g.itemsDirty = true
}

// randomPoint tire un point de la carte qui respecte les distances minimales
// à la station et au trou noir.
func (g *Game) randomPoint(minStation, minHole float64) (float64, float64) {
	var x, y float64
	for try := 0; try < 12; try++ {
		x = 30 + g.rng.Float64()*(WorldW-60)
		y = 30 + g.rng.Float64()*(WorldH-60)
		if math.Hypot(x-stationX, y-stationY) >= minStation && math.Hypot(x-g.holeX, y-g.holeY) >= minHole {
			break
		}
	}
	return x, y
}

func (g *Game) spawnDust() {
	x, y := g.randomPoint(dockR+30, g.holeCoreR+40)
	g.addItem(models.ItemDust, x, y, 0)
}

func (g *Game) spawnOxygen() {
	x, y := g.randomPoint(170, g.holeCoreR+60)
	g.addItem(models.ItemOxygen, x, y, 0)
}

func (g *Game) spawnCrystal() {
	ang := g.rng.Float64() * 2 * math.Pi
	r := 95 + g.rng.Float64()*60
	x := clampF(g.holeX+math.Cos(ang)*r, 20, WorldW-20)
	y := clampF(g.holeY+math.Sin(ang)*r, 20, WorldH-20)
	g.addItem(models.ItemCrystal, x, y, 14)
	g.emit(models.GameEvent{Kind: models.EvCrystalSpawn, Item: models.ItemCrystal, X: x, Y: y}, nil)
}

func (g *Game) spawnMeteor() {
	var x, y float64
	switch g.rng.IntN(4) {
	case 0:
		x, y = -30, g.rng.Float64()*WorldH
	case 1:
		x, y = WorldW+30, g.rng.Float64()*WorldH
	case 2:
		x, y = g.rng.Float64()*WorldW, -30
	default:
		x, y = g.rng.Float64()*WorldW, WorldH+30
	}
	tx := 150 + g.rng.Float64()*(WorldW-300)
	ty := 100 + g.rng.Float64()*(WorldH-200)
	speed := 150 + g.rng.Float64()*80
	if g.phase == models.PhaseSupernova {
		speed *= 1.25
	}
	d := math.Hypot(tx-x, ty-y)
	g.nextID++
	g.meteors = append(g.meteors, &meteor{id: g.nextID, x: x, y: y, vx: (tx - x) / d * speed, vy: (ty - y) / d * speed,
		rad: 10 + g.rng.Float64()*7})
}

func (g *Game) spawnComet() {
	fromLeft := g.rng.IntN(2) == 0
	x, tx := -40.0, WorldW+40
	if !fromLeft {
		x, tx = WorldW+40, -40
	}
	y := 80 + g.rng.Float64()*(WorldH-160)
	ty := 80 + g.rng.Float64()*(WorldH-160)
	d := math.Hypot(tx-x, ty-y)
	g.nextID++
	c := &comet{id: g.nextID, x: x, y: y, vx: (tx - x) / d * 150, vy: (ty - y) / d * 150}
	g.comets = append(g.comets, c)
	g.emit(models.GameEvent{Kind: models.EvCometSpawn, X: x, Y: y, Value: cometValue}, nil)
}

func (g *Game) spawn(dt float64) {
	nova := g.phase == models.PhaseSupernova

	if g.dustTimer -= dt; g.dustTimer <= 0 {
		if g.countKind(models.ItemDust) < g.dustTarget() {
			g.spawnDust()
		}
		g.dustTimer = 0.35
	}
	if g.o2Timer -= dt; g.o2Timer <= 0 {
		if g.countKind(models.ItemOxygen) < g.o2Target() {
			g.spawnOxygen()
		}
		g.o2Timer = 2.5
	}
	if g.crystalTimer -= dt; g.crystalTimer <= 0 {
		if g.countKind(models.ItemCrystal) < 2 {
			g.spawnCrystal()
		}
		g.crystalTimer = 9
		if nova {
			g.crystalTimer = 5
		}
	}
	if g.meteorTimer -= dt; g.meteorTimer <= 0 {
		if len(g.meteors) < 8 {
			g.spawnMeteor()
		}
		if nova {
			g.meteorTimer = 0.7 + g.rng.Float64()*0.5
		} else {
			g.meteorTimer = 1.6 + g.rng.Float64()*1.2
		}
	}
	if len(g.cometTimes) > 0 && g.t >= g.cometTimes[0] {
		g.cometTimes = g.cometTimes[1:]
		g.spawnComet()
	}
}

// ---- Messages, journal et résultats ---------------------------------------------

// emit ajoute un évènement à diffuser aux joueurs et, si data != nil ou si
// l'évènement est important, au journal MongoDB.
func (g *Game) emit(ev models.GameEvent, data map[string]any) {
	ev.X, ev.Y = round1(ev.X), round1(ev.Y)
	g.pending = append(g.pending, ev)
	if data == nil {
		data = map[string]any{}
	}
	if ev.Item != "" {
		data["item"] = ev.Item
	}
	data["x"], data["y"] = ev.X, ev.Y
	g.logs = append(g.logs, models.Event{
		SessionID: g.setup.SessionID, Code: g.setup.Code, Type: ev.Kind,
		PlayerID: ev.PlayerID, Player: ev.Name, T: round1(g.t), At: time.Now().UTC(), Data: data,
	})
	g.eventsCount++
}

func (g *Game) snapshot() models.StateMsg {
	st := models.StateMsg{
		Tick: g.tick, T: round1(g.t), Left: round1(math.Max(0, g.setup.Duration-g.t)),
		Team: g.team, Goal: g.goal, Mission: g.missionDone, Phase: g.phase,
		Players: make([]models.PlayerState, 0, len(g.astros)),
		Meteors: make([]models.MeteorState, 0, len(g.meteors)),
		Comets:  make([]models.CometState, 0, len(g.comets)),
		Hole:    models.HoleState{X: round1(g.holeX), Y: round1(g.holeY), Core: round1(g.holeCoreR), Range: holeRange},
	}
	for _, a := range g.astros {
		ps := models.PlayerState{ID: a.id, Score: a.score, Gone: a.gone}
		if !a.gone {
			ps.X, ps.Y, ps.VX, ps.VY = round1(a.x), round1(a.y), round1(a.vx), round1(a.vy)
			ps.O2 = round1(a.o2)
			ps.Cargo = string(a.cargo)
			ps.Stun, ps.Inv = round1(a.stun), round1(a.inv)
			ps.Thrust, ps.Boost, ps.Docked = a.thrusting, a.boosting, a.docked
			ps.RTT = round1(a.c.RTT())
		}
		st.Players = append(st.Players, ps)
	}
	for _, m := range g.meteors {
		st.Meteors = append(st.Meteors, models.MeteorState{ID: m.id, X: round1(m.x), Y: round1(m.y),
			VX: round1(m.vx), VY: round1(m.vy), R: round1(m.rad)})
	}
	for _, c := range g.comets {
		st.Comets = append(st.Comets, models.CometState{ID: c.id, X: round1(c.x), Y: round1(c.y), VX: round1(c.vx), VY: round1(c.vy)})
	}
	return st
}

func (g *Game) itemsMsg() *models.ItemsMsg {
	msg := &models.ItemsMsg{Items: make([]models.ItemState, 0, len(g.items))}
	for _, it := range g.items {
		msg.Items = append(msg.Items, models.ItemState{ID: it.id, Kind: it.kind, X: round1(it.x), Y: round1(it.y), TTL: round1(it.ttl)})
	}
	return msg
}

// sample mémorise les scores (courbe d'évolution du rapport MongoDB).
func (g *Game) sample() {
	p := models.TimelinePoint{T: round1(g.t), Team: g.team, Scores: map[string]int{}}
	for _, a := range g.astros {
		p.Scores[a.name] = a.score
	}
	g.timeline = append(g.timeline, p)
}

// GameResults est le bilan brut d'une partie.
type GameResults struct {
	Players     []models.PlayerResult
	Team        int
	Goal        int
	MissionOK   bool
	MissionAt   float64
	Timeline    []models.TimelinePoint
	EventsCount int
	Played      float64 // durée réellement jouée (s)
}

// Results calcule le bilan final : bonus de mission, classement de la
// session, gagnant (il faut au moins 2 joueurs et un score > 0 pour « gagner »).
func (g *Game) Results() GameResults {
	g.mu.Lock()
	defer g.mu.Unlock()
	if last := g.timeline[len(g.timeline)-1]; last.T < round1(g.t) {
		g.sample()
	}
	active := 0
	for _, a := range g.astros {
		if !a.gone {
			active++
		}
	}
	var results []models.PlayerResult
	for _, a := range g.astros {
		r := models.PlayerResult{
			PlayerID: a.id, Name: a.name, Slot: a.slot, Transport: a.transport, IsBot: a.isBot,
			Score: a.score, LeftEarly: a.gone,
			Dust: a.dust, Crystals: a.crystals, Comets: a.comets, Bubbles: a.bubbles,
			Deposits: a.deposits, BestDeposit: a.bestDeposit, Hits: a.hits, BlackHoles: a.holes,
			Asphyxias: a.asphyxias, Distance: math.Round(a.dist), RTT: a.rtt,
		}
		if !a.gone {
			r.RTT = a.c.RTTStats()
			if g.missionDone {
				r.MissionBonus = MissionBonus
				r.Score += MissionBonus
			}
		}
		results = append(results, r)
	}
	sort.SliceStable(results, func(i, j int) bool {
		a, b := results[i], results[j]
		if a.LeftEarly != b.LeftEarly {
			return !a.LeftEarly // les joueurs partis sont classés après
		}
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		if a.Crystals != b.Crystals {
			return a.Crystals > b.Crystals
		}
		if a.Dust != b.Dust {
			return a.Dust > b.Dust
		}
		return a.Slot < b.Slot
	})
	for i := range results {
		results[i].Place = i + 1
	}
	if active >= 2 && len(results) > 0 && !results[0].LeftEarly && results[0].Score > 0 {
		results[0].Won = true
	}
	return GameResults{
		Players: results, Team: g.team, Goal: g.goal, MissionOK: g.missionDone, MissionAt: round1(g.missionAt),
		Timeline: g.timeline, EventsCount: g.eventsCount, Played: round1(math.Min(g.t, g.setup.Duration)),
	}
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

func clampF(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }
