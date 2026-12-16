package business

// GESTION DES SESSIONS (1 à 4 joueurs).
//
//	create_session ──► session « waiting » (code à 4 caractères, le créateur est l'hôte)
//	join_session   ──► on entre avec le code (refusé si pleine ou déjà lancée)
//	quick_join     ──► la session ouverte la plus remplie, sinon une nouvelle
//	start_session  ──► l'hôte lance : compte à rebours 3 s puis partie
//	                   (départ automatique dès que la session est pleine ;
//	                    une session de 1 joueur démarre donc tout de suite)
//	leave_session  ──► en attente : l'hôte passe au joueur suivant ;
//	                   en jeu : l'astronaute disparaît, son score est gardé.
//
// Chaque partie tourne dans sa propre goroutine (runSession) à 20 ticks/s.

import (
	"context"
	"crypto/rand"
	"fmt"
	"log"
	mrand "math/rand/v2"
	"sort"
	"sync"
	"time"

	"stardust/internal/dao"
	"stardust/internal/models"
)

// Client est ce que la couche métier connaît d'un joueur connecté.
// Le contrôleur l'implémente (une instance par connexion).
type Client interface {
	PlayerID() int64
	PlayerName() string
	Transport() string // "tcp" ou "ws"
	IsBot() bool
	RTT() float64 // dernier aller-retour mesuré (ms)
	RTTStats() models.RTTStats
	Send(msgType string, data any)
}

// GameConfig : réglages des parties.
type GameConfig struct {
	Duration  time.Duration
	TickRate  int
	Countdown int // secondes
}

// SessionManager gère toutes les sessions du serveur.
type SessionManager struct {
	store  *dao.Store
	events *EventLogger
	scores *ScoreService
	cfg    GameConfig

	mu        sync.Mutex
	sessions  map[string]*Session // id → session
	byCode    map[string]*Session // code → session
	ofPlayer  map[int64]*Session  // joueur → sa session
	lobby     map[int64]Client    // joueurs connectés qui ne sont dans aucune session
	lastEmote map[int64]time.Time
	closing   bool

	wg     sync.WaitGroup // goroutines de partie (pour l'arrêt propre)
	stopCh chan struct{}
}

// Session est une session de jeu. Ses champs modifiables sont protégés par
// SessionManager.mu.
type Session struct {
	ID         string
	Code       string
	Name       string
	MaxPlayers int
	CreatedAt  time.Time

	status    models.SessionStatus
	hostID    int64
	members   []*member
	startedAt time.Time
	game      *Game
	stop      chan struct{}
	stopOnce  sync.Once
}

type member struct {
	c        Client
	slot     int
	joinedAt time.Time
}

// NewSessionManager crée le gestionnaire et lance la mise à jour des salles
// d'attente (ping des joueurs rafraîchi chaque seconde).
func NewSessionManager(store *dao.Store, events *EventLogger, scores *ScoreService, cfg GameConfig) *SessionManager {
	if cfg.TickRate <= 0 {
		cfg.TickRate = 20
	}
	if cfg.Duration <= 0 {
		cfg.Duration = 120 * time.Second
	}
	if cfg.Countdown < 0 {
		cfg.Countdown = 0
	}
	m := &SessionManager{
		store: store, events: events, scores: scores, cfg: cfg,
		sessions: map[string]*Session{}, byCode: map[string]*Session{},
		ofPlayer: map[int64]*Session{}, lobby: map[int64]Client{}, lastEmote: map[int64]time.Time{},
		stopCh: make(chan struct{}),
	}
	go m.roomTicker()
	return m
}

// Config renvoie la configuration des parties.
func (m *SessionManager) Config() GameConfig { return m.cfg }

// ---- Lobby -------------------------------------------------------------------

// Register ajoute un joueur qui vient de se connecter au lobby.
func (m *SessionManager) Register(c Client) {
	m.mu.Lock()
	m.lobby[c.PlayerID()] = c
	list := m.listLocked()
	m.mu.Unlock()
	c.Send(models.MsgSessions, models.SessionsMsg{Sessions: list})
}

// Unregister retire un joueur déconnecté (il quitte aussi sa session).
func (m *SessionManager) Unregister(c Client) {
	m.mu.Lock()
	if cur, ok := m.lobby[c.PlayerID()]; ok && cur == c {
		delete(m.lobby, c.PlayerID())
	}
	m.mu.Unlock()
	_ = m.leave(c, "disconnect", false)
}

// List renvoie les sessions en cours (ouvertes d'abord).
func (m *SessionManager) List() []models.SessionInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.listLocked()
}

func (m *SessionManager) listLocked() []models.SessionInfo {
	out := make([]models.SessionInfo, 0, len(m.sessions))
	for _, s := range m.sessions {
		out = append(out, m.infoLocked(s))
	}
	order := map[models.SessionStatus]int{models.StatusWaiting: 0, models.StatusCountdown: 1, models.StatusPlaying: 2}
	sort.Slice(out, func(i, j int) bool {
		if order[out[i].Status] != order[out[j].Status] {
			return order[out[i].Status] < order[out[j].Status]
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out
}

func (m *SessionManager) infoLocked(s *Session) models.SessionInfo {
	info := models.SessionInfo{ID: s.ID, Code: s.Code, Name: s.Name, Status: s.status, HostID: s.hostID,
		MaxPlayers: s.MaxPlayers, CreatedAt: s.CreatedAt, Players: make([]models.SessionPlayer, 0, len(s.members))}
	for _, mb := range s.members {
		if mb.c.PlayerID() == s.hostID {
			info.HostName = mb.c.PlayerName()
		}
		info.Players = append(info.Players, models.SessionPlayer{
			ID: mb.c.PlayerID(), Name: mb.c.PlayerName(), Slot: mb.slot, Transport: mb.c.Transport(),
			RTT: round1(mb.c.RTT()), IsBot: mb.c.IsBot(), Host: mb.c.PlayerID() == s.hostID,
		})
	}
	return info
}

// pushLobby envoie la liste des sessions à tous les joueurs du lobby.
func (m *SessionManager) pushLobby() {
	m.mu.Lock()
	msg := models.SessionsMsg{Sessions: m.listLocked()}
	targets := make([]Client, 0, len(m.lobby))
	for _, c := range m.lobby {
		targets = append(targets, c)
	}
	m.mu.Unlock()
	for _, c := range targets {
		c.Send(models.MsgSessions, msg)
	}
}

// pushSession envoie l'état d'une session à ses membres.
func (m *SessionManager) pushSession(s *Session) {
	m.mu.Lock()
	info := m.infoLocked(s)
	targets := s.clientsLocked()
	m.mu.Unlock()
	for _, c := range targets {
		c.Send(models.MsgSession, info)
	}
}

// roomTicker rafraîchit chaque seconde les salles d'attente (ping des joueurs).
func (m *SessionManager) roomTicker() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-m.stopCh:
			return
		case <-t.C:
			m.mu.Lock()
			var waiting []*Session
			for _, s := range m.sessions {
				if s.status == models.StatusWaiting {
					waiting = append(waiting, s)
				}
			}
			m.mu.Unlock()
			for _, s := range waiting {
				m.pushSession(s)
			}
		}
	}
}

func (s *Session) clientsLocked() []Client {
	out := make([]Client, len(s.members))
	for i, mb := range s.members {
		out[i] = mb.c
	}
	return out
}

func broadcast(targets []Client, msgType string, data any) {
	for _, c := range targets {
		c.Send(msgType, data)
	}
}

// ---- Création / entrée / sortie -----------------------------------------------

// Création : noms de missions tirés au hasard.
var stars = []string{"Andromède", "Orion", "Cassiopée", "Pégase", "Lyra", "Vega", "Sirius", "Altaïr",
	"Antarès", "Rigel", "Céphée", "Draco", "Hydra", "Phoenix", "Polaris", "Kepler", "Hubble", "Apollo",
	"Aldébaran", "Callisto", "Europa", "Titan", "Nébula", "Zénith"}

const codeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789" // sans I, O, 0, 1 (faciles à confondre)

func (m *SessionManager) newCodeLocked() string {
	for {
		b := make([]byte, 4)
		for i := range b {
			b[i] = codeAlphabet[mrand.IntN(len(codeAlphabet))]
		}
		if _, used := m.byCode[string(b)]; !used {
			return string(b)
		}
	}
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40 // version 4
	b[8] = b[8]&0x3f | 0x80 // variante RFC 4122
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func freeSlot(s *Session) int {
	used := map[int]bool{}
	for _, mb := range s.members {
		used[mb.slot] = true
	}
	for i := 0; i < models.MaxPlayers; i++ {
		if !used[i] {
			return i
		}
	}
	return len(s.members)
}

func (m *SessionManager) log(s *Session, typ string, c Client, data map[string]any) {
	ev := models.Event{SessionID: s.ID, Code: s.Code, Type: typ, Data: data}
	if c != nil {
		ev.PlayerID, ev.Player = c.PlayerID(), c.PlayerName()
	}
	m.events.Log(ev)
}

func dbCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 4*time.Second)
}

// Create crée une session dont le joueur devient l'hôte.
func (m *SessionManager) Create(c Client, name string, maxPlayers int) (models.SessionInfo, error) {
	if maxPlayers < models.MinPlayers || maxPlayers > models.MaxPlayers {
		maxPlayers = models.MaxPlayers
	}
	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		return models.SessionInfo{}, ErrShuttingDown
	}
	if _, in := m.ofPlayer[c.PlayerID()]; in {
		m.mu.Unlock()
		return models.SessionInfo{}, ErrAlreadyInSession
	}
	if name == "" {
		name = fmt.Sprintf("Mission %s-%d", stars[mrand.IntN(len(stars))], 1+mrand.IntN(99))
	}
	s := &Session{ID: newUUID(), Code: m.newCodeLocked(), Name: name, MaxPlayers: maxPlayers,
		CreatedAt: time.Now().UTC(), status: models.StatusWaiting, hostID: c.PlayerID(), stop: make(chan struct{})}
	s.members = []*member{{c: c, slot: 0, joinedAt: time.Now()}}
	m.sessions[s.ID], m.byCode[s.Code], m.ofPlayer[c.PlayerID()] = s, s, s
	delete(m.lobby, c.PlayerID())
	info := m.infoLocked(s)
	m.mu.Unlock()

	// Persistance MySQL (si la base ne répond pas, la ligne sera créée en fin de partie).
	ctx, cancel := dbCtx()
	if err := m.store.Sessions.CreateSession(ctx, models.SessionRecord{ID: s.ID, Code: s.Code, Name: s.Name,
		HostID: c.PlayerID(), MaxPlayers: maxPlayers, CreatedAt: s.CreatedAt}); err != nil {
		log.Printf("[mysql] session %s non enregistrée : %v", s.Code, err)
	}
	cancel()
	m.log(s, "session_created", c, map[string]any{"maxPlayers": maxPlayers, "name": name, "transport": c.Transport()})
	log.Printf("[session] %s « %s » créée par %s (%s, %d place(s))", s.Code, s.Name, c.PlayerName(), c.Transport(), maxPlayers)

	c.Send(models.MsgSession, info)
	m.pushLobby()
	if maxPlayers == 1 {
		m.beginCountdown(s) // session solo : départ immédiat
	}
	return info, nil
}

// Join fait entrer le joueur dans la session qui porte ce code.
func (m *SessionManager) Join(c Client, code string) (models.SessionInfo, error) {
	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		return models.SessionInfo{}, ErrShuttingDown
	}
	s, ok := m.byCode[code]
	if !ok {
		m.mu.Unlock()
		return models.SessionInfo{}, ErrSessionNotFound
	}
	if cur, in := m.ofPlayer[c.PlayerID()]; in {
		m.mu.Unlock()
		if cur == s {
			return m.Info(s), nil
		}
		return models.SessionInfo{}, ErrAlreadyInSession
	}
	if s.status != models.StatusWaiting {
		m.mu.Unlock()
		return models.SessionInfo{}, ErrSessionStarted
	}
	if len(s.members) >= s.MaxPlayers {
		m.mu.Unlock()
		return models.SessionInfo{}, ErrSessionFull
	}
	s.members = append(s.members, &member{c: c, slot: freeSlot(s), joinedAt: time.Now()})
	m.ofPlayer[c.PlayerID()] = s
	delete(m.lobby, c.PlayerID())
	full := len(s.members) >= s.MaxPlayers
	info := m.infoLocked(s)
	m.mu.Unlock()

	m.log(s, "player_joined", c, map[string]any{"transport": c.Transport(), "players": len(info.Players)})
	log.Printf("[session] %s : %s entre (%s) — %d/%d", s.Code, c.PlayerName(), c.Transport(), len(info.Players), s.MaxPlayers)
	m.pushSession(s)
	m.pushLobby()
	if full {
		m.beginCountdown(s) // session pleine : départ automatique
	}
	return info, nil
}

// QuickJoin rejoint la session ouverte la plus remplie, ou en crée une.
func (m *SessionManager) QuickJoin(c Client) (models.SessionInfo, error) {
	for attempt := 0; attempt < 3; attempt++ {
		m.mu.Lock()
		var best *Session
		for _, s := range m.sessions {
			if s.status != models.StatusWaiting || len(s.members) >= s.MaxPlayers {
				continue
			}
			if best == nil || len(s.members) > len(best.members) ||
				(len(s.members) == len(best.members) && s.CreatedAt.Before(best.CreatedAt)) {
				best = s
			}
		}
		m.mu.Unlock()
		if best == nil {
			return m.Create(c, "", models.MaxPlayers)
		}
		info, err := m.Join(c, best.Code)
		if err == ErrSessionFull || err == ErrSessionStarted || err == ErrSessionNotFound {
			continue // quelqu'un a pris la dernière place entre-temps : on réessaie
		}
		return info, err
	}
	return m.Create(c, "", models.MaxPlayers)
}

// Info renvoie l'état d'une session.
func (m *SessionManager) Info(s *Session) models.SessionInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.infoLocked(s)
}

// Leave fait quitter sa session au joueur.
func (m *SessionManager) Leave(c Client) error { return m.leave(c, "leave", true) }

func (m *SessionManager) leave(c Client, reason string, backToLobby bool) error {
	m.mu.Lock()
	s, ok := m.ofPlayer[c.PlayerID()]
	if !ok {
		m.mu.Unlock()
		return ErrNotInSession
	}
	idx := -1
	for i, mb := range s.members {
		if mb.c == c {
			idx = i
		}
	}
	if idx < 0 { // une autre connexion du même joueur est dans la session
		m.mu.Unlock()
		return ErrNotInSession
	}
	s.members = append(s.members[:idx], s.members[idx+1:]...)
	delete(m.ofPlayer, c.PlayerID())
	if backToLobby {
		m.lobby[c.PlayerID()] = c
	}
	status, game := s.status, s.game
	aborted, newHost := false, ""
	if status == models.StatusWaiting || status == models.StatusCountdown {
		if len(s.members) == 0 {
			s.status = models.StatusAborted
			aborted = true
			delete(m.sessions, s.ID)
			delete(m.byCode, s.Code)
		} else if s.hostID == c.PlayerID() {
			s.hostID = s.members[0].c.PlayerID()
			newHost = s.members[0].c.PlayerName()
		}
	}
	m.mu.Unlock()

	if game != nil {
		game.RemovePlayer(c.PlayerID()) // en pleine partie : l'astronaute disparaît
	}
	m.log(s, "player_left", c, map[string]any{"reason": reason, "status": string(status)})
	log.Printf("[session] %s : %s part (%s)", s.Code, c.PlayerName(), reason)
	if newHost != "" {
		m.log(s, "host_changed", nil, map[string]any{"host": newHost})
	}
	if aborted {
		ctx, cancel := dbCtx()
		if err := m.store.Sessions.AbortSession(ctx, s.ID, time.Now()); err != nil {
			log.Printf("[mysql] session %s : %v", s.Code, err)
		}
		cancel()
		log.Printf("[session] %s abandonnée (plus personne)", s.Code)
	} else if status != models.StatusPlaying {
		m.pushSession(s)
	}
	if backToLobby {
		c.Send(models.MsgLeft, models.LeftMsg{Reason: reason})
	}
	m.pushLobby()
	return nil
}

// Start : l'hôte lance la partie.
func (m *SessionManager) Start(c Client) error {
	m.mu.Lock()
	s, ok := m.ofPlayer[c.PlayerID()]
	switch {
	case !ok:
		m.mu.Unlock()
		return ErrNotInSession
	case s.hostID != c.PlayerID():
		m.mu.Unlock()
		return ErrNotHost
	case s.status != models.StatusWaiting:
		m.mu.Unlock()
		return ErrNotWaiting
	}
	m.mu.Unlock()
	m.beginCountdown(s)
	return nil
}

// beginCountdown passe la session en compte à rebours et lance sa goroutine.
func (m *SessionManager) beginCountdown(s *Session) {
	m.mu.Lock()
	if s.status != models.StatusWaiting || m.closing {
		m.mu.Unlock()
		return
	}
	s.status = models.StatusCountdown
	m.wg.Add(1)
	m.mu.Unlock()
	m.pushSession(s)
	m.pushLobby()
	go m.runSession(s)
}

// Input transmet la direction d'un joueur au moteur de sa partie.
func (m *SessionManager) Input(c Client, dx, dy float64, boost bool) {
	m.mu.Lock()
	s := m.ofPlayer[c.PlayerID()]
	var g *Game
	if s != nil {
		g = s.game
	}
	m.mu.Unlock()
	if g != nil {
		g.SetInput(c.PlayerID(), dx, dy, boost)
	}
}

// Emote diffuse un message rapide aux membres de la session (1 toutes les 1,5 s).
func (m *SessionManager) Emote(c Client, id int) {
	m.mu.Lock()
	s := m.ofPlayer[c.PlayerID()]
	if s == nil || time.Since(m.lastEmote[c.PlayerID()]) < 1500*time.Millisecond {
		m.mu.Unlock()
		return
	}
	m.lastEmote[c.PlayerID()] = time.Now()
	targets := s.clientsLocked()
	m.mu.Unlock()
	broadcast(targets, models.MsgEmote, models.EmoteMsg{PlayerID: c.PlayerID(), ID: id})
}

// Counts renvoie le nombre de sessions par état et de joueurs dans le lobby.
func (m *SessionManager) Counts() (waiting, playing, inLobby int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.sessions {
		if s.status == models.StatusWaiting {
			waiting++
		} else {
			playing++
		}
	}
	return waiting, playing, len(m.lobby)
}

// ---- Déroulement d'une partie ------------------------------------------------

func (m *SessionManager) runSession(s *Session) {
	defer m.wg.Done()

	// 1) Compte à rebours.
	for i := m.cfg.Countdown; i > 0; i-- {
		m.mu.Lock()
		if s.status != models.StatusCountdown {
			m.mu.Unlock()
			return // tout le monde est parti
		}
		targets := s.clientsLocked()
		m.mu.Unlock()
		broadcast(targets, models.MsgCountdown, models.CountdownMsg{Seconds: i})
		select {
		case <-time.After(time.Second):
		case <-s.stop:
			m.abort(s)
			return
		}
	}

	// 2) Départ : les membres présents deviennent les astronautes.
	m.mu.Lock()
	if s.status != models.StatusCountdown || len(s.members) == 0 {
		m.mu.Unlock()
		return
	}
	s.status = models.StatusPlaying
	s.startedAt = time.Now().UTC()
	parts := make([]Participant, len(s.members))
	for i, mb := range s.members {
		parts[i] = Participant{Client: mb.c, Slot: mb.slot}
	}
	g := NewGame(GameSetup{SessionID: s.ID, Code: s.Code, Name: s.Name, Duration: m.cfg.Duration.Seconds(),
		TickRate: m.cfg.TickRate, Seed: mrand.Uint64()}, parts)
	s.game = g
	hostID := s.hostID
	m.mu.Unlock()

	ctx, cancel := dbCtx()
	if err := m.store.Sessions.StartSession(ctx, s.ID, s.startedAt, len(parts)); err != nil {
		log.Printf("[mysql] début de la session %s non enregistré : %v", s.Code, err)
	}
	cancel()
	names, transports := make([]string, len(parts)), map[string]int{}
	for i, p := range parts {
		names[i] = p.Client.PlayerName()
		transports[p.Client.Transport()]++
	}
	m.log(s, "session_started", nil, map[string]any{"players": names, "transports": transports})
	log.Printf("[session] %s : DÉPART avec %v", s.Code, names)
	m.pushLobby()

	items := g.Items()
	for _, p := range parts {
		p.Client.Send(models.MsgGameStart, g.StartInfo(p.Client.PlayerID()))
		p.Client.Send(models.MsgItems, items)
	}

	// 3) Boucle de jeu à tickRate images par seconde.
	dt := 1.0 / float64(m.cfg.TickRate)
	ticker := time.NewTicker(time.Second / time.Duration(m.cfg.TickRate))
	reason := ""
	for reason == "" {
		select {
		case <-ticker.C:
			out := g.Step(dt)
			m.mu.Lock()
			targets := s.clientsLocked()
			m.mu.Unlock()
			if out.Items != nil {
				broadcast(targets, models.MsgItems, out.Items)
			}
			for _, ev := range out.Events {
				broadcast(targets, models.MsgEvent, ev)
			}
			broadcast(targets, models.MsgState, out.State)
			for _, ev := range out.Logs {
				m.events.Log(ev)
			}
			if g.Over() {
				reason = "time_up"
			} else if g.ActiveCount() == 0 {
				reason = "all_left"
			}
		case <-s.stop:
			reason = "server_stop"
		}
	}
	ticker.Stop()

	// 4) Fin de partie : résultats, enregistrement, retour au lobby.
	gr := g.Results()
	res := &models.SessionResult{
		SessionID: s.ID, Code: s.Code, Name: s.Name, HostID: hostID, MaxPlayers: s.MaxPlayers,
		CreatedAt: s.CreatedAt, StartedAt: s.startedAt, EndedAt: time.Now().UTC(), Duration: gr.Played,
		EndReason: reason, MissionGoal: gr.Goal, TeamScore: gr.Team, MissionSuccess: gr.MissionOK,
		MissionAt: gr.MissionAt, Players: gr.Players, Timeline: gr.Timeline, EventsCount: gr.EventsCount,
	}
	saveCtx, saveCancel := context.WithTimeout(context.Background(), 10*time.Second)
	err := m.scores.Save(saveCtx, res)
	saveCancel()
	if err != nil {
		log.Printf("[mysql] résultats de la session %s NON enregistrés : %v", s.Code, err)
	}
	summary := make([]map[string]any, len(res.Players))
	for i, p := range res.Players {
		summary[i] = map[string]any{"player": p.Name, "score": p.Score, "place": p.Place, "transport": p.Transport}
	}
	m.log(s, "session_finished", nil, map[string]any{"reason": reason, "team": gr.Team, "goal": gr.Goal,
		"mission": gr.MissionOK, "results": summary})
	log.Printf("[session] %s terminée (%s) — équipe %d/%d", s.Code, reason, gr.Team, gr.Goal)

	over := models.GameOver{SessionID: s.ID, Code: s.Code, Name: s.Name, Reason: reason, Duration: gr.Played,
		MissionGoal: gr.Goal, TeamScore: gr.Team, MissionSuccess: gr.MissionOK, Results: res.Players, Saved: err == nil}

	m.mu.Lock()
	s.status = models.StatusFinished
	targets := s.clientsLocked()
	for _, mb := range s.members {
		delete(m.ofPlayer, mb.c.PlayerID())
		if !m.closing {
			m.lobby[mb.c.PlayerID()] = mb.c
		}
	}
	s.members = nil
	delete(m.sessions, s.ID)
	delete(m.byCode, s.Code)
	m.mu.Unlock()

	broadcast(targets, models.MsgGameOver, over)
	m.pushLobby()
}

// abort annule une session pendant le compte à rebours (arrêt du serveur).
func (m *SessionManager) abort(s *Session) {
	m.mu.Lock()
	s.status = models.StatusAborted
	for _, mb := range s.members {
		delete(m.ofPlayer, mb.c.PlayerID())
	}
	s.members = nil
	delete(m.sessions, s.ID)
	delete(m.byCode, s.Code)
	m.mu.Unlock()
	ctx, cancel := dbCtx()
	_ = m.store.Sessions.AbortSession(ctx, s.ID, time.Now())
	cancel()
}

// Shutdown arrête proprement : les parties en cours se terminent et sont
// enregistrées (raison "server_stop"), les sessions en attente sont annulées.
func (m *SessionManager) Shutdown(ctx context.Context) {
	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		return
	}
	m.closing = true
	close(m.stopCh)
	var waiting []*Session
	for _, s := range m.sessions {
		if s.status == models.StatusWaiting {
			waiting = append(waiting, s)
		} else {
			s.stopOnce.Do(func() { close(s.stop) })
		}
	}
	m.mu.Unlock()
	for _, s := range waiting {
		m.abort(s)
	}
	done := make(chan struct{})
	go func() { m.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
		log.Printf("[session] arrêt : des parties n'ont pas fini de s'enregistrer")
	}
}
