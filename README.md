# ✦ Stardust Crew — jeu multijoueur spatial

**Module « Réseaux et Backend pour le Jeu » — Master IADAIG, ENS de Fès**

Une supernova approche. Un équipage de **1 à 4 astronautes** a deux minutes pour récolter
la poussière d'étoile et les cristaux de quasar, puis les rapporter à la station spatiale
avant de manquer d'oxygène. Il faut aussi éviter les météores et un trou noir qui tourne
autour de la station.

| Exigence du projet | Où la trouver |
|---|---|
| Jeu multijoueur, côté **backend** et côté **client** | serveur `cmd/server` · clients `cmd/client` (terminal + bots) et `web/static` (navigateur) |
| **MySQL** | comptes, sessions, scores, classement — `internal/dao/mysql.go`, `sql/` |
| **MongoDB** | journal des évènements, rapports de partie, mesures réseau — `internal/dao/mongo.go`, `mongo/` |
| **Sessions de 1 à 4 joueurs** | `internal/business/sessions.go` (+ contrainte `CHECK` dans MySQL) |
| **Gestion des scores** | `internal/business/game.go` (règles) et `scores.go` (enregistrement en transaction) |
| **2 transports** testables l'un puis l'autre | **TCP** (port 7777) et **WebSocket** (port 8080, `/ws`) — `internal/transport/` |
| **Tableau de classement** | dans le jeu (terminal et navigateur) + page `http://localhost:8080/classement` + API REST |
| Thème spatial, les joueurs sont des **astronautes** | personnages dessinés : casque, visière, combinaison, bras, jambes, jetpack |

![Partie dans le navigateur](docs/jeu-navigateur.png)

---

## 1. Les règles du jeu

| | Élément | Effet |
|---|---|---|
| ✦ | **Poussière d'étoile** | 10 points. La soute contient **5 objets**. |
| ◆ | **Cristal de quasar** | 40 points. Il apparaît **près du trou noir** et disparaît au bout de 14 s. |
| ⌂ | **Station spatiale** | Les points ne comptent que **déposés à la station**. Soute pleine déposée d'un coup : **×1,5**. Elle recharge l'oxygène et son bouclier protège du trou noir. |
| O₂ | **Oxygène** | Il baisse en permanence, plus vite en turbo. À 0 : rapatriement à la station, soute renversée, **-15 points**. |
| ☄ | **Météore** | Il renverse ta soute. Les objets flottent 18 s et **n'importe qui** peut les ramasser. |
| ● | **Trou noir** | Il tourne autour de la station et attire les astronautes. Toucher son horizon : soute perdue, **-15 points**. |
| ★ | **Comète dorée** | Deux passages par partie : **+100 points** pour celui qui l'attrape. |
| 🎯 | **Mission d'équipe** | Si l'équipage dépose assez de points (4,5 pts/s par joueur, soit 550 en solo et 2 150 à 4), **+100 points pour chacun** à la fin. |
| ☀ | **Supernova** | Les 20 dernières secondes : le trou noir grossit, les météores pleuvent, les cristaux se multiplient. |

Le serveur **fait autorité** : les clients n'envoient que leur direction ; les positions, les
collisions, l'oxygène et les points sont calculés sur le serveur, 20 fois par seconde. Un
client modifié ne peut donc pas tricher sur son score.

**Les astronautes.** Dans le navigateur, chaque joueur est un personnage complet : casque à
antenne, visière à sa couleur, combinaison avec plastron, bras, jambes et sac à dos. Il se
tourne vers où il va, s'incline dans le mouvement et tourne sur lui-même quand il est
étourdi. Son jetpack crache une flamme orange (bleue en turbo) à l'opposé de sa direction, et
les objets ramassés gravitent autour de lui. Dans le terminal, c'est un petit personnage
`(o)` sur `/1\` : casque, visière colorée, combinaison numérotée et flamme `~`.

![Les astronautes](docs/astronautes.png)

---

## 2. Installation sur le Mac (une seule fois)

Ouvre l'application **Terminal**. Toutes les commandes se tapent dans **zsh**, le shell par
défaut du Mac.

### 2.1 Go (1.22 ou plus récent)

```bash
go version            # si la commande n'existe pas :
brew install go
```

### 2.2 MySQL

**Si MySQL est déjà installé avec l'installateur officiel** (dossier `/usr/local/mysql`) :
- démarre-le dans **Réglages Système → MySQL → Start MySQL Server** ;
- ou dans le terminal : `sudo /usr/local/mysql/support-files/mysql.server start`.

Pour avoir la commande `mysql` dans le terminal :

```bash
echo 'export PATH="/usr/local/mysql/bin:$PATH"' >> ~/.zshrc && source ~/.zshrc
mysql -u root -p        # tape ton mot de passe root, puis : exit
```

**Si MySQL n'est pas installé :** `brew install mysql` puis `brew services start mysql`.
Avec Homebrew, l'utilisateur `root` n'a pas de mot de passe. N'installe pas un deuxième
MySQL si tu en as déjà un : les deux se disputeraient le port 3306.

> Tu n'as rien à créer à la main : au premier démarrage, le serveur crée la base
> `stardust`, ses 3 tables et la vue de classement.

### 2.3 MongoDB

```bash
brew tap mongodb/brew
brew update
brew install mongodb-community@8.0
brew services start mongodb-community@8.0
mongosh --eval 'db.runCommand({ping: 1})'     # doit afficher { ok: 1 }
```

`mongosh`, le shell MongoDB, est installé avec le serveur.

### 2.4 Le projet

```bash
cd ~/Downloads/stardust-crew      # le dossier décompressé
go mod tidy                       # télécharge les drivers MySQL, MongoDB et WebSocket
```

`go mod tidy` a besoin d'Internet la première fois. Il crée le fichier `go.sum`.

> **Variante sans rien installer :** avec Docker Desktop, `docker compose up -d` démarre
> MySQL (port 3307) et MongoDB. Utilise alors `export STARDUST_MYSQL='root:stardust@tcp(127.0.0.1:3307)/stardust'`.

---

## 3. Lancer le serveur

**Onglet 1 du terminal.** Mets ton vrai mot de passe MySQL entre les guillemets simples.
Les guillemets simples protègent les caractères spéciaux comme `!` ou `$`.

```bash
export STARDUST_MYSQL='root:TON_MOT_DE_PASSE@tcp(127.0.0.1:3306)/stardust'
go run ./cmd/server
```

Le serveur est prêt quand ce cadre s'affiche :

```
   ✦ · ˚  ✧  S T A R D U S T   C R E W  ✧  ˚ · ✦
   Transport 1 — TCP        localhost:7777   (client terminal)
   Transport 2 — WebSocket  ws://localhost:8080/ws
   Jouer dans le navigateur http://localhost:8080
   Tableau de classement    http://localhost:8080/classement
   Stockage  MySQL root@127.0.0.1:3306 (base stardust) + MongoDB 127.0.0.1:27017 (base stardust)
   Serveur prêt !
```

- **Arrêter le serveur :** `Ctrl+C`. Les parties en cours sont terminées et enregistrées.
- **Si macOS demande d'accepter les connexions entrantes :** clique sur **Autoriser**. C'est utile pour jouer à plusieurs sur le Wi-Fi.
- **Pour une démonstration sans base de données :** `go run ./cmd/server -storage memory`.
- **Pour des parties plus courtes pendant les tests :** `go run ./cmd/server -duration 60`.

---

## 4. Test n°1 — transport TCP (client terminal)

**Onglet 2** (`Cmd+T`). Agrandis la fenêtre du terminal (au moins 64 × 22, idéalement en
plein écran avec `Ctrl+Cmd+F`).

```bash
go run ./cmd/client
```

1. Choisis un pseudo et un mot de passe. Le compte est créé à la première connexion.
2. Appuie sur **C**, puis sur **4** : tu crées une session de 4 places dont tu es l'hôte. Son **code** s'affiche, par exemple `K7QX`.
3. **Onglet 3** : ajoute 3 astronautes pilotés par l'ordinateur, eux aussi en TCP :
   ```bash
   go run ./cmd/client -bots 3 -join K7QX
   ```
   Tu peux aussi faire entrer un 2ᵉ humain : `go run ./cmd/client -name Aya`, puis **J** et le code.
4. La session est pleine : la partie démarre seule après un compte à rebours de 3 secondes. Avec moins de 4 joueurs, l'hôte appuie sur **S**.

**Touches du terminal :**

| Touche | Action |
|---|---|
| Flèches, **ZQSD** (AZERTY) ou **WASD** | Choisir la direction. L'astronaute continue tout seul dans cette direction. ↑ puis → donne la diagonale ↗. La flèche opposée annule la direction. |
| **Espace** | S'arrêter |
| **B** | Turbo (activer ou désactiver). Il consomme plus d'oxygène. |
| **1 à 4** | Messages rapides : Salut, Suivez-moi, À l'aide, Bien joué |
| **Échap** | Quitter la partie (ton score est gardé) |

**Lire la carte :**
- `(o)` sur `/1\` : un astronaute. Ton casque est jaune.
- `*` poussière · `◆` cristal · `o` bulle d'O₂ · `¤` comète.
- `#` météore · `@` trou noir · `▒▒/▓▓▓\▒▒` la station.

![Le client terminal](docs/jeu-terminal.png)

---

## 5. Test n°2 — transport WebSocket (navigateur)

1. Ouvre **http://localhost:8080** dans Safari ou Chrome.
2. Connecte-toi, puis clique sur **Créer** (4 joueurs). Le code s'affiche en grand.
3. Dans un terminal, ajoute des bots, **en WebSocket** cette fois :
   ```bash
   go run ./cmd/client -bots 3 -join K7QX -transport ws
   ```
4. Joue avec **ZQSD** (ou WASD ou les flèches), **Maj** pour le turbo, **1 à 4** pour les messages et **M** pour couper le son.

Le client terminal peut, lui aussi, utiliser WebSocket : `go run ./cmd/client -transport ws`.
C'est la meilleure façon de comparer les deux transports avec exactement le même client.

> **Pourquoi deux transports ?** Un navigateur ne sait pas ouvrir de connexion **TCP brute** :
> il ne parle que HTTP et **WebSocket**. Le client terminal peut utiliser les deux. Une même
> session peut mélanger des joueurs TCP et WebSocket. Le transport de chacun s'affiche dans
> la salle d'attente et dans le jeu, et il est enregistré dans MySQL et MongoDB.

| | **TCP** (transport 1) | **WebSocket** (transport 2) |
|---|---|---|
| Connexion | `net.Dial("tcp", "hôte:7777")` | requête HTTP « Upgrade », puis la même connexion TCP |
| Découpage des messages | à faire soi-même : **1 message JSON par ligne** (`\n`) | fait par le protocole : **1 message par trame** |
| Coût par message | 1 octet (`\n`) | 2 à 4 octets d'en-tête de trame, plus un masque de 4 octets côté client |
| Livraison | fiable et dans l'ordre | fiable et dans l'ordre (WebSocket repose sur TCP) |
| Clients | terminal, bots, `nc localhost 7777` | navigateur, terminal (`-transport ws`), bots |

---

## 6. Comparer les deux transports

1. Joue une partie en TCP avec `go run ./cmd/client -bots 4`.
2. Joue une partie en WebSocket avec `go run ./cmd/client -bots 4 -transport ws`.
3. Compare les résultats :
   - **Dans le terminal :** les bots affichent un résumé (RTT moyen et maximal, messages, octets).
   - **http://localhost:8080/classement**, section **« TCP ou WebSocket ? »** : une agrégation MongoDB de toutes les connexions.
   - **MongoDB :** `mongosh stardust mongo/requetes.js`, requête n° 3.
   - **MySQL :** `sql/requetes.sql`, requête n° 5 (ping moyen enregistré avec chaque score).

Comment le RTT (temps d'aller-retour) est mesuré :
1. Chaque client envoie un `ping` par seconde avec son heure.
2. Le serveur la renvoie aussitôt dans un `pong`. La différence donne le RTT.
3. Le client transmet le RTT mesuré dans le ping suivant. Le serveur l'enregistre (collection `connections`, colonne `session_scores.avg_rtt_ms`).

En local, les deux transports sont sous la milliseconde. Les écarts deviennent visibles en
Wi-Fi, entre deux machines.

---

## 7. Le tableau de classement

Le classement est calculé par **MySQL** avec la fonction de fenêtrage `RANK()` : les joueurs
à égalité ont la même place. On peut trier selon 4 critères :
- **meilleur score**, la colonne `best_score` (tri par défaut) ;
- **score total** ;
- **victoires** ;
- **score moyen**.

Une victoire compte quand on est 1ᵉʳ d'une session d'au moins 2 joueurs.

| Où ? | Comment |
|---|---|
| Navigateur | Panneau « Classement galactique » du lobby, avec ta ligne en surbrillance |
| Page dédiée | **http://localhost:8080/classement** : classement, comparaison des transports, dernières sessions, mise à jour toutes les 5 s |
| Terminal | Touche **R** : touches 1 à 4 pour changer de tri. Ou `go run ./cmd/client -ranking` |
| API REST | `curl 'http://localhost:8080/api/ranking?by=total&limit=10'` |
| SQL | `SELECT * FROM v_ranking;` |

Chaque joueur reçoit aussi un **grade** d'après son score total : Cadet de l'espace, Pilote,
Navigateur stellaire, Commandant, puis Amiral galactique.

![Classement](docs/classement.png)

---

## 8. Vérifier ce qui est enregistré

**MySQL** :

```bash
mysql -u root -p stardust < sql/requetes.sql
```

Les requêtes affichent :
- le classement ;
- les sessions et leurs gagnants ;
- les scores d'une session ;
- le ping par transport ;
- les sessions selon leur nombre de joueurs (1 à 4) ;
- l'historique d'un joueur.

**MongoDB** :

```bash
mongosh stardust mongo/requetes.js
```

Les requêtes affichent :
- les derniers évènements et leurs types ;
- la comparaison TCP / WebSocket ;
- les points déposés par joueur ;
- les meilleurs scores des rapports ;
- le rapport complet de la dernière partie.

**API REST** (dans le navigateur ou avec `curl`) :

| Route | Contenu | Base |
|---|---|---|
| `GET /api/health` | état du serveur, des bases (temps de réponse, nombre de lignes et de documents) | les deux |
| `GET /api/ranking?by=best&limit=20` | classement (`best`, `total`, `wins`, `avg`) | MySQL |
| `GET /api/sessions` | sessions en cours | mémoire du serveur |
| `GET /api/sessions/history` | dernières sessions | MySQL |
| `GET /api/sessions/{id}/report` | rapport complet d'une partie | MongoDB |
| `GET /api/sessions/{id}/events` | journal d'une partie | MongoDB |
| `GET /api/players/{pseudo}` | fiche d'un joueur, avec son historique | MySQL |
| `GET /api/stats/transports` | comparaison TCP / WebSocket | MongoDB |

---

## 9. Architecture

Le serveur suit l'architecture en couches du module, comme ArenaGo :

```
 Navigateur ──WebSocket──┐
 Terminal / bots ─TCP────┤
                         ▼
  ⑤ TRANSPORT   internal/transport   tcp.go · websocket.go · http.go     (octets ⇄ messages)
  ④ CONTRÔLEUR  internal/controller  hub.go (protocole) · rest.go (API REST)
  ③ PARSING     internal/parsing     décodage + validation de chaque message
  ② MÉTIER      internal/business    auth · sessions · moteur de jeu · scores · classement
  ① DAO         internal/dao         interfaces → mysql.go | mongo.go | memory.go
                         │
          ┌──────────────┴──────────────┐
        MySQL                        MongoDB
  players, game_sessions,      events, session_reports,
  session_scores, v_ranking    connections
```

Les dépendances sont strictes :
- chaque couche n'appelle que celle du dessous ;
- la couche métier ne connaît que les **interfaces** DAO, donc on peut remplacer une base sans la toucher ;
- le contrôleur ignore quel transport lui parle.

| Fichier | Rôle |
|---|---|
| `cmd/server/main.go` | Lit la configuration, assemble les couches, affiche le cadre de démarrage, arrêt propre |
| `internal/models/` | Structures partagées : joueurs, sessions, résultats, protocole, état du monde |
| `internal/parsing/parsing.go` | Valide chaque message reçu : pseudo, code de session, nombre de joueurs de 1 à 4, direction... |
| `internal/business/sessions.go` | Cycle de vie des sessions : création, code, entrée, sortie, hôte, départ, fin |
| `internal/business/game.go` | Moteur de jeu : physique avec inertie, gravité du trou noir, objets, dangers, scores |
| `internal/business/scores.go` | Enregistrement d'une partie : transaction MySQL, puis rapport MongoDB |
| `internal/business/ranking.go` | Classement et grades |
| `internal/business/events.go` | Journal MongoDB **asynchrone, par lots** : la boucle de jeu n'attend jamais la base |
| `internal/business/auth.go` | Comptes ; mots de passe hachés avec PBKDF2-SHA256 et un sel aléatoire |
| `internal/controller/hub.go` | Un `Client` par connexion : aiguille chaque message vers le bon service |
| `internal/controller/rest.go` | API REST |
| `internal/transport/tcp.go` | Transport n° 1 : TCP, un message JSON par ligne |
| `internal/transport/websocket.go` | Transport n° 2 : WebSocket, un message par trame |
| `internal/dao/mysql.go` | SQL : schéma, transaction, classement avec `RANK() OVER` |
| `internal/dao/mongo.go` | MongoDB : `InsertMany`, index, `ReplaceOne` (upsert), pipeline d'agrégation |
| `internal/dao/memory.go` | Les mêmes interfaces en mémoire (tests, `-storage memory`) |
| `cmd/client/` | Client terminal (`tui.go`), réseau TCP/WS (`net.go`), bots et leur IA (`bot.go`) |
| `web/static/` | Client navigateur : `index.html`, `style.css`, `app.js` (canvas, sons, interpolation), `ranking.html` |
| `sql/`, `mongo/` | Schéma et requêtes de vérification |
| `*_test.go` | Tests automatiques |

---

## 10. Le protocole réseau

Le même format JSON circule sur les deux transports : `{"type": "...", "data": {...}}`.
Tu peux l'essayer à la main en TCP :

```bash
nc localhost 7777
{"type":"ping","data":{"id":1,"t":42}}
```

Le serveur répond `{"type":"pong","data":{"id":1,"t":42,...}}`.

| Client → serveur | Données | Réponse |
|---|---|---|
| `hello` | `name`, `password`, `client` | `welcome` (compte créé si nouveau) ou `error` |
| `ping` | `id`, `t`, `rtt` | `pong` |
| `list_sessions` | — | `sessions` |
| `create_session` | `name`, `maxPlayers` (1 à 4) | `session` |
| `join_session` | `code` | `session` |
| `quick_join` | — | `session` (session ouverte la plus remplie, sinon une nouvelle) |
| `leave_session` | — | `left` |
| `start_session` | — (hôte seulement) | `countdown` 3, 2, 1, puis `game_start` |
| `input` | `dx`, `dy` (de -1 à 1), `boost` | — (le serveur garde la dernière direction) |
| `emote` | `id` (0 à 3) | `emote` diffusé à la session |
| `ranking` | `by`, `limit` | `ranking` (avec ta ligne `you`) |
| `bye` | — | fermeture |

Pendant une partie, le serveur envoie aussi :

| Message | Quand | Contenu |
|---|---|---|
| `state` | 20 fois par seconde | astronautes, météores, comètes, trou noir, temps, score d'équipe |
| `items` | quand les objets changent | liste des objets (envoi « par différence ») |
| `event` | à chaque évènement | dépôt, choc, comète, mission, supernova... |
| `game_over` | à la fin | résultats, places, nouveaux records, place au classement général |

Le navigateur **interpole** les positions entre deux états, ce qui donne une animation fluide
à 60 images par seconde à partir de 20 messages par seconde.

**Sécurité.** Chaque connexion a des limites :
- taille d'un message : 16 Ko au maximum ;
- débit des `input` : 60 par seconde au maximum (seau à jetons) ;
- délai d'inactivité : 45 s, après quoi la connexion est fermée ;
- file d'envoi bornée : un client trop lent est déconnecté plutôt que de bloquer la partie.

Un compte n'a qu'une seule connexion : une reconnexion remplace l'ancienne.

---

## 11. Les sessions (1 à 4 joueurs)

```
 create_session ─► WAITING ──(l'hôte lance, ou la session est pleine)──► COUNTDOWN 3 s ─► PLAYING 2 min ─► FINISHED
                     │ join_session / quick_join (refusé si pleine ou déjà lancée)              │
                     └─(tout le monde est parti)─► ABORTED       (départs en jeu : score gardé)─┘
```

- **Code de session** : 4 caractères sans `I`, `O`, `0` ni `1`, pour qu'on ne les confonde pas. Il est unique parmi les sessions actives.
- **Nombre de joueurs** : de 1 à 4, contrôlé à 3 niveaux :
  - le parsing refuse `maxPlayers` hors de 1 à 4 ;
  - la couche métier refuse d'entrer dans une session pleine ;
  - MySQL a la contrainte `CHECK (max_players BETWEEN 1 AND 4)`.
- **Départ automatique** quand la session est pleine. Une session d'**1 joueur** démarre donc tout de suite (partie solo).
- **Hôte** : s'il quitte la salle d'attente, le joueur suivant devient l'hôte.
- **Départ en pleine partie** : l'astronaute disparaît, son score est enregistré avec la mention `left_early`. Si tout le monde part, la partie s'arrête (`all_left`).
- **Persistance** : chaque étape est inscrite dans MySQL (`game_sessions.status`) et dans le journal MongoDB (`session_created`, `player_joined`, `session_started`, `player_left`, `session_finished`...).

---

## 12. Les scores

**Pendant la partie**, le serveur calcule les points de chaque dépôt :
- poussière : 10 pts ;
- cristal : 40 pts ;
- soute pleine déposée d'un coup : ×1,5.

Il y ajoute les comètes (+100) et retire les pénalités (-15).

**À la fin**, il calcule le bilan :
- bonus de mission (+100 chacun si l'objectif d'équipe est atteint) ;
- place de chacun : score, puis cristaux, puis poussière ;
- gagnant : le 1ᵉʳ, s'il y a au moins 2 joueurs.

**Enregistrement :**
1. **MySQL, dans UNE transaction :**
   - la session passe à `finished` ;
   - une ligne par joueur est ajoutée dans `session_scores` ;
   - les statistiques cumulées de `players` sont mises à jour (parties, victoires, total, meilleur score avec `GREATEST`...).

   Soit tout est écrit, soit rien.
2. **MongoDB :** le rapport complet est enregistré dans `session_reports`. Il contient les joueurs, leurs statistiques détaillées, leur RTT et la courbe des scores toutes les 10 s.

À la fin, chaque joueur voit s'il a battu son record personnel et sa nouvelle place au
classement général.

**Pourquoi deux bases ?**
- **MySQL** garde ce qui doit rester cohérent et s'interroge en SQL : unicité des pseudos, clés étrangères, transactions, classement.
- **MongoDB** garde les données volumineuses et de forme variable :
  - un document par évènement de jeu, avec un champ `data` libre ;
  - un rapport imbriqué par partie ;
  - les mesures réseau de chaque connexion.

---

## 13. Options

**Serveur :** `go run ./cmd/server [options]`

| Option | Variable d'environnement | Défaut |
|---|---|---|
| `-mysql` | `STARDUST_MYSQL` | `root:@tcp(127.0.0.1:3306)/stardust` |
| `-mongo` | `STARDUST_MONGO` | `mongodb://127.0.0.1:27017` |
| `-mongo-db` | `STARDUST_MONGO_DB` | `stardust` |
| `-tcp` / `-http` | `STARDUST_TCP` / `STARDUST_HTTP` | `:7777` / `:8080` |
| `-storage` | `STARDUST_STORAGE` | `db` (`memory` = sans base) |
| `-duration` | `STARDUST_DURATION` | `120` secondes |
| `-tick` / `-countdown` | — | `20` par seconde / `3` secondes |

**Client :** `go run ./cmd/client [options]`

| Option | Effet |
|---|---|
| `-transport tcp` / `-transport ws` | Choisir le transport (TCP par défaut) |
| `-server 192.168.1.20` | Se connecter à un autre Mac du réseau local |
| `-name Aya -pass 1234` | Pseudo et mot de passe, sans les questions au démarrage |
| `-create -max 2` / `-join K7QX` / `-quick` | Créer, rejoindre ou partie rapide dès la connexion |
| `-bots 3` | Lancer 3 bots au lieu de jouer (avec `-join`, `-quick` ou leur propre session) |
| `-games 5` | Bots : nombre de parties (0 = sans fin) |
| `-ranking` | Afficher le classement et quitter |

Le `Makefile` propose des raccourcis : `make server`, `make client`, `make client-ws`,
`make bots`, `make bots-ws`, `make test`.

---

## 14. Tests automatiques

```bash
go test ./...
```

Les tests ne demandent aucune base de données. Ils vérifient :
- **le parsing** : messages valides et refusés ;
- **le moteur** : soute pleine ×1,5, météore, asphyxie, bouclier de la station, mission, gagnant ;
- **les sessions** : hôte, code inconnu, transfert d'hôte, partie rapide, 5ᵉ joueur refusé, partie solo enregistrée et classée ;
- **un test de bout en bout** : un vrai serveur, un joueur en **TCP** et un en **WebSocket** dans la même partie, résultats, classement par le protocole et par l'API REST, mesures réseau des deux transports.

Les tests sur les **vraies bases** se lancent séparément. Ils utilisent des bases `stardust_test` :

```bash
export STARDUST_TEST_MYSQL='root:TON_MOT_DE_PASSE@tcp(127.0.0.1:3306)/stardust_test'
export STARDUST_TEST_MONGO='mongodb://127.0.0.1:27017'
go test ./internal/dao -v
```

---

## 15. Jouer à plusieurs sur le même réseau

Le cadre de démarrage du serveur affiche l'adresse du Mac, par exemple `192.168.1.20`.
- **Depuis un autre ordinateur ou une tablette :** ouvrir **http://192.168.1.20:8080**.
- **Depuis un autre terminal :** `go run ./cmd/client -server 192.168.1.20` (TCP) ou `... -transport ws`.

Si personne n'arrive à se connecter, ouvre **Réglages Système → Réseau → Coupe-feu** et
autorise les connexions entrantes pour le serveur.

---

## 16. Dépannage

| Problème | Solution |
|---|---|
| `connexion MySQL impossible ... Access denied` | Mauvais mot de passe dans `STARDUST_MYSQL`. Pense aux **guillemets simples** autour. |
| `connexion MySQL impossible ... connection refused` | MySQL n'est pas démarré : voir § 2.2. |
| `connexion MongoDB impossible` | `brew services start mongodb-community@8.0`, puis `brew services list` pour vérifier. |
| `missing go.sum entry` | Lance `go mod tidy` dans le dossier du projet et attends la fin. |
| `impossible d'ouvrir le port ... address already in use` | Un autre serveur tourne déjà. Trouve-le avec `lsof -i :8080` ou `lsof -i :7777`, puis ferme-le avec `Ctrl+C`. |
| Le terminal affiche « Agrandis la fenêtre » | Agrandis la fenêtre ou passe en plein écran (`Ctrl+Cmd+F`). |
| L'astronaute du terminal ne s'arrête pas | C'est normal : il garde sa direction. **Espace** l'arrête. |
| `erreur : ... connection refused` côté client | Le serveur n'est pas lancé (onglet 1). |
| Les bots disent « aucune session ouverte avec ce code » | Vérifie le code (4 caractères), et que la session n'a pas déjà démarré. |
| Pas de son dans le navigateur | Touche **M**. Le son démarre après le premier clic, c'est une règle des navigateurs. |
