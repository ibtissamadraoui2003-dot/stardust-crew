package dao

// Implémentation EN MÉMOIRE de tous les DAO : utilisée par les tests
// automatisés et par le mode « go run ./cmd/server -storage memory » (pratique
// pour une démonstration sans base de données ; rien n'est conservé à l'arrêt).

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"stardust/internal/models"
)

// Memory implémente les six interfaces DAO.
type Memory struct {
	mu       sync.Mutex
	nextID   int64
	players  map[int64]*models.Player
	byName   map[string]int64 // pseudo en minuscules → id (unicité insensible à la casse)
	sessions map[string]*memSession
	scores   []memScore
	events   []models.Event
	reports  map[string]models.SessionResult
	conns    []models.ConnectionLog
}

type memSession struct {
	rec       models.SessionRecord
	status    string
	nbPlayers int
	endedAt   *time.Time
	teamScore int
	missionOK bool
	winner    int64
}

type memScore struct {
	sessionID string
	result    models.PlayerResult
}

// NewMemory crée un stockage vide.
func NewMemory() *Memory {
	return &Memory{
		players:  map[int64]*models.Player{},
		byName:   map[string]int64{},
		sessions: map[string]*memSession{},
		reports:  map[string]models.SessionResult{},
	}
}

// ---- PlayerDAO ---------------------------------------------------------------

func (m *Memory) CreatePlayer(_ context.Context, name, hash string, isBot bool) (*models.Player, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := strings.ToLower(name)
	if _, ok := m.byName[key]; ok {
		return nil, ErrDuplicate
	}
	m.nextID++
	now := time.Now().UTC()
	p := &models.Player{ID: m.nextID, Name: name, PasswordHash: hash, IsBot: isBot, CreatedAt: now, LastLogin: now}
	m.players[p.ID] = p
	m.byName[key] = p.ID
	cp := *p
	return &cp, nil
}

func (m *Memory) FindPlayerByName(_ context.Context, name string) (*models.Player, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.byName[strings.ToLower(name)]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *m.players[id]
	return &cp, nil
}

func (m *Memory) GetPlayer(_ context.Context, id int64) (*models.Player, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.players[id]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *p
	return &cp, nil
}

func (m *Memory) TouchLogin(_ context.Context, id int64, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := m.players[id]; ok {
		p.LastLogin = at.UTC()
	}
	return nil
}

// ---- SessionDAO --------------------------------------------------------------

func (m *Memory) CreateSession(_ context.Context, rec models.SessionRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.sessions[rec.ID]; ok {
		return ErrDuplicate
	}
	m.sessions[rec.ID] = &memSession{rec: rec, status: string(models.StatusWaiting), nbPlayers: 1}
	return nil
}

func (m *Memory) StartSession(_ context.Context, id string, _ time.Time, nb int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.sessions[id]; ok {
		s.status, s.nbPlayers = string(models.StatusPlaying), nb
	}
	return nil
}

func (m *Memory) AbortSession(_ context.Context, id string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.sessions[id]; ok && (s.status == string(models.StatusWaiting) || s.status == string(models.StatusPlaying)) {
		s.status = string(models.StatusAborted)
		t := at.UTC()
		s.endedAt = &t
	}
	return nil
}

func (m *Memory) RecentSessions(_ context.Context, limit int) ([]models.SessionSummary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []models.SessionSummary{}
	for _, s := range m.sessions {
		sum := models.SessionSummary{ID: s.rec.ID, Code: s.rec.Code, Name: s.rec.Name, NbPlayers: s.nbPlayers,
			Status: s.status, CreatedAt: s.rec.CreatedAt, EndedAt: s.endedAt, TeamScore: s.teamScore, MissionOK: s.missionOK}
		if h, ok := m.players[s.rec.HostID]; ok {
			sum.HostName = h.Name
		}
		if w, ok := m.players[s.winner]; ok {
			sum.WinnerName = w.Name
		}
		out = append(out, sum)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// ---- ScoreDAO ----------------------------------------------------------------

func (m *Memory) SaveResults(_ context.Context, res *models.SessionResult) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range res.Players { // vérification façon « clé étrangère »
		if _, ok := m.players[p.PlayerID]; !ok {
			return fmt.Errorf("joueur %d inconnu", p.PlayerID)
		}
	}
	s, ok := m.sessions[res.SessionID]
	if !ok {
		s = &memSession{rec: models.SessionRecord{ID: res.SessionID, Code: res.Code, Name: res.Name,
			HostID: res.HostID, MaxPlayers: res.MaxPlayers, CreatedAt: res.CreatedAt}}
		m.sessions[res.SessionID] = s
	}
	ended := res.EndedAt.UTC()
	s.status, s.nbPlayers, s.endedAt = string(models.StatusFinished), len(res.Players), &ended
	s.teamScore, s.missionOK = res.TeamScore, res.MissionSuccess
	if w := res.Winner(); w != nil {
		s.winner = w.PlayerID
	}
	for _, p := range res.Players {
		m.scores = append(m.scores, memScore{sessionID: res.SessionID, result: p})
		st := &m.players[p.PlayerID].Stats
		st.GamesPlayed++
		if p.Won {
			st.Wins++
		}
		if res.MissionSuccess && !p.LeftEarly {
			st.MissionsWon++
		}
		st.TotalScore += int64(p.Score)
		st.BestScore = max(st.BestScore, p.Score)
		st.TotalDust += p.Dust
		st.TotalCrystals += p.Crystals
	}
	return nil
}

// rankingValue renvoie la valeur de tri d'un joueur pour un critère.
func rankingValue(st models.PlayerStats, by string) float64 {
	switch by {
	case "total":
		return float64(st.TotalScore)
	case "wins":
		return float64(st.Wins)
	case "avg":
		return float64(st.TotalScore) / float64(st.GamesPlayed)
	default:
		return float64(st.BestScore)
	}
}

// fullRanking classe tous les joueurs ayant joué (même règle que RANK() en SQL).
func (m *Memory) fullRanking(by string) []models.RankingRow {
	type entry struct {
		p *models.Player
		v float64
	}
	var list []entry
	for _, p := range m.players {
		if p.Stats.GamesPlayed > 0 {
			list = append(list, entry{p, rankingValue(p.Stats, by)})
		}
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.v != b.v {
			return a.v > b.v
		}
		if a.p.Stats.BestScore != b.p.Stats.BestScore {
			return a.p.Stats.BestScore > b.p.Stats.BestScore
		}
		if a.p.Stats.TotalScore != b.p.Stats.TotalScore {
			return a.p.Stats.TotalScore > b.p.Stats.TotalScore
		}
		return strings.ToLower(a.p.Name) < strings.ToLower(b.p.Name)
	})
	out := make([]models.RankingRow, len(list))
	for i, e := range list {
		pos := i + 1
		if i > 0 && e.v == list[i-1].v {
			pos = out[i-1].Position // ex æquo
		}
		st := e.p.Stats
		out[i] = models.RankingRow{Position: pos, PlayerID: e.p.ID, Name: e.p.Name, IsBot: e.p.IsBot,
			BestScore: st.BestScore, TotalScore: st.TotalScore, Games: st.GamesPlayed, Wins: st.Wins,
			Missions: st.MissionsWon, AvgScore: int(float64(st.TotalScore)/float64(st.GamesPlayed) + 0.5)}
	}
	return out
}

func (m *Memory) Ranking(_ context.Context, by string, limit int) ([]models.RankingRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := rankingExpr[by]; !ok {
		return nil, fmt.Errorf("critère de classement inconnu : %q", by)
	}
	rows := m.fullRanking(by)
	if len(rows) > limit {
		rows = rows[:limit]
	}
	return rows, nil
}

func (m *Memory) PlayerRanking(_ context.Context, playerID int64, by string) (*models.RankingRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.fullRanking(by) {
		if r.PlayerID == playerID {
			cp := r
			return &cp, nil
		}
	}
	return nil, ErrNotFound
}

func (m *Memory) PlayerHistory(_ context.Context, playerID int64, limit int) ([]models.HistoryRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []models.HistoryRow{}
	for i := len(m.scores) - 1; i >= 0 && len(out) < limit; i-- {
		sc := m.scores[i]
		if sc.result.PlayerID != playerID {
			continue
		}
		s := m.sessions[sc.sessionID]
		h := models.HistoryRow{SessionID: sc.sessionID, Code: s.rec.Code, Name: s.rec.Name, Score: sc.result.Score,
			Place: sc.result.Place, NbPlayers: s.nbPlayers, Transport: sc.result.Transport, MissionOK: s.missionOK}
		if s.endedAt != nil {
			h.EndedAt = *s.endedAt
		}
		out = append(out, h)
	}
	return out, nil
}

// ---- EventDAO / ReportDAO / NetworkDAO ----------------------------------------

func (m *Memory) InsertEvents(_ context.Context, evs []models.Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, evs...)
	return nil
}

func (m *Memory) SessionEvents(_ context.Context, sessionID string, limit int) ([]models.Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []models.Event{}
	for _, e := range m.events {
		if e.SessionID == sessionID && len(out) < limit {
			out = append(out, e)
		}
	}
	return out, nil
}

func (m *Memory) SaveReport(_ context.Context, res *models.SessionResult) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reports[res.SessionID] = *res
	return nil
}

func (m *Memory) GetReport(_ context.Context, id string) (*models.SessionResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.reports[id]
	if !ok {
		return nil, ErrNotFound
	}
	return &r, nil
}

func (m *Memory) SaveConnection(_ context.Context, c *models.ConnectionLog) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.conns = append(m.conns, *c)
	return nil
}

func (m *Memory) TransportStats(_ context.Context) ([]models.TransportStat, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	type acc struct {
		st      models.TransportStat
		rttSum  float64
		rttN    int
		minInit bool
	}
	by := map[string]*acc{}
	for _, c := range m.conns {
		a := by[c.Transport]
		if a == nil {
			a = &acc{st: models.TransportStat{Transport: c.Transport}}
			by[c.Transport] = a
		}
		a.st.Connections++
		a.st.MsgsIn += c.MsgsIn
		a.st.MsgsOut += c.MsgsOut
		a.st.BytesIn += c.BytesIn
		a.st.BytesOut += c.BytesOut
		if c.RTT.Samples > 0 {
			a.rttSum += c.RTT.Avg
			a.rttN++
			if !a.minInit || c.RTT.Min < a.st.MinRTT {
				a.st.MinRTT, a.minInit = c.RTT.Min, true
			}
			a.st.MaxRTT = max(a.st.MaxRTT, c.RTT.Max)
		}
	}
	out := []models.TransportStat{}
	for _, a := range by {
		if a.rttN > 0 {
			a.st.AvgRTT = a.rttSum / float64(a.rttN)
		}
		out = append(out, a.st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Transport < out[j].Transport })
	return out, nil
}

// Health : la mémoire répond toujours.
func (m *Memory) Health(context.Context) models.DBHealth {
	m.mu.Lock()
	defer m.mu.Unlock()
	return models.DBHealth{Name: "Mémoire", Role: "stockage temporaire (mode -storage memory)", OK: true,
		Counts: map[string]int64{"players": int64(len(m.players)), "game_sessions": int64(len(m.sessions)),
			"events": int64(len(m.events)), "connections": int64(len(m.conns))}}
}
