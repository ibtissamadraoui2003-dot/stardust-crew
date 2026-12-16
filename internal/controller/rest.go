package controller

// API REST (HTTP + JSON), servie sur le même port que le client web.
//
//	GET /api/health                     état du serveur et des bases
//	GET /api/ranking?by=best&limit=20   classement (best, total, wins, avg)
//	GET /api/sessions                   sessions en cours (en mémoire)
//	GET /api/sessions/history?limit=20  dernières sessions (MySQL)
//	GET /api/sessions/{id}/report       rapport complet d'une partie (MongoDB)
//	GET /api/sessions/{id}/events       journal d'une partie (MongoDB)
//	GET /api/players/{name}             fiche d'un joueur (MySQL)
//	GET /api/stats/transports           comparaison TCP / WebSocket (agrégation MongoDB)

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"

	"stardust/internal/dao"
	"stardust/internal/parsing"
)

// RegisterRoutes déclare les routes de l'API.
func (h *Hub) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/health", h.apiHealth)
	mux.HandleFunc("GET /api/ranking", h.apiRanking)
	mux.HandleFunc("GET /api/sessions", h.apiSessions)
	mux.HandleFunc("GET /api/sessions/history", h.apiHistory)
	mux.HandleFunc("GET /api/sessions/{id}/report", h.apiReport)
	mux.HandleFunc("GET /api/sessions/{id}/events", h.apiEvents)
	mux.HandleFunc("GET /api/players/{name}", h.apiPlayer)
	mux.HandleFunc("GET /api/stats/transports", h.apiTransports)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func intParam(r *http.Request, name string, def, lo, hi int) int {
	v, err := strconv.Atoi(r.URL.Query().Get(name))
	if err != nil {
		return def
	}
	return max(lo, min(hi, v))
}

func (h *Hub) apiHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx5s()
	defer cancel()
	conns, players := h.Online()
	waiting, playing, lobby := h.svc.Sessions.Counts()
	dbs := h.svc.Store.Health(ctx)
	status := "ok"
	for _, d := range dbs {
		if !d.OK {
			status = "degraded"
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":    status,
		"server":    h.info,
		"uptimeS":   int(time.Since(h.startedAt).Seconds()),
		"databases": dbs,
		"online":    map[string]any{"connections": conns, "players": players, "inLobby": lobby},
		"sessions":  map[string]int{"waiting": waiting, "playing": playing},
		"events": map[string]int64{"logged": h.svc.Events.Logged.Load(), "dropped": h.svc.Events.Dropped.Load(),
			"failed": h.svc.Events.Failed.Load()},
	})
}

func (h *Hub) apiRanking(w http.ResponseWriter, r *http.Request) {
	by := r.URL.Query().Get("by")
	if by == "" {
		by = "best"
	}
	if !parsing.ValidRankingBy(by) {
		writeError(w, http.StatusBadRequest, "paramètre by invalide (best, total, wins ou avg)")
		return
	}
	ctx, cancel := ctx5s()
	defer cancel()
	rows, err := h.svc.Ranking.Top(ctx, by, intParam(r, "limit", 20, 1, 100))
	if err != nil {
		log.Printf("[api] classement : %v", err)
		writeError(w, http.StatusServiceUnavailable, "base de données indisponible")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"by": by, "rows": rows})
}

func (h *Hub) apiSessions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"sessions": h.svc.Sessions.List()})
}

func (h *Hub) apiHistory(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx5s()
	defer cancel()
	list, err := h.svc.History.RecentSessions(ctx, intParam(r, "limit", 20, 1, 100))
	if err != nil {
		log.Printf("[api] historique : %v", err)
		writeError(w, http.StatusServiceUnavailable, "base de données indisponible")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": list})
}

func (h *Hub) apiReport(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx5s()
	defer cancel()
	rep, err := h.svc.History.Report(ctx, r.PathValue("id"))
	if errors.Is(err, dao.ErrNotFound) {
		writeError(w, http.StatusNotFound, "rapport introuvable")
		return
	}
	if err != nil {
		log.Printf("[api] rapport : %v", err)
		writeError(w, http.StatusServiceUnavailable, "base de données indisponible")
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (h *Hub) apiEvents(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx5s()
	defer cancel()
	evs, err := h.svc.History.Events(ctx, r.PathValue("id"), intParam(r, "limit", 500, 1, 5000))
	if err != nil {
		log.Printf("[api] évènements : %v", err)
		writeError(w, http.StatusServiceUnavailable, "base de données indisponible")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"count": len(evs), "events": evs})
}

func (h *Hub) apiPlayer(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx5s()
	defer cancel()
	card, err := h.svc.History.Player(ctx, r.PathValue("name"))
	if err != nil {
		log.Printf("[api] joueur : %v", err)
		writeError(w, http.StatusServiceUnavailable, "base de données indisponible")
		return
	}
	if card == nil {
		writeError(w, http.StatusNotFound, "joueur introuvable")
		return
	}
	writeJSON(w, http.StatusOK, card)
}

func (h *Hub) apiTransports(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx5s()
	defer cancel()
	stats, err := h.svc.Network.TransportStats(ctx)
	if err != nil {
		log.Printf("[api] statistiques réseau : %v", err)
		writeError(w, http.StatusServiceUnavailable, "base de données indisponible")
		return
	}
	_, players := h.Online()
	writeJSON(w, http.StatusOK, map[string]any{"transports": stats, "onlineNow": players})
}
