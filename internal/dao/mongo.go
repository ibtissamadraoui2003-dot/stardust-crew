package dao

// Implémentation MongoDB : journal des évènements, rapports de partie et
// mesures réseau (une base document convient à ces données volumineuses, de
// forme variable et rarement modifiées).

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"go.mongodb.org/mongo-driver/mongo/readpref"

	"stardust/internal/models"
)

// DefaultMongoDB est le nom de la base MongoDB par défaut.
const DefaultMongoDB = "stardust"

// Mongo implémente EventDAO, ReportDAO et NetworkDAO.
type Mongo struct {
	client  *mongo.Client
	dbName  string
	events  *mongo.Collection // un document par évènement de jeu
	reports *mongo.Collection // un document par partie terminée
	conns   *mongo.Collection // un document par connexion terminée
}

// OpenMongo se connecte à MongoDB et crée les index.
func OpenMongo(ctx context.Context, uri, dbName string) (*Mongo, error) {
	if dbName == "" {
		dbName = DefaultMongoDB
	}
	opts := options.Client().ApplyURI(uri).
		SetAppName("stardust-crew").
		SetServerSelectionTimeout(4 * time.Second).
		SetConnectTimeout(4 * time.Second)
	client, err := mongo.Connect(ctx, opts)
	if err != nil {
		return nil, err
	}
	if err := client.Ping(ctx, readpref.Primary()); err != nil {
		_ = client.Disconnect(context.Background())
		return nil, err
	}
	db := client.Database(dbName)
	m := &Mongo{
		client:  client,
		dbName:  dbName,
		events:  db.Collection("events"),
		reports: db.Collection("session_reports"),
		conns:   db.Collection("connections"),
	}
	if err := m.ensureIndexes(ctx); err != nil {
		_ = client.Disconnect(context.Background())
		return nil, err
	}
	return m, nil
}

// ensureIndexes crée les index utiles aux requêtes (sans effet s'ils existent).
func (m *Mongo) ensureIndexes(ctx context.Context) error {
	idx := func(name string, keys bson.D) mongo.IndexModel {
		return mongo.IndexModel{Keys: keys, Options: options.Index().SetName(name)}
	}
	if _, err := m.events.Indexes().CreateMany(ctx, []mongo.IndexModel{
		idx("session_time", bson.D{{Key: "sessionId", Value: 1}, {Key: "at", Value: 1}}),
		idx("type", bson.D{{Key: "type", Value: 1}}),
	}); err != nil {
		return err
	}
	if _, err := m.reports.Indexes().CreateMany(ctx, []mongo.IndexModel{
		idx("ended", bson.D{{Key: "endedAt", Value: -1}}),
		idx("player", bson.D{{Key: "players.playerId", Value: 1}}),
	}); err != nil {
		return err
	}
	_, err := m.conns.Indexes().CreateMany(ctx, []mongo.IndexModel{
		idx("transport_time", bson.D{{Key: "transport", Value: 1}, {Key: "connectedAt", Value: -1}}),
	})
	return err
}

// Close ferme la connexion.
func (m *Mongo) Close(ctx context.Context) error { return m.client.Disconnect(ctx) }

// DBName renvoie le nom de la base utilisée.
func (m *Mongo) DBName() string { return m.dbName }

// ---- EventDAO ----------------------------------------------------------------

// InsertEvents insère un lot d'évènements en une seule requête (InsertMany).
func (m *Mongo) InsertEvents(ctx context.Context, events []models.Event) error {
	if len(events) == 0 {
		return nil
	}
	docs := make([]any, len(events))
	for i := range events {
		docs[i] = events[i]
	}
	_, err := m.events.InsertMany(ctx, docs, options.InsertMany().SetOrdered(false))
	return err
}

// SessionEvents renvoie les évènements d'une session dans l'ordre chronologique.
func (m *Mongo) SessionEvents(ctx context.Context, sessionID string, limit int) ([]models.Event, error) {
	cur, err := m.events.Find(ctx, bson.D{{Key: "sessionId", Value: sessionID}},
		options.Find().SetSort(bson.D{{Key: "at", Value: 1}}).SetLimit(int64(limit)))
	if err != nil {
		return nil, err
	}
	out := []models.Event{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ---- ReportDAO ---------------------------------------------------------------

// SaveReport enregistre le rapport complet d'une partie (_id = id de session).
func (m *Mongo) SaveReport(ctx context.Context, res *models.SessionResult) error {
	_, err := m.reports.ReplaceOne(ctx, bson.D{{Key: "_id", Value: res.SessionID}}, res,
		options.Replace().SetUpsert(true))
	return err
}

// GetReport relit le rapport d'une partie.
func (m *Mongo) GetReport(ctx context.Context, sessionID string) (*models.SessionResult, error) {
	var r models.SessionResult
	err := m.reports.FindOne(ctx, bson.D{{Key: "_id", Value: sessionID}}).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// ---- NetworkDAO --------------------------------------------------------------

// SaveConnection enregistre les mesures d'une connexion terminée.
func (m *Mongo) SaveConnection(ctx context.Context, c *models.ConnectionLog) error {
	_, err := m.conns.InsertOne(ctx, c)
	return err
}

// TransportStats compare les transports avec un pipeline d'agrégation :
// regroupement par transport, moyenne des RTT (seulement pour les connexions
// qui ont des mesures), totaux de messages et d'octets.
func (m *Mongo) TransportStats(ctx context.Context) ([]models.TransportStat, error) {
	measured := func(field string) bson.D { // valeur si la connexion a des mesures, sinon null (ignoré)
		return bson.D{{Key: "$cond", Value: bson.A{
			bson.D{{Key: "$gt", Value: bson.A{"$rtt.samples", 0}}}, field, nil,
		}}}
	}
	pipeline := mongo.Pipeline{
		{{Key: "$group", Value: bson.D{
			{Key: "_id", Value: "$transport"},
			{Key: "connections", Value: bson.D{{Key: "$sum", Value: 1}}},
			{Key: "avgRtt", Value: bson.D{{Key: "$avg", Value: measured("$rtt.avg")}}},
			{Key: "minRtt", Value: bson.D{{Key: "$min", Value: measured("$rtt.min")}}},
			{Key: "maxRtt", Value: bson.D{{Key: "$max", Value: measured("$rtt.max")}}},
			{Key: "msgsIn", Value: bson.D{{Key: "$sum", Value: "$msgsIn"}}},
			{Key: "msgsOut", Value: bson.D{{Key: "$sum", Value: "$msgsOut"}}},
			{Key: "bytesIn", Value: bson.D{{Key: "$sum", Value: "$bytesIn"}}},
			{Key: "bytesOut", Value: bson.D{{Key: "$sum", Value: "$bytesOut"}}},
		}}},
		{{Key: "$sort", Value: bson.D{{Key: "_id", Value: 1}}}},
	}
	cur, err := m.conns.Aggregate(ctx, pipeline)
	if err != nil {
		return nil, err
	}
	// Décodage souple : les champs vides (null) restent à 0.
	var raw []bson.M
	if err := cur.All(ctx, &raw); err != nil {
		return nil, err
	}
	out := make([]models.TransportStat, 0, len(raw))
	for _, d := range raw {
		out = append(out, models.TransportStat{
			Transport:   asString(d["_id"]),
			Connections: int(asFloat(d["connections"])),
			AvgRTT:      asFloat(d["avgRtt"]),
			MinRTT:      asFloat(d["minRtt"]),
			MaxRTT:      asFloat(d["maxRtt"]),
			MsgsIn:      int64(asFloat(d["msgsIn"])),
			MsgsOut:     int64(asFloat(d["msgsOut"])),
			BytesIn:     int64(asFloat(d["bytesIn"])),
			BytesOut:    int64(asFloat(d["bytesOut"])),
		})
	}
	return out, nil
}

// Health : ping + nombre (estimé) de documents par collection.
func (m *Mongo) Health(ctx context.Context) models.DBHealth {
	h := models.DBHealth{Name: "MongoDB", Role: "évènements, rapports de partie, mesures réseau", Counts: map[string]int64{}}
	start := time.Now()
	if err := m.client.Ping(ctx, readpref.Primary()); err != nil {
		h.Error = err.Error()
		return h
	}
	h.LatencyMs = float64(time.Since(start).Microseconds()) / 1000
	for name, c := range map[string]*mongo.Collection{"events": m.events, "session_reports": m.reports, "connections": m.conns} {
		n, err := c.EstimatedDocumentCount(ctx)
		if err != nil {
			h.Error = err.Error()
			return h
		}
		h.Counts[name] = n
	}
	h.OK = true
	return h
}

func asFloat(v any) float64 {
	switch x := v.(type) {
	case int32:
		return float64(x)
	case int64:
		return float64(x)
	case float64:
		return x
	case int:
		return float64(x)
	}
	return 0
}

func asString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
