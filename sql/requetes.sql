-- =====================================================================
-- Stardust Crew — requêtes SQL utiles pour vérifier les données (MySQL)
--   mysql -u root -p stardust < sql/requetes.sql
-- ou copier-coller une requête dans mysql / MySQL Workbench.
-- =====================================================================
USE stardust;

-- 1. Le tableau de classement (vue v_ranking, triée par meilleur score)
SELECT * FROM v_ranking ORDER BY rang LIMIT 10;

-- 2. Classement par score total, avec la fonction de fenêtrage RANK()
SELECT RANK() OVER (ORDER BY total_score DESC) AS rang,
       username, total_score, games_played, wins, missions_won
FROM players
WHERE games_played > 0
ORDER BY rang
LIMIT 10;

-- 3. Les dernières sessions : hôte, nombre de joueurs, mission, gagnant
SELECT s.code, s.name, h.username AS hote, s.nb_players, s.max_players, s.status,
       s.team_score, s.mission_goal, s.mission_ok, w.username AS gagnant, s.ended_at
FROM game_sessions s
JOIN players h      ON h.id = s.host_id
LEFT JOIN players w ON w.id = s.winner_id
ORDER BY s.created_at DESC
LIMIT 10;

-- 4. Le détail des scores de la dernière session terminée
SELECT sc.place, p.username, sc.score, sc.transport, sc.dust, sc.crystals,
       sc.comets, sc.deposits, sc.hits, sc.avg_rtt_ms, sc.left_early
FROM session_scores sc
JOIN players p ON p.id = sc.player_id
WHERE sc.session_id = (SELECT id FROM game_sessions WHERE status = 'finished'
                       ORDER BY ended_at DESC LIMIT 1)
ORDER BY sc.place;

-- 5. TCP ou WebSocket ? Ping moyen et score moyen par transport
SELECT transport,
       COUNT(*)                   AS participations,
       ROUND(AVG(avg_rtt_ms), 3)  AS rtt_moyen_ms,
       ROUND(MAX(avg_rtt_ms), 3)  AS rtt_max_ms,
       ROUND(AVG(score))          AS score_moyen
FROM session_scores
GROUP BY transport;

-- 6. Les sessions selon leur nombre de joueurs (de 1 à 4)
SELECT nb_players AS joueurs, COUNT(*) AS sessions, ROUND(AVG(team_score)) AS score_equipe_moyen
FROM game_sessions
WHERE status = 'finished'
GROUP BY nb_players
ORDER BY nb_players;

-- 7. Combien de sessions dans chaque état (waiting, playing, finished, aborted)
SELECT status, COUNT(*) AS sessions FROM game_sessions GROUP BY status;

-- 8. Historique d'un joueur (remplace 'Ibtissam' par ton pseudo)
SELECT s.code, s.name, sc.score, sc.place, s.nb_players, sc.transport, s.ended_at
FROM session_scores sc
JOIN game_sessions s ON s.id = sc.session_id
JOIN players p       ON p.id = sc.player_id
WHERE p.username = 'Ibtissam'
ORDER BY s.ended_at DESC;

-- 9. Démonstration de la contrainte « 1 à 4 joueurs » (à décommenter) :
--    MySQL refuse la ligne car max_players = 5 viole chk_sessions_max.
-- INSERT INTO game_sessions (id, code, name, host_id, max_players, created_at)
-- VALUES (UUID(), 'TEST', 'test', (SELECT MIN(id) FROM players), 5, NOW());
