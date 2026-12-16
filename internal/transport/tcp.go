package transport

// TRANSPORT N°1 : TCP brut.
//
// TCP livre un FLUX d'octets fiable et ordonné, mais n'a aucune notion de
// « message » : deux envois peuvent arriver collés, un envoi peut arriver en
// deux morceaux. Il faut donc un DÉLIMITEUR : ici chaque message JSON tient
// sur une ligne terminée par '\n' (encoding/json n'écrit jamais de retour à la
// ligne brut dans un message). C'est ce qu'on appelle du « NDJSON ».
//
// On peut tester à la main : `nc localhost 7777` puis taper
// {"type":"ping","data":{"id":1}}

import (
	"bufio"
	"errors"
	"io"
	"log"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"stardust/internal/parsing"
)

// TCPServer écoute les connexions TCP.
type TCPServer struct {
	ln      net.Listener
	handler Handler
	closed  atomic.Bool
	wg      sync.WaitGroup

	mu    sync.Mutex
	conns map[*tcpConn]struct{}
}

// ListenTCP ouvre le port TCP et commence à accepter les clients.
func ListenTCP(addr string, h Handler) (*TCPServer, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	s := &TCPServer{ln: ln, handler: h, conns: map[*tcpConn]struct{}{}}
	s.wg.Add(1)
	go s.acceptLoop()
	return s, nil
}

// Addr renvoie l'adresse d'écoute.
func (s *TCPServer) Addr() net.Addr { return s.ln.Addr() }

func (s *TCPServer) acceptLoop() {
	defer s.wg.Done()
	for {
		c, err := s.ln.Accept()
		if err != nil {
			if s.closed.Load() || errors.Is(err, net.ErrClosed) {
				return
			}
			log.Printf("[tcp] accept : %v", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		s.wg.Add(1)
		go s.serve(c)
	}
}

// Close arrête l'écoute et ferme toutes les connexions.
func (s *TCPServer) Close() {
	s.closed.Store(true)
	_ = s.ln.Close()
	s.mu.Lock()
	for c := range s.conns {
		c.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
}

func (s *TCPServer) serve(nc net.Conn) {
	defer s.wg.Done()
	if tc, ok := nc.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true) // pas d'algorithme de Nagle : chaque message part tout de suite
		_ = tc.SetKeepAlive(true)
	}
	c := &tcpConn{nc: nc, out: make(chan []byte, sendQueue), done: make(chan struct{})}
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

// tcpConn est une connexion TCP (implémente Conn).
type tcpConn struct {
	counters
	nc   net.Conn
	out  chan []byte
	done chan struct{}
	once sync.Once
}

func (c *tcpConn) Transport() string  { return TCP }
func (c *tcpConn) RemoteAddr() string { return c.nc.RemoteAddr().String() }
func (c *tcpConn) Stats() Stats       { return c.stats() }

// Close ferme la connexion (une seule fois).
func (c *tcpConn) Close() {
	c.once.Do(func() {
		close(c.done)
		_ = c.nc.Close()
	})
}

// SendRaw met un message dans la file d'envoi.
func (c *tcpConn) SendRaw(b []byte) bool {
	select {
	case <-c.done:
		return false
	default:
	}
	select {
	case c.out <- b:
		return true
	default:
		log.Printf("[tcp] %s ne lit plus assez vite : déconnexion", c.RemoteAddr())
		go c.Close()
		return false
	}
}

// readLoop découpe le flux en lignes : une ligne = un message.
func (c *tcpConn) readLoop(h ConnHandler) {
	sc := bufio.NewScanner(c.nc)
	sc.Buffer(make([]byte, 4096), parsing.MaxMessageSize+2)
	for {
		_ = c.nc.SetReadDeadline(time.Now().Add(idleTimeout))
		if !sc.Scan() {
			if err := sc.Err(); err != nil && !errors.Is(err, net.ErrClosed) && !errors.Is(err, io.EOF) &&
				!errors.Is(err, os.ErrDeadlineExceeded) {
				log.Printf("[tcp] %s : %v", c.RemoteAddr(), err)
			}
			return
		}
		raw := sc.Bytes()
		c.msgsIn.Add(1)
		c.bytesIn.Add(int64(len(raw) + 1))
		line := strings.TrimSpace(string(raw))
		if line == "" {
			continue
		}
		h.Message([]byte(line))
	}
}

// writeLoop envoie les messages en file, chacun suivi de '\n'. Les messages
// déjà en attente sont regroupés avant un seul Flush (moins d'appels système).
func (c *tcpConn) writeLoop() {
	w := bufio.NewWriterSize(c.nc, 16*1024)
	write := func(b []byte) bool {
		_ = c.nc.SetWriteDeadline(time.Now().Add(writeTimeout))
		if _, err := w.Write(b); err != nil {
			return false
		}
		if err := w.WriteByte('\n'); err != nil {
			return false
		}
		c.msgsOut.Add(1)
		c.bytesOut.Add(int64(len(b) + 1))
		return true
	}
	for {
		select {
		case <-c.done:
			return
		case b := <-c.out:
			ok := write(b)
			for more := ok; more; {
				select {
				case b2 := <-c.out:
					ok = write(b2)
					more = ok
				default:
					more = false
				}
			}
			if !ok || w.Flush() != nil {
				c.Close()
				return
			}
		}
	}
}
