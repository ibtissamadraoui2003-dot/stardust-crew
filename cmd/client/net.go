package main

// Côté client des DEUX transports. Le reste du client ne voit qu'une
// connexion qui envoie et reçoit des messages : il ignore si c'est TCP ou
// WebSocket, exactement comme le serveur.
//
//	TCP       : net.Dial("tcp", "hôte:7777")             1 message = 1 ligne JSON + '\n'
//	WebSocket : websocket.Dial("ws://hôte:8080/ws")      1 message = 1 trame texte

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"stardust/internal/models"
)

// Conn est une connexion au serveur, en TCP ou en WebSocket.
type Conn struct {
	transport string
	tcp       net.Conn
	ws        *websocket.Conn

	in   chan models.Envelope // messages reçus (sauf les pongs, traités ici)
	out  chan []byte
	done chan struct{}
	once sync.Once

	mu      sync.Mutex
	lastRTT float64
	rttSum  float64
	rttN    int
	rttMin  float64
	rttMax  float64
	reason  string

	pingID   atomic.Int64
	msgsIn   atomic.Int64
	msgsOut  atomic.Int64
	bytesIn  atomic.Int64
	bytesOut atomic.Int64
}

// Dial ouvre la connexion avec le transport choisi.
func Dial(transport, host string, tcpPort, httpPort int) (*Conn, error) {
	c := &Conn{transport: transport, in: make(chan models.Envelope, 256), out: make(chan []byte, 256),
		done: make(chan struct{})}
	switch transport {
	case "tcp":
		addr := net.JoinHostPort(host, strconv.Itoa(tcpPort))
		nc, err := net.DialTimeout("tcp", addr, 5*time.Second)
		if err != nil {
			return nil, fmt.Errorf("connexion TCP à %s impossible : %w", addr, err)
		}
		if tc, ok := nc.(*net.TCPConn); ok {
			_ = tc.SetNoDelay(true)
		}
		c.tcp = nc
		go c.readTCP()
	case "ws":
		url := "ws://" + net.JoinHostPort(host, strconv.Itoa(httpPort)) + "/ws"
		d := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
		ws, _, err := d.Dial(url, nil)
		if err != nil {
			return nil, fmt.Errorf("connexion WebSocket à %s impossible : %w", url, err)
		}
		ws.SetReadLimit(1 << 20)
		c.ws = ws
		go c.readWS()
	default:
		return nil, fmt.Errorf("transport inconnu %q : choisis tcp ou ws", transport)
	}
	go c.writeLoop()
	go c.pingLoop()
	return c, nil
}

// Send encode et envoie un message (non bloquant si la file n'est pas pleine).
func (c *Conn) Send(msgType string, data any) {
	b, err := json.Marshal(models.Outgoing{Type: msgType, Data: data})
	if err != nil {
		return
	}
	select {
	case c.out <- b:
	case <-c.done:
	}
}

// In renvoie le canal des messages reçus.
func (c *Conn) In() <-chan models.Envelope { return c.in }

// Done est fermé quand la connexion se termine.
func (c *Conn) Done() <-chan struct{} { return c.done }

// Reason explique la fin de connexion.
func (c *Conn) Reason() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reason
}

// Close envoie "bye" puis ferme la connexion.
func (c *Conn) Close() {
	select {
	case <-c.done:
		return
	default:
	}
	b, _ := json.Marshal(models.Outgoing{Type: models.MsgBye})
	select {
	case c.out <- b:
		time.Sleep(100 * time.Millisecond) // laisse partir le bye
	default:
	}
	c.shutdown("fermée par le client")
}

func (c *Conn) shutdown(reason string) {
	c.once.Do(func() {
		c.mu.Lock()
		c.reason = reason
		c.mu.Unlock()
		close(c.done)
		if c.tcp != nil {
			_ = c.tcp.Close()
		}
		if c.ws != nil {
			_ = c.ws.WriteControl(websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
			_ = c.ws.Close()
		}
	})
}

// RTT renvoie le dernier aller-retour mesuré (ms).
func (c *Conn) RTT() float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastRTT
}

// RTTStats renvoie la moyenne, le minimum et le maximum des pings.
func (c *Conn) RTTStats() models.RTTStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.rttN == 0 {
		return models.RTTStats{}
	}
	return models.RTTStats{Avg: c.rttSum / float64(c.rttN), Min: c.rttMin, Max: c.rttMax, Samples: c.rttN}
}

// Counters renvoie les compteurs de messages et d'octets.
func (c *Conn) Counters() (msgsIn, msgsOut, bytesIn, bytesOut int64) {
	return c.msgsIn.Load(), c.msgsOut.Load(), c.bytesIn.Load(), c.bytesOut.Load()
}

// deliver traite un message reçu : le pong sert à mesurer le RTT, le reste
// part vers l'application.
func (c *Conn) deliver(raw []byte) bool {
	c.msgsIn.Add(1)
	var env models.Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return true
	}
	if env.Type == models.MsgPong {
		var p models.Pong
		if json.Unmarshal(env.Data, &p) == nil && p.T > 0 {
			rtt := float64(time.Now().UnixMicro()-p.T) / 1000
			if rtt >= 0 {
				c.mu.Lock()
				c.lastRTT = math.Round(rtt*100) / 100
				if c.rttN == 0 || rtt < c.rttMin {
					c.rttMin = rtt
				}
				c.rttMax = math.Max(c.rttMax, rtt)
				c.rttSum += rtt
				c.rttN++
				c.mu.Unlock()
			}
		}
		return true
	}
	select {
	case c.in <- env:
		return true
	case <-c.done:
		return false
	}
}

func (c *Conn) readTCP() {
	sc := bufio.NewScanner(c.tcp)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		raw := sc.Bytes()
		c.bytesIn.Add(int64(len(raw) + 1))
		if !c.deliver(append([]byte(nil), raw...)) {
			return
		}
	}
	reason := "le serveur a fermé la connexion"
	if err := sc.Err(); err != nil {
		reason = err.Error()
	}
	c.shutdown(reason)
}

func (c *Conn) readWS() {
	for {
		_, data, err := c.ws.ReadMessage()
		if err != nil {
			c.shutdown("le serveur a fermé la connexion")
			return
		}
		c.bytesIn.Add(int64(len(data) + 2))
		if !c.deliver(data) {
			return
		}
	}
}

func (c *Conn) writeLoop() {
	for {
		select {
		case <-c.done:
			return
		case b := <-c.out:
			var err error
			if c.tcp != nil {
				_ = c.tcp.SetWriteDeadline(time.Now().Add(5 * time.Second))
				_, err = c.tcp.Write(append(b, '\n'))
				c.bytesOut.Add(int64(len(b) + 1))
			} else {
				_ = c.ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
				err = c.ws.WriteMessage(websocket.TextMessage, b)
				c.bytesOut.Add(int64(len(b) + 6))
			}
			if err != nil {
				c.shutdown("erreur d'envoi : " + err.Error())
				return
			}
			c.msgsOut.Add(1)
		}
	}
}

// pingLoop envoie un ping par seconde. Le serveur renvoie l'heure envoyée,
// ce qui donne le temps d'aller-retour (RTT) ; le RTT mesuré est transmis au
// serveur dans le ping suivant, qui l'enregistre dans MongoDB.
func (c *Conn) pingLoop() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-c.done:
			return
		case <-t.C:
			c.Send(models.MsgPing, models.PingReq{ID: c.pingID.Add(1), T: time.Now().UnixMicro(), RTT: c.RTT()})
		}
	}
}
