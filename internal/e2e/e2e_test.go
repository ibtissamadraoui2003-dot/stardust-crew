// Package e2e : test de bout en bout. Un vrai serveur (stockage en mémoire)
// écoute en TCP et en WebSocket ; un joueur se connecte avec CHAQUE transport,
// ils jouent une partie ensemble, puis on vérifie résultats, classement et
// mesures réseau via l'API REST.
package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"stardust/internal/business"
	"stardust/internal/controller"
	"stardust/internal/dao"
	"stardust/internal/models"
	"stardust/internal/transport"
	"stardust/web"
)

// player : un client de test, en TCP ou en WebSocket.
type player struct {
	t   *testing.T
	tcp *bufio.ReadWriter
	ws  *websocket.Conn
}

func (p *player) send(typ string, data any) {
	b, _ := json.Marshal(models.Outgoing{Type: typ, Data: data})
	if p.ws != nil {
		if err := p.ws.WriteMessage(websocket.TextMessage, b); err != nil {
			p.t.Fatal(err)
		}
		return
	}
	p.tcp.Write(append(b, '\n'))
	p.tcp.Flush()
}

// until lit les messages jusqu'à recevoir le type voulu.
func (p *player) until(typ string, timeout time.Duration) models.Envelope {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var raw []byte
		if p.ws != nil {
			_ = p.ws.SetReadDeadline(deadline)
			_, b, err := p.ws.ReadMessage()
			if err != nil {
				p.t.Fatalf("lecture WebSocket : %v", err)
			}
			raw = b
		} else {
			line, err := p.tcp.ReadBytes('\n')
			if err != nil {
				p.t.Fatalf("lecture TCP : %v", err)
			}
			raw = line
		}
		var env models.Envelope
		if err := json.Unmarshal(raw, &env); err != nil {
			p.t.Fatalf("JSON invalide : %s", raw)
		}
		if env.Type == models.MsgError && typ != models.MsgError {
			p.t.Fatalf("erreur du serveur : %s", env.Data)
		}
		if env.Type == typ {
			return env
		}
	}
	p.t.Fatalf("message %q non reçu", typ)
	return models.Envelope{}
}

func TestTwoTransportsSameGame(t *testing.T) {
	store := dao.NewMemoryStore()
	events := business.NewEventLogger(store.Events)
	ranking := business.NewRankingService(store.Scores)
	sessions := business.NewSessionManager(store, events, business.NewScoreService(store),
		business.GameConfig{Duration: 2 * time.Second, TickRate: 20, Countdown: 1})
	hub := controller.NewHub(controller.Services{
		Auth: business.NewAuthService(store.Players), Sessions: sessions, Ranking: ranking,
		History: business.NewHistoryService(store, ranking), Network: business.NewNetworkService(store.Network),
		Events: events, Store: store,
	}, models.ServerInfo{Name: "test"})
	tcpSrv, err := transport.ListenTCP("127.0.0.1:0", hub)
	if err != nil {
		t.Fatal(err)
	}
	defer tcpSrv.Close()
	httpSrv, err := transport.ListenHTTP("127.0.0.1:0", hub, web.Static(), hub)
	if err != nil {
		t.Fatal(err)
	}
	defer httpSrv.Shutdown(context.Background())

	// Joueur 1 : transport TCP.
	nc, err := net.Dial("tcp", tcpSrv.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	p1 := &player{t: t, tcp: bufio.NewReadWriter(bufio.NewReader(nc), bufio.NewWriter(nc))}
	// Joueur 2 : transport WebSocket.
	ws, _, err := websocket.DefaultDialer.Dial("ws://"+httpSrv.Addr().String()+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	p2 := &player{t: t, ws: ws}

	p1.send(models.MsgHello, models.HelloReq{Name: "Ibtissam", Password: "secret", Client: "terminal"})
	p2.send(models.MsgHello, models.HelloReq{Name: "Aya", Password: "secret", Client: "web"})
	var w1, w2 models.Welcome
	json.Unmarshal(p1.until(models.MsgWelcome, 3*time.Second).Data, &w1)
	json.Unmarshal(p2.until(models.MsgWelcome, 3*time.Second).Data, &w2)
	if w1.Transport != "tcp" || w2.Transport != "ws" || !w1.Created {
		t.Fatalf("welcome : %+v / %+v", w1, w2)
	}
	p1.send(models.MsgPing, models.PingReq{ID: 1, T: 123, RTT: 0.8})
	var pong models.Pong
	json.Unmarshal(p1.until(models.MsgPong, 3*time.Second).Data, &pong)
	if pong.T != 123 {
		t.Fatalf("pong : %+v", pong)
	}

	// Session de 2 places : créée en TCP, rejointe en WebSocket → départ automatique.
	p1.send(models.MsgCreateSession, models.CreateSessionReq{Name: "Mission e2e", MaxPlayers: 2})
	var s models.SessionInfo
	json.Unmarshal(p1.until(models.MsgSession, 3*time.Second).Data, &s)
	p2.send(models.MsgJoinSession, models.JoinSessionReq{Code: strings.ToLower(s.Code)})
	for _, p := range []*player{p1, p2} {
		var gs models.GameStart
		json.Unmarshal(p.until(models.MsgGameStart, 5*time.Second).Data, &gs)
		if len(gs.Players) != 2 {
			t.Fatalf("game_start : %+v", gs)
		}
		p.until(models.MsgState, 2*time.Second)
	}
	p1.send(models.MsgInput, models.InputReq{DX: 1})
	p2.send(models.MsgPing, models.PingReq{ID: 2, T: 5, RTT: 1.2})

	var o1, o2 models.GameOver
	json.Unmarshal(p1.until(models.MsgGameOver, 6*time.Second).Data, &o1)
	json.Unmarshal(p2.until(models.MsgGameOver, 6*time.Second).Data, &o2)
	if !o1.Saved || len(o1.Results) != 2 || o1.SessionID != o2.SessionID {
		t.Fatalf("game_over : %+v", o1)
	}
	tr := map[string]string{}
	for _, r := range o1.Results {
		tr[r.Name] = r.Transport
	}
	if tr["Ibtissam"] != "tcp" || tr["Aya"] != "ws" {
		t.Fatalf("transports enregistrés : %v", tr)
	}

	// Classement via le protocole...
	p2.send(models.MsgRanking, models.RankingReq{By: "total"})
	var rk models.RankingMsg
	json.Unmarshal(p2.until(models.MsgRanking, 3*time.Second).Data, &rk)
	if len(rk.Rows) != 2 || rk.You == nil {
		t.Fatalf("classement : %+v", rk)
	}
	// ... et via l'API REST.
	resp, err := http.Get("http://" + httpSrv.Addr().String() + "/api/ranking?by=best")
	if err != nil {
		t.Fatal(err)
	}
	var body struct{ Rows []models.RankingRow }
	json.NewDecoder(resp.Body).Decode(&body)
	resp.Body.Close()
	if len(body.Rows) != 2 {
		t.Fatalf("API /api/ranking : %+v", body)
	}

	// Mesures réseau : enregistrées à la déconnexion, une ligne par transport.
	nc.Close()
	ws.Close()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		stats, _ := store.Network.TransportStats(context.Background())
		if len(stats) == 2 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("les mesures TCP et WebSocket doivent être enregistrées")
}
