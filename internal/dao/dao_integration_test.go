package dao

// Tests d'intégration sur les VRAIES bases. Ils sont ignorés par défaut ; pour
// les lancer (Mac, zsh) :
//
//	export STARDUST_TEST_MYSQL='root:MOT_DE_PASSE@tcp(127.0.0.1:3306)/stardust_test'
//	export STARDUST_TEST_MONGO='mongodb://127.0.0.1:27017'
//	go test ./internal/dao -v
//
// Ils utilisent des bases « stardust_test », jamais la base du jeu.

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"stardust/internal/models"
)

func TestMySQLIntegration(t *testing.T) {
	dsn := os.Getenv("STARDUST_TEST_MYSQL")
	if dsn == "" {
		t.Skip("STARDUST_TEST_MYSQL non défini : test MySQL ignoré")
	}
	ctx := context.Background()
	db, err := OpenMySQL(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	suffix := fmt.Sprint(time.Now().UnixNano() % 1_000_000)
	a, err := db.CreatePlayer(ctx, "ta"+suffix, "h", false)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := db.CreatePlayer(ctx, "tb"+suffix, "h", true)
	if _, err := db.CreatePlayer(ctx, "TA"+suffix, "h", false); err != ErrDuplicate {
		t.Fatalf("le pseudo doit être unique sans tenir compte de la casse : %v", err)
	}
	if p, err := db.FindPlayerByName(ctx, "ta"+suffix); err != nil || p.ID != a.ID {
		t.Fatalf("recherche par pseudo : %v %v", p, err)
	}

	id := fmt.Sprintf("00000000-0000-4000-8000-%012s", suffix)
	now := time.Now().UTC()
	if err := db.CreateSession(ctx, models.SessionRecord{ID: id, Code: "T" + suffix[:3], Name: "Test", HostID: a.ID, MaxPlayers: 2, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := db.StartSession(ctx, id, now, 2); err != nil {
		t.Fatal(err)
	}
	res := &models.SessionResult{SessionID: id, Code: "T" + suffix[:3], Name: "Test", HostID: a.ID, MaxPlayers: 2,
		CreatedAt: now, StartedAt: now, EndedAt: now.Add(time.Minute), Duration: 60, EndReason: "time_up",
		MissionGoal: 500, TeamScore: 600, MissionSuccess: true,
		Players: []models.PlayerResult{
			{PlayerID: b.ID, Name: b.Name, Transport: "ws", Score: 900, Place: 1, Won: true, Dust: 30, RTT: models.RTTStats{Avg: 0.4, Samples: 5}},
			{PlayerID: a.ID, Name: a.Name, Transport: "tcp", Score: 400, Place: 2, Slot: 1},
		}}
	if err := db.SaveResults(ctx, res); err != nil {
		t.Fatal(err)
	}
	pa, _ := db.GetPlayer(ctx, a.ID)
	pb, _ := db.GetPlayer(ctx, b.ID)
	if pa.Stats.GamesPlayed != 1 || pa.Stats.BestScore != 400 || pb.Stats.Wins != 1 || pb.Stats.MissionsWon != 1 {
		t.Fatalf("statistiques : %+v / %+v", pa.Stats, pb.Stats)
	}
	ra, err := db.PlayerRanking(ctx, a.ID, "best")
	if err != nil {
		t.Fatal(err)
	}
	rb, _ := db.PlayerRanking(ctx, b.ID, "best")
	if rb.Position >= ra.Position {
		t.Fatalf("classement : %+v / %+v", rb, ra)
	}
	if _, err := db.Ranking(ctx, "avg", 5); err != nil {
		t.Fatal(err)
	}
	if h, err := db.PlayerHistory(ctx, a.ID, 5); err != nil || len(h) != 1 || h[0].Transport != "tcp" {
		t.Fatalf("historique : %+v %v", h, err)
	}
	if s, err := db.RecentSessions(ctx, 50); err != nil || len(s) == 0 {
		t.Fatalf("sessions récentes : %v", err)
	}
	if h := db.Health(ctx); !h.OK {
		t.Fatalf("santé : %+v", h)
	}
}

func TestMongoIntegration(t *testing.T) {
	uri := os.Getenv("STARDUST_TEST_MONGO")
	if uri == "" {
		t.Skip("STARDUST_TEST_MONGO non défini : test MongoDB ignoré")
	}
	ctx := context.Background()
	m, err := OpenMongo(ctx, uri, "stardust_test")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close(ctx)

	sid := fmt.Sprint("sess-", time.Now().UnixNano())
	evs := []models.Event{
		{SessionID: sid, Code: "TEST", Type: "deposit", PlayerID: 1, Player: "Ibtissam", T: 3.5, At: time.Now().UTC(), Data: map[string]any{"points": 75}},
		{SessionID: sid, Code: "TEST", Type: "hit", PlayerID: 2, Player: "Aya", T: 4, At: time.Now().UTC().Add(time.Millisecond)},
	}
	if err := m.InsertEvents(ctx, evs); err != nil {
		t.Fatal(err)
	}
	got, err := m.SessionEvents(ctx, sid, 10)
	if err != nil || len(got) != 2 || got[0].Type != "deposit" {
		t.Fatalf("évènements : %+v %v", got, err)
	}
	rep := &models.SessionResult{SessionID: sid, Code: "TEST", Name: "Test", EndedAt: time.Now().UTC(),
		Players:  []models.PlayerResult{{PlayerID: 1, Name: "Ibtissam", Score: 300}},
		Timeline: []models.TimelinePoint{{T: 10, Team: 50, Scores: map[string]int{"Ibtissam": 50}}}}
	if err := m.SaveReport(ctx, rep); err != nil {
		t.Fatal(err)
	}
	rep.Players[0].Score = 320
	if err := m.SaveReport(ctx, rep); err != nil { // remplacement (upsert)
		t.Fatal(err)
	}
	back, err := m.GetReport(ctx, sid)
	if err != nil || back.Players[0].Score != 320 || back.Timeline[0].Scores["Ibtissam"] != 50 {
		t.Fatalf("rapport : %+v %v", back, err)
	}
	for _, c := range []models.ConnectionLog{
		{Transport: "tcp", Player: "a", MsgsIn: 10, MsgsOut: 100, RTT: models.RTTStats{Avg: 0.5, Min: 0.2, Max: 1, Samples: 4}},
		{Transport: "ws", Player: "b", MsgsIn: 12, MsgsOut: 90, RTT: models.RTTStats{Avg: 0.7, Min: 0.3, Max: 2, Samples: 4}},
		{Transport: "ws", Player: "c", MsgsIn: 1},
	} {
		c := c
		if err := m.SaveConnection(ctx, &c); err != nil {
			t.Fatal(err)
		}
	}
	stats, err := m.TransportStats(ctx)
	if err != nil || len(stats) < 2 {
		t.Fatalf("agrégation par transport : %+v %v", stats, err)
	}
	if h := m.Health(ctx); !h.OK {
		t.Fatalf("santé : %+v", h)
	}
}
