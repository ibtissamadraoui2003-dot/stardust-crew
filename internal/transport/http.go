package transport

import (
	"context"
	"io/fs"
	"net"
	"net/http"
	"time"
)

// RouteRegistrar est implémenté par le contrôleur pour déclarer l'API REST.
type RouteRegistrar interface {
	RegisterRoutes(mux *http.ServeMux)
}

// HTTPServer sert, sur un seul port :
//   - le client web (fichiers statiques intégrés au binaire) ;
//   - le point d'entrée WebSocket /ws ;
//   - l'API REST /api/... (classement, sessions, statistiques réseau).
type HTTPServer struct {
	srv *http.Server
	ws  *WSServer
	ln  net.Listener
}

// ListenHTTP ouvre le port HTTP et démarre le serveur.
func ListenHTTP(addr string, h Handler, static fs.FS, api RouteRegistrar) (*HTTPServer, error) {
	ws := NewWSServer(h)
	mux := http.NewServeMux()
	api.RegisterRoutes(mux)
	mux.Handle("GET /ws", ws)
	files := http.FileServer(http.FS(static))
	mux.HandleFunc("GET /classement", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, static, "ranking.html")
	})
	mux.Handle("/", noCache(files))

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	s := &HTTPServer{
		srv: &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second},
		ws:  ws,
		ln:  ln,
	}
	go func() { _ = s.srv.Serve(ln) }()
	return s, nil
}

// Addr renvoie l'adresse d'écoute.
func (s *HTTPServer) Addr() net.Addr { return s.ln.Addr() }

// Shutdown ferme les WebSockets puis arrête le serveur HTTP.
func (s *HTTPServer) Shutdown(ctx context.Context) error {
	s.ws.CloseAll()
	return s.srv.Shutdown(ctx)
}

// noCache évite que le navigateur garde une ancienne version du client web.
func noCache(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		h.ServeHTTP(w, r)
	})
}
