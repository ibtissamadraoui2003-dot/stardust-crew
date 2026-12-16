// =====================================================================
// Stardust Crew — requêtes MongoDB (mongosh)
//
//   mongosh stardust mongo/requetes.js
//
// ou ouvrir `mongosh stardust` et copier-coller une requête.
//
//   events           un document par évènement de jeu (journal)
//   session_reports  le rapport complet de chaque partie (_id = id de session)
//   connections      les mesures réseau de chaque connexion (TCP ou WebSocket)
// =====================================================================

print("\n=== Nombre de documents par collection ===");
["events", "session_reports", "connections"].forEach((c) => print(c.padEnd(18), db.getCollection(c).countDocuments()));

print("\n=== 1. Les 10 derniers évènements de jeu ===");
db.events.find({}, { _id: 0, code: 1, type: 1, player: 1, t: 1, data: 1 })
  .sort({ at: -1 }).limit(10).forEach((e) => printjson(e));

print("\n=== 2. Les types d'évènements les plus fréquents ===");
db.events.aggregate([
  { $group: { _id: "$type", nombre: { $sum: 1 } } },
  { $sort: { nombre: -1 } },
]).forEach((e) => printjson(e));

print("\n=== 3. TCP ou WebSocket ? (agrégation des mesures réseau) ===");
db.connections.aggregate([
  { $group: {
      _id: "$transport",
      connexions: { $sum: 1 },
      rttMoyenMs: { $avg: { $cond: [{ $gt: ["$rtt.samples", 0] }, "$rtt.avg", null] } },
      rttMaxMs: { $max: "$rtt.max" },
      messagesRecus: { $sum: "$msgsIn" },
      messagesEnvoyes: { $sum: "$msgsOut" },
      octetsEnvoyes: { $sum: "$bytesOut" },
  } },
  { $sort: { _id: 1 } },
]).forEach((e) => printjson(e));

print("\n=== 4. Points déposés à la station, par joueur (journal) ===");
db.events.aggregate([
  { $match: { type: "deposit" } },
  { $group: {
      _id: "$player",
      depots: { $sum: 1 },
      points: { $sum: "$data.points" },
      soutesPleines: { $sum: { $cond: ["$data.full", 1, 0] } },
  } },
  { $sort: { points: -1 } },
]).forEach((e) => printjson(e));

print("\n=== 5. Les 10 meilleurs scores des rapports de partie ===");
db.session_reports.aggregate([
  { $unwind: "$players" },
  { $project: { _id: 0, code: 1, joueur: "$players.name", score: "$players.score",
                transport: "$players.transport", place: "$players.place" } },
  { $sort: { score: -1 } },
  { $limit: 10 },
]).forEach((e) => printjson(e));

print("\n=== 6. Le rapport de la dernière partie (sans la courbe des scores) ===");
db.session_reports.find({}, { timeline: 0 }).sort({ endedAt: -1 }).limit(1).forEach((r) => printjson(r));
