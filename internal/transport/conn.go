// Package transport est la couche TRANSPORT : elle accepte les connexions et
// transporte des messages (des octets JSON), sans les comprendre.
//
//	tcp.go        TCP brut (port 7777) : un message par ligne, terminé par '\n'
//	websocket.go  WebSocket (route /ws du port 8080) : un message par trame texte
//	http.go       serveur HTTP : client web, WebSocket et API REST
//
// Les deux transports exposent la même interface Conn au contrôleur : le
// reste du serveur ne sait pas (et n'a pas besoin de savoir) comment un
// joueur est connecté.
package transport

import (
	"sync/atomic"
	"time"
)

// Noms des transports.
const (
	TCP       = "tcp"
	WebSocket = "ws"
)

// Durées communes aux deux transports.
const (
	idleTimeout  = 45 * time.Second // aucun message pendant 45 s = connexion morte
	writeTimeout = 5 * time.Second
	sendQueue    = 512 // messages en attente d'envoi par connexion
)

// Conn est une connexion cliente, quel que soit son transport.
type Conn interface {
	// SendRaw met un message en file d'envoi (non bloquant). Renvoie false si
	// la connexion est fermée ou si le client ne lit plus assez vite.
	SendRaw(b []byte) bool
	Close()
	Transport() string
	RemoteAddr() string
	Stats() Stats
}

// Stats : compteurs d'une connexion. Les octets comptent le message ET le
// découpage propre au transport ('\n' en TCP, en-tête de trame en WebSocket),
// mais pas les en-têtes TCP/IP.
type Stats struct {
	ConnectedAt time.Time
	MsgsIn      int64
	MsgsOut     int64
	BytesIn     int64
	BytesOut    int64
}

// Handler est implémenté par le contrôleur : il est prévenu de chaque
// nouvelle connexion et renvoie l'objet qui traitera ses messages.
type Handler interface {
	Open(c Conn) ConnHandler
}

// ConnHandler traite les évènements d'UNE connexion. Message est toujours
// appelé depuis la même goroutine (celle qui lit la connexion).
type ConnHandler interface {
	Message(raw []byte)
	Closed()
}

// counters : compteurs atomiques partagés par les implémentations.
type counters struct {
	connectedAt time.Time
	msgsIn      atomic.Int64
	msgsOut     atomic.Int64
	bytesIn     atomic.Int64
	bytesOut    atomic.Int64
}

func (c *counters) stats() Stats {
	return Stats{ConnectedAt: c.connectedAt, MsgsIn: c.msgsIn.Load(), MsgsOut: c.msgsOut.Load(),
		BytesIn: c.bytesIn.Load(), BytesOut: c.bytesOut.Load()}
}
