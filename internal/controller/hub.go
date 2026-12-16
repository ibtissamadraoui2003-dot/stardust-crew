// Package controller est la couche CONTRÔLEUR : pour chaque message reçu (déjà
// découpé par la couche transport), elle appelle la couche parsing puis le bon
// service métier, et renvoie la réponse. Elle sert aussi l'API REST (rest.go).
//
//	transport (TCP / WebSocket) ─► controller ─► parsing ─► business ─► dao
package controller

import (
	"context"
	"errors"
	"log"
	"math"
	"sync"
	"time"

	"stardust/internal/business"
	"stardust/internal/dao"
	"stardust/internal/models"
	"stardust/internal/parsing"
	"stardust/internal/transport"
)

// Services regroupe les services métier utilisés par le contrôleur.
type Services struct {
	Auth     *business.AuthService
	Sessions *business.SessionManager
	Ranking  *business.RankingService
	History  *business.HistoryService
	Network  *business.NetworkService
	Events   *business.EventLogger
	Store    *dao.Store // uniquement pour l'état de santé des bases (/api/health)
}

// Hub reçoit toutes les connexions, quel que soit leur transport.
type Hub struct {
	svc       Services
	info      models.ServerInfo
	startedAt time.Time

	mu     sync.Mutex
	conns  map[*Client]struct{} // toutes les connexions ouvertes
	online map[int64]*Client    // joueurs connectés (une connexion par compte)
}

// NewHub crée le contrôleur.
func NewHub(svc Services, info models.ServerInfo) *Hub {
	return &Hub{svc: svc, info: info, startedAt: time.Now(),
		conns: map[*Client]struct{}{}, online: map[int64]*Client{}}
}

// Open est appelé par la couche transport pour chaque nouvelle connexion.
func (h *Hub) Open(conn transport.Conn) transport.ConnHandler {
	c := &Client{hub: h, conn: conn, tokens: inputBurst, lastRefill: time.Now()}
	h.mu.Lock()
	h.conns[c] = struct{}{}
	h.mu.Unlock()
	return c
}

// Online renvoie le nombre de connexions et de joueurs connectés, par transport.
func (h *Hub) Online() (conns int, players map[string]int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	players = map[string]int{transport.TCP: 0, transport.WebSocket: 0}
	for _, c := range h.online {
		players[c.conn.Transport()]++
	}
	return len(h.conns), players
}

// ---- Client : une connexion (implémente business.Client) --------------------

const (
	inputRate  = 60.0 // messages "input" par seconde autorisés...
	inputBurst = 30.0 // ...avec une rafale de 30
)

// Client représente une connexion et le joueur qui l'utilise.
type Client struct {
	hub  *Hub
	conn transport.Conn

	mu      sync.Mutex
	player  *models.Player
	kind    string // terminal, web, bot
	lastRTT float64
	rttSum  float64
	rttN    int
	rttMin  float64
	rttMax  float64

	tokens     float64 // limiteur de débit des messages "input"
	lastRefill time.Time
	replaced   bool
}

// PlayerID renvoie l'identifiant du joueur (0 avant la connexion).
func (c *Client) PlayerID() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.player == nil {
		return 0
	}
	return c.player.ID
}

// PlayerName renvoie le pseudo du joueur.
func (c *Client) PlayerName() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.player == nil {
		return ""
	}
	return c.player.Name
}

// Transport renvoie "tcp" ou "ws".
func (c *Client) Transport() string { return c.conn.Transport() }

// IsBot indique si le client est un bot.
func (c *Client) IsBot() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.kind == "bot"
}

// RTT renvoie le dernier aller-retour mesuré par le client (ms).
func (c *Client) RTT() float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastRTT
}

// RTTStats renvoie les statistiques de ping de la connexion.
func (c *Client) RTTStats() models.RTTStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.rttN == 0 {
		return models.RTTStats{}
	}
	r2 := func(v float64) float64 { return math.Round(v*100) / 100 }
	return models.RTTStats{Avg: r2(c.rttSum / float64(c.rttN)), Min: r2(c.rttMin), Max: r2(c.rttMax), Samples: c.rttN}
}

// Send encode un message (couche parsing) et le confie au transport.
func (c *Client) Send(msgType string, data any) {
	b, err := parsing.Encode(msgType, data)
	if err != nil {
		log.Printf("[controller] encodage de %q impossible : %v", msgType, err)
		return
	}
	c.conn.SendRaw(b)
}

func (c *Client) loggedIn() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.player != nil
}

func (c *Client) recordRTT(v float64) {
	if v <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastRTT = v
	if c.rttN == 0 || v < c.rttMin {
		c.rttMin = v
	}
	c.rttMax = math.Max(c.rttMax, v)
	c.rttSum += v
	c.rttN++
}

// allowInput applique le limiteur de débit (seau à jetons).
func (c *Client) allowInput() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	c.tokens = math.Min(inputBurst, c.tokens+now.Sub(c.lastRefill).Seconds()*inputRate)
	c.lastRefill = now
	if c.tokens < 1 {
		return false
	}
	c.tokens--
	return true
}

// sendError renvoie une erreur au client avec un code stable.
func (c *Client) sendError(err error) {
	var pe *parsing.Error
	var be *business.Error
	msg := models.ErrorMsg{Code: "internal", Message: "erreur interne du serveur"}
	switch {
	case errors.As(err, &pe):
		msg = models.ErrorMsg{Code: pe.Code, Message: pe.Message}
	case errors.As(err, &be):
		msg = models.ErrorMsg{Code: be.Code, Message: be.Message}
	default:
		log.Printf("[controller] erreur : %v", err)
	}
	c.Send(models.MsgError, msg)
}

func ctx5s() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 5*time.Second)
}

// Message traite un message reçu : parsing, puis appel du service métier.
func (c *Client) Message(raw []byte) {
	typ, req, err := parsing.Decode(raw)
	if err != nil {
		c.sendError(err)
		return
	}
	svc := c.hub.svc

	switch typ {
	case models.MsgPing: // autorisé avant la connexion (mesure du réseau)
		r := req.(*models.PingReq)
		c.recordRTT(r.RTT)
		c.Send(models.MsgPong, models.Pong{ID: r.ID, T: r.T, Server: time.Now().UnixMilli()})
		return
	case models.MsgBye:
		c.conn.Close()
		return
	case models.MsgHello:
		c.hello(req.(*models.HelloReq))
		return
	}

	if !c.loggedIn() {
		c.sendError(&business.Error{Code: "not_logged_in", Message: "connecte-toi d'abord (message hello)"})
		return
	}

	switch typ {
	case models.MsgListSessions:
		c.Send(models.MsgSessions, models.SessionsMsg{Sessions: svc.Sessions.List()})
	case models.MsgCreateSession:
		r := req.(*models.CreateSessionReq)
		if _, err := svc.Sessions.Create(c, r.Name, r.MaxPlayers); err != nil {
			c.sendError(err)
		}
	case models.MsgJoinSession:
		if _, err := svc.Sessions.Join(c, req.(*models.JoinSessionReq).Code); err != nil {
			c.sendError(err)
		}
	case models.MsgQuickJoin:
		if _, err := svc.Sessions.QuickJoin(c); err != nil {
			c.sendError(err)
		}
	case models.MsgLeaveSession:
		if err := svc.Sessions.Leave(c); err != nil {
			c.sendError(err)
		}
	case models.MsgStartSession:
		if err := svc.Sessions.Start(c); err != nil {
			c.sendError(err)
		}
	case models.MsgInput:
		if c.allowInput() {
			r := req.(*models.InputReq)
			svc.Sessions.Input(c, r.DX, r.DY, r.Boost)
		}
	case models.MsgEmote:
		svc.Sessions.Emote(c, req.(*models.EmoteReq).ID)
	case models.MsgRanking:
		r := req.(*models.RankingReq)
		c.sendRanking(r.By, r.Limit)
	}
}

// hello : connexion (et inscription automatique) du joueur.
func (c *Client) hello(r *models.HelloReq) {
	if c.loggedIn() {
		c.sendError(&business.Error{Code: "already_logged_in", Message: "tu es déjà connecté"})
		return
	}
	ctx, cancel := ctx5s()
	p, created, err := c.hub.svc.Auth.Login(ctx, r.Name, r.Password, r.Client == "bot")
	cancel()
	if err != nil {
		c.sendError(err)
		return
	}

	// Un compte = une connexion : la nouvelle remplace l'ancienne (reconnexion
	// après une coupure). Exception : un bot déjà en ligne est refusé, pour que
	// deux terminaux de bots ne se « volent » pas leurs pseudos.
	c.hub.mu.Lock()
	old := c.hub.online[p.ID]
	if old != nil && old != c && r.Client == "bot" {
		c.hub.mu.Unlock()
		c.sendError(&business.Error{Code: "already_online", Message: "ce bot est déjà connecté"})
		return
	}
	c.hub.online[p.ID] = c
	c.hub.mu.Unlock()
	if old != nil && old != c {
		old.kick()
	}

	c.mu.Lock()
	c.player, c.kind = p, r.Client
	c.mu.Unlock()

	c.Send(models.MsgWelcome, models.Welcome{Player: *p, Created: created, Transport: c.conn.Transport(), Server: c.hub.info})
	c.hub.svc.Sessions.Register(c)
	verb := "connecté"
	if created {
		verb = "inscrit et connecté"
	}
	log.Printf("[%s] %s %s (%s, %s)", c.conn.Transport(), p.Name, verb, r.Client, c.conn.RemoteAddr())
}

// kick ferme une connexion remplacée par une connexion plus récente du même compte.
func (c *Client) kick() {
	c.mu.Lock()
	c.replaced = true
	c.mu.Unlock()
	c.Send(models.MsgError, models.ErrorMsg{Code: "replaced", Message: "ce compte vient de se connecter depuis un autre client"})
	c.hub.svc.Sessions.Unregister(c)
	time.AfterFunc(200*time.Millisecond, c.conn.Close) // laisse le temps au message de partir
}

func (c *Client) sendRanking(by string, limit int) {
	ctx, cancel := ctx5s()
	defer cancel()
	rows, err := c.hub.svc.Ranking.Top(ctx, by, limit)
	if err != nil {
		log.Printf("[controller] classement : %v", err)
		c.sendError(business.ErrStorage)
		return
	}
	you, _ := c.hub.svc.Ranking.Player(ctx, c.PlayerID(), by)
	c.Send(models.MsgRanking, models.RankingMsg{By: by, Rows: rows, You: you})
}

// Closed est appelé par le transport quand la connexion se ferme.
func (c *Client) Closed() {
	c.mu.Lock()
	p, kind, replaced := c.player, c.kind, c.replaced
	c.mu.Unlock()

	c.hub.mu.Lock()
	delete(c.hub.conns, c)
	if p != nil && c.hub.online[p.ID] == c {
		delete(c.hub.online, p.ID)
	}
	c.hub.mu.Unlock()

	if p == nil {
		return
	}
	if !replaced {
		c.hub.svc.Sessions.Unregister(c)
	}
	st := c.conn.Stats()
	now := time.Now()
	c.hub.svc.Network.RecordConnection(models.ConnectionLog{
		Transport: c.conn.Transport(), Remote: c.conn.RemoteAddr(), Client: kind, PlayerID: p.ID, Player: p.Name,
		ConnectedAt: st.ConnectedAt.UTC(), DisconnectedAt: now.UTC(),
		DurationS: math.Round(now.Sub(st.ConnectedAt).Seconds()*10) / 10,
		MsgsIn:    st.MsgsIn, MsgsOut: st.MsgsOut, BytesIn: st.BytesIn, BytesOut: st.BytesOut,
		RTT: c.RTTStats(),
	})
	log.Printf("[%s] %s déconnecté (%d messages reçus, %d envoyés)", c.conn.Transport(), p.Name, st.MsgsIn, st.MsgsOut)
}
