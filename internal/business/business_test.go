package business

import (
	"context"
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"stardust/internal/dao"
	"stardust/internal/models"
)

// fakeClient joue le rôle d'une connexion : il garde les messages reçus.
type fakeClient struct {
	id        int64
	name      string
	transport string

	mu   sync.Mutex
	msgs []string
	over *models.GameOver
}

func (f *fakeClient) PlayerID() int64    { return f.id }
func (f *fakeClient) PlayerName() string { return f.name }
func (f *fakeClient) Transport() string  { return f.transport }
func (f *fakeClient) IsBot() bool        { return false }
func (f *fakeClient) RTT() float64       { return 1.5 }
func (f *fakeClient) RTTStats() models.RTTStats {
	return models.RTTStats{Avg: 1.5, Min: 1, Max: 2, Samples: 3}
}
func (f *fakeClient) Send(t string, d any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.msgs = append(f.msgs, t)
	if o, ok := d.(models.GameOver); ok {
		f.over = &o
	}
}

func (f *fakeClient) gameOver() *models.GameOver {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.over
}

// ---- Moteur de jeu ------------------------------------------------------------

func newTestGame(n int) (*Game, []*fakeClient) {
	var parts []Participant
	var clients []*fakeClient
	for i := 0; i < n; i++ {
		c := &fakeClient{id: int64(i + 1), name: []string{"Ibtissam", "Aya", "Majda", "Nova"}[i], transport: "tcp"}
		clients = append(clients, c)
		parts = append(parts, Participant{Client: c, Slot: i})
	}
	g := NewGame(GameSetup{SessionID: "s", Code: "TEST", Name: "Test", Duration: 120, TickRate: 20, Seed: 42}, parts)
	g.items, g.meteors = nil, nil
	g.holeAngle = 0 // trou noir à droite de la station, loin des tests
	return g, clients
}

func TestDepositFullCargoBonus(t *testing.T) {
	g, _ := newTestGame(1)
	a := g.astros[0]
	a.x, a.y, a.cargo = stationX, stationY+20, []byte("ddddd")
	g.step(0.05)
	if a.score != 75 || g.team != 75 { // 5 × 10 × 1,5
		t.Fatalf("soute pleine : score %d, équipe %d (attendu 75)", a.score, g.team)
	}
	a.cargo = []byte("dc")
	g.step(0.05)
	if a.score != 125 || len(a.cargo) != 0 { // + 10 + 40
		t.Fatalf("dépôt partiel : score %d (attendu 125)", a.score)
	}
}

func TestMeteorSpillsCargo(t *testing.T) {
	g, _ := newTestGame(1)
	a := g.astros[0]
	a.x, a.y, a.cargo = 200, 150, []byte("ddc")
	g.meteors = []*meteor{{id: 99, x: 200, y: 150, vx: 100, rad: 12}}
	g.step(0.05)
	if a.hits != 1 || len(a.cargo) != 0 || a.stun <= 0 {
		t.Fatalf("météore : hits=%d soute=%q stun=%.1f", a.hits, a.cargo, a.stun)
	}
	spilled := 0
	for _, it := range g.items {
		if it.ttl > 17 {
			spilled++
		}
	}
	if spilled != 3 {
		t.Fatalf("3 objets doivent flotter après le choc, trouvé %d", spilled)
	}
}

func TestAsphyxiaSendsBackToStation(t *testing.T) {
	g, _ := newTestGame(1)
	a := g.astros[0]
	a.x, a.y, a.o2, a.score = 150, 120, 0.01, 40
	g.step(0.05)
	if a.asphyxias != 1 || a.score != 25 || a.o2 != o2Respawn {
		t.Fatalf("asphyxie : n=%d score=%d o2=%.0f", a.asphyxias, a.score, a.o2)
	}
	if d := (a.x-stationX)*(a.x-stationX) + (a.y-stationY)*(a.y-stationY); d > dockR*dockR {
		t.Fatal("l'astronaute doit être ramené à la station")
	}
}

func TestStationShieldsFromBlackHole(t *testing.T) {
	g, _ := newTestGame(2)
	g.holeAngle = math.Pi / 2 // trou noir sous la station : (500, 505)
	docked, outside := g.astros[0], g.astros[1]
	docked.x, docked.y = stationX, stationY+40        // dans la zone d'amarrage
	outside.x, outside.y = stationX+150, stationY+150 // hors de la zone, près du trou noir
	for i := 0; i < 20; i++ {
		g.step(0.05)
	}
	if math.Abs(docked.y-(stationY+40)) > 0.5 {
		t.Fatalf("la zone d'amarrage doit protéger de la gravité (y = %.1f)", docked.y)
	}
	if outside.y <= stationY+150 && outside.holes == 0 {
		t.Fatal("hors de la zone d'amarrage, le trou noir doit attirer l'astronaute")
	}
}

func TestResultsAndMission(t *testing.T) {
	g, _ := newTestGame(2)
	g.astros[0].score, g.astros[1].score = 120, 300
	g.team, g.missionDone = g.goal, true
	r := g.Results()
	if r.Players[0].Name != "Aya" || !r.Players[0].Won || r.Players[0].Score != 400 || r.Players[1].Place != 2 {
		t.Fatalf("résultats inattendus : %+v", r.Players)
	}
	if MissionGoal(120, 1) != 550 || MissionGoal(120, 4) != 2150 {
		t.Fatalf("objectif : solo %d, à 4 %d", MissionGoal(120, 1), MissionGoal(120, 4))
	}
}

// ---- Sessions (1 à 4 joueurs) -------------------------------------------------

func newManager(t *testing.T, d time.Duration) (*SessionManager, *dao.Store, func(name string) *fakeClient) {
	store := dao.NewMemoryStore()
	ev := NewEventLogger(store.Events)
	m := NewSessionManager(store, ev, NewScoreService(store), GameConfig{Duration: d, TickRate: 20, Countdown: 0})
	t.Cleanup(func() { m.Shutdown(context.Background()); ev.Close() })
	mk := func(name string) *fakeClient {
		p, err := store.Players.CreatePlayer(context.Background(), name, HashPassword("secret"), false)
		if err != nil {
			t.Fatal(err)
		}
		c := &fakeClient{id: p.ID, name: name, transport: "ws"}
		m.Register(c)
		return c
	}
	return m, store, mk
}

func TestSessionRules(t *testing.T) {
	m, _, mk := newManager(t, time.Minute)
	a, b, c := mk("Ibtissam"), mk("Aya"), mk("Majda")

	info, err := m.Create(a, "", 3)
	if err != nil || info.MaxPlayers != 3 || len(info.Code) != 4 || info.HostID != a.id {
		t.Fatalf("création : %+v %v", info, err)
	}
	if _, err := m.Create(a, "", 2); !errors.Is(err, ErrAlreadyInSession) {
		t.Fatalf("un joueur ne peut pas être dans deux sessions : %v", err)
	}
	if _, err := m.Join(b, "ZZZZ"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("code inconnu : %v", err)
	}
	if _, err := m.Join(b, info.Code); err != nil {
		t.Fatal(err)
	}
	if err := m.Start(b); !errors.Is(err, ErrNotHost) {
		t.Fatalf("seul l'hôte lance la partie : %v", err)
	}
	// L'hôte part : l'hôte suivant est désigné.
	if err := m.Leave(a); err != nil {
		t.Fatal(err)
	}
	if got := m.List()[0]; got.HostID != b.id || len(got.Players) != 1 {
		t.Fatalf("transfert d'hôte : %+v", got)
	}
	// Partie rapide : rejoint la session ouverte existante.
	if got, err := m.QuickJoin(c); err != nil || got.Code != info.Code {
		t.Fatalf("partie rapide : %+v %v", got, err)
	}
	// Tout le monde part : la session disparaît.
	_ = m.Leave(b)
	_ = m.Leave(c)
	if len(m.List()) != 0 {
		t.Fatal("une session vide doit être supprimée")
	}
}

func TestFullSessionStartsAndRejectsFifthPlayer(t *testing.T) {
	m, _, mk := newManager(t, time.Minute)
	players := []*fakeClient{mk("P1"), mk("P2"), mk("P3"), mk("P4")}
	info, _ := m.Create(players[0], "Mission test", 4)
	for _, p := range players[1:] {
		if _, err := m.Join(p, info.Code); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.Join(mk("P5"), info.Code); !errors.Is(err, ErrSessionStarted) {
		t.Fatalf("une session de 4 pleine démarre seule et refuse un 5e joueur : %v", err)
	}
}

func TestSoloGameIsSavedAndRanked(t *testing.T) {
	m, store, mk := newManager(t, 1500*time.Millisecond)
	a := mk("Ibtissam")
	if _, err := m.Create(a, "", 1); err != nil { // solo : départ immédiat
		t.Fatal(err)
	}
	deadline := time.Now().Add(6 * time.Second)
	for a.gameOver() == nil && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	over := a.gameOver()
	if over == nil || !over.Saved || len(over.Results) != 1 || over.Reason != "time_up" {
		t.Fatalf("fin de partie solo : %+v", over)
	}
	rows, _ := store.Scores.Ranking(context.Background(), "best", 10)
	if len(rows) != 1 || rows[0].Name != "Ibtissam" || rows[0].Games != 1 {
		t.Fatalf("classement : %+v", rows)
	}
}

func TestPasswordHash(t *testing.T) {
	h := HashPassword("étoile")
	if !VerifyPassword(h, "étoile") || VerifyPassword(h, "etoile") || HashPassword("étoile") == h {
		t.Fatal("hachage du mot de passe incorrect (sel aléatoire, vérification)")
	}
}
