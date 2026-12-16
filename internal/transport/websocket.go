package transport

// TRANSPORT N°2 : WebSocket.
//
// WebSocket commence par une requête HTTP « Upgrade » (poignée de main), puis
// la même connexion TCP transporte des TRAMES : le protocole découpe déjà les
// messages (1 message JSON = 1 trame texte), il n'y a donc pas besoin de
// délimiteur. C'est le seul moyen pour un navigateur d'avoir une connexion
// bidirectionnelle temps réel avec le serveur.

import (
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"stardust/internal/parsing"
)

// WSServer accepte les connexions WebSocket (route /ws).
type WSServer struct {
	handler  Handler
	upgrader websocket.Upgrader

	mu    sync.Mutex
	conns map[*wsConn]struct{}
}

// NewWSServer crée le point d'entrée WebSocket.
func NewWSServer(h Handler) *WSServer {
	return &WSServer{
		handler: h,
		upgrader: websocket.Upgrader{
			ReadBufferSize:  4096,
			WriteBufferSize: 16 * 1024,
			// Jeu en réseau local : on accepte les pages servies depuis n'importe
			// quelle adresse du serveur (localhost, 192.168.x.x...).
			CheckOrigin: func(*http.Request) bool { return true },
		},
		conns: map[*wsConn]struct{}{},
	}
}

// ServeHTTP réalise la poignée de main puis traite la connexion.
func (s *WSServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ws, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return // l'Upgrader a déjà répondu une erreur HTTP 400
	}
	c := &wsConn{ws: ws, remote: r.RemoteAddr, out: make(chan []byte, sendQueue), done: make(chan struct{})}
	c.connectedAt = time.Now()
	s.mu.Lock()
	s.conns[c] = struct{}{}
	s.mu.Unlock()

	h := s.handler.Open(c)
	go c.writeLoop()
	c.readLoop(h)
	c.Close()
	h.Closed()

	s.mu.Lock()
	delete(s.conns, c)
	s.mu.Unlock()
}

// CloseAll ferme toutes les connexions (arrêt du serveur).
func (s *WSServer) CloseAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.conns {
		c.Close()
	}
}

// wsConn est une connexion WebSocket (implémente Conn).
type wsConn struct {
	counters
	ws     *websocket.Conn
	remote string
	out    chan []byte
	done   chan struct{}
	once   sync.Once
}

func (c *wsConn) Transport() string  { return WebSocket }
func (c *wsConn) RemoteAddr() string { return c.remote }
func (c *wsConn) Stats() Stats       { return c.stats() }

// Close envoie une trame de fermeture puis ferme la connexion.
func (c *wsConn) Close() {
	c.once.Do(func() {
		close(c.done)
		_ = c.ws.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
		_ = c.ws.Close()
	})
}

// SendRaw met un message dans la file d'envoi.
func (c *wsConn) SendRaw(b []byte) bool {
	select {
	case <-c.done:
		return false
	default:
	}
	select {
	case c.out <- b:
		return true
	default:
		log.Printf("[ws] %s ne lit plus assez vite : déconnexion", c.remote)
		go c.Close()
		return false
	}
}

// frameHeader : taille de l'en-tête d'une trame WebSocket (RFC 6455).
// Les trames du client sont « masquées » (+4 octets de clé).
func frameHeader(n int, masked bool) int {
	h := 2
	switch {
	case n >= 65536:
		h += 8
	case n >= 126:
		h += 2
	}
	if masked {
		h += 4
	}
	return h
}

func (c *wsConn) readLoop(h ConnHandler) {
	c.ws.SetReadLimit(parsing.MaxMessageSize)
	_ = c.ws.SetReadDeadline(time.Now().Add(idleTimeout))
	// Les pongs (réponses automatiques du navigateur à nos pings) prolongent
	// aussi le délai : un onglet en arrière-plan reste connecté.
	c.ws.SetPongHandler(func(string) error {
		return c.ws.SetReadDeadline(time.Now().Add(idleTimeout))
	})
	for {
		mt, data, err := c.ws.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway,
				websocket.CloseNoStatusReceived) {
				log.Printf("[ws] %s : %v", c.remote, err)
			}
			return
		}
		_ = c.ws.SetReadDeadline(time.Now().Add(idleTimeout))
		if mt != websocket.TextMessage && mt != websocket.BinaryMessage {
			continue
		}
		c.msgsIn.Add(1)
		c.bytesIn.Add(int64(len(data) + frameHeader(len(data), true)))
		h.Message(data)
	}
}

func (c *wsConn) writeLoop() {
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-c.done:
			return
		case b := <-c.out:
			_ = c.ws.SetWriteDeadline(time.Now().Add(writeTimeout))
			if err := c.ws.WriteMessage(websocket.TextMessage, b); err != nil {
				c.Close()
				return
			}
			c.msgsOut.Add(1)
			c.bytesOut.Add(int64(len(b) + frameHeader(len(b), false)))
		case <-ping.C:
			if err := c.ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(writeTimeout)); err != nil {
				c.Close()
				return
			}
		}
	}
}
