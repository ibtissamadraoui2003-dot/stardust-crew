// Serveur de STARDUST CREW — jeu multijoueur spatial (1 à 4 astronautes).
//
// Ce fichier est le POINT D'ENTRÉE : il lit la configuration puis assemble les
// couches de l'architecture, de la plus basse à la plus haute :
//
//	① DAO        internal/dao         MySQL (comptes, sessions, scores) + MongoDB (journaux)
//	② Business   internal/business    comptes, sessions, moteur de jeu, scores, classement
//	③ Parsing    internal/parsing     décodage et validation des messages
//	④ Controller internal/controller  routage des messages + API REST
//	⑤ Transport  internal/transport   TCP (port 7777) + HTTP/WebSocket (port 8080)
//
// Lancement (Mac, terminal zsh) :
//
//	export STARDUST_MYSQL='root:MOT_DE_PASSE@tcp(127.0.0.1:3306)/stardust'
//	go run ./cmd/server
//
// Sans base de données (démonstration rapide) : go run ./cmd/server -storage memory
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/go-sql-driver/mysql"

	"stardust/internal/business"
	"stardust/internal/controller"
	"stardust/internal/dao"
	"stardust/internal/models"
	"stardust/internal/transport"
	"stardust/web"
)

const version = "1.0.0"

// env renvoie la variable d'environnement key, ou def si elle est vide.
func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(key)); err == nil {
		return v
	}
	return def
}

func main() {
	// ---- Configuration : options ou variables d'environnement ----------------
	httpAddr := flag.String("http", env("STARDUST_HTTP", ":8080"), "adresse HTTP : client web + WebSocket (/ws) + API REST")
	tcpAddr := flag.String("tcp", env("STARDUST_TCP", ":7777"), "adresse du transport TCP")
	storage := flag.String("storage", env("STARDUST_STORAGE", "db"), "stockage : db (MySQL + MongoDB) ou memory (sans base)")
	mysqlDSN := flag.String("mysql", env("STARDUST_MYSQL", "root:@tcp(127.0.0.1:3306)/stardust"),
		"DSN MySQL : utilisateur:motdepasse@tcp(hôte:port)/base")
	mongoURI := flag.String("mongo", env("STARDUST_MONGO", "mongodb://127.0.0.1:27017"), "URI MongoDB")
	mongoDB := flag.String("mongo-db", env("STARDUST_MONGO_DB", dao.DefaultMongoDB), "nom de la base MongoDB")
	duration := flag.Int("duration", envInt("STARDUST_DURATION", 120), "durée d'une partie en secondes")
	tick := flag.Int("tick", 20, "mises à jour du monde par seconde")
	countdown := flag.Int("countdown", 3, "compte à rebours avant le départ (s)")
	flag.Parse()

	log.SetFlags(log.Ltime)
	if *duration < 10 || *duration > 1800 {
		log.Fatal("-duration doit être entre 10 et 1800 secondes")
	}
	if *tick < 5 || *tick > 60 {
		log.Fatal("-tick doit être entre 5 et 60")
	}

	// ---- ① DAO : connexion aux bases --------------------------------------------
	var store *dao.Store
	var dbInfo string
	switch *storage {
	case "memory":
		store = dao.NewMemoryStore()
		dbInfo = "EN MÉMOIRE (rien n'est conservé à l'arrêt)"
	case "db":
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		my, err := dao.OpenMySQL(ctx, *mysqlDSN)
		if err != nil {
			cancel()
			fatalDB("MySQL", err)
		}
		mg, err := dao.OpenMongo(ctx, *mongoURI, *mongoDB)
		cancel()
		if err != nil {
			_ = my.Close()
			fatalDB("MongoDB", err)
		}
		store = dao.NewDBStore(my, mg)
		dbInfo = fmt.Sprintf("MySQL %s (base %s) + MongoDB %s (base %s)", safeDSN(*mysqlDSN), my.DBName(),
			strings.TrimPrefix(*mongoURI, "mongodb://"), mg.DBName())
	default:
		log.Fatalf("-storage inconnu : %q (db ou memory)", *storage)
	}

	// ---- ② Business : services métier -------------------------------------------
	events := business.NewEventLogger(store.Events)
	scores := business.NewScoreService(store)
	ranking := business.NewRankingService(store.Scores)
	sessions := business.NewSessionManager(store, events, scores, business.GameConfig{
		Duration: time.Duration(*duration) * time.Second, TickRate: *tick, Countdown: *countdown,
	})

	// ---- ③④ Parsing + Controller ------------------------------------------------
	hub := controller.NewHub(controller.Services{
		Auth:     business.NewAuthService(store.Players),
		Sessions: sessions,
		Ranking:  ranking,
		History:  business.NewHistoryService(store, ranking),
		Network:  business.NewNetworkService(store.Network),
		Events:   events,
		Store:    store,
	}, models.ServerInfo{Name: "Stardust Crew", Version: version, Storage: store.Kind, TickRate: *tick, Duration: *duration})

	// ---- ⑤ Transports : TCP + HTTP/WebSocket --------------------------------------
	tcpSrv, err := transport.ListenTCP(*tcpAddr, hub)
	if err != nil {
		log.Fatalf("impossible d'ouvrir le port TCP %s : %v\n→ un autre serveur tourne déjà ? (ferme-le avec Ctrl+C ou change -tcp)", *tcpAddr, err)
	}
	httpSrv, err := transport.ListenHTTP(*httpAddr, hub, web.Static(), hub)
	if err != nil {
		log.Fatalf("impossible d'ouvrir le port HTTP %s : %v\n→ un autre serveur tourne déjà ? (ferme-le avec Ctrl+C ou change -http)", *httpAddr, err)
	}
	banner(port(httpSrv.Addr()), port(tcpSrv.Addr()), dbInfo, *duration)

	// ---- Arrêt propre sur Ctrl+C ---------------------------------------------------
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
	log.Println("arrêt du serveur : enregistrement des parties en cours...")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	sessions.Shutdown(ctx)             // les parties en cours se terminent et sont enregistrées
	time.Sleep(300 * time.Millisecond) // laisse partir les derniers messages
	tcpSrv.Close()
	_ = httpSrv.Shutdown(ctx)
	events.Close() // vide le journal dans MongoDB
	if err := store.Close(ctx); err != nil {
		log.Printf("fermeture des bases : %v", err)
	}
	log.Println("serveur arrêté. À bientôt, astronaute !")
}

// fatalDB affiche une erreur de connexion avec une piste de solution.
func fatalDB(name string, err error) {
	msg := err.Error()
	hint := ""
	var me *mysql.MySQLError
	switch {
	case errors.As(err, &me) && me.Number == 1045:
		hint = "mot de passe MySQL refusé : vérifie STARDUST_MYSQL (utilisateur:motdepasse@tcp(127.0.0.1:3306)/stardust)"
	case name == "MySQL" && strings.Contains(msg, "refused"):
		hint = "MySQL n'est pas démarré : Réglages Système → MySQL → « Start MySQL Server »\n   (ou : sudo /usr/local/mysql/support-files/mysql.server start ; avec Homebrew : brew services start mysql)"
	case name == "MongoDB":
		hint = "MongoDB n'est pas démarré : brew services start mongodb-community@8.0\n   (vérifie avec : mongosh --eval 'db.runCommand({ping:1})')"
	default:
		hint = "vérifie que le serveur " + name + " est démarré et que l'adresse est correcte"
	}
	log.Printf("connexion %s impossible : %v", name, err)
	log.Printf("→ %s", hint)
	log.Fatalf("→ pour tester sans base de données : go run ./cmd/server -storage memory")
}

// safeDSN masque le mot de passe d'un DSN MySQL.
func safeDSN(dsn string) string {
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		return "?"
	}
	return fmt.Sprintf("%s@%s", cfg.User, cfg.Addr)
}

func port(a net.Addr) int {
	if t, ok := a.(*net.TCPAddr); ok {
		return t.Port
	}
	return 0
}

// lanIPs renvoie les adresses IPv4 du Mac sur le réseau local.
func lanIPs() []string {
	var out []string
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok && !ipn.IP.IsLoopback() && ipn.IP.To4() != nil && ipn.IP.IsPrivate() {
			out = append(out, ipn.IP.String())
		}
	}
	return out
}

func banner(httpPort, tcpPort int, dbInfo string, duration int) {
	c, b, d, r := "\x1b[96m", "\x1b[1m", "\x1b[2m", "\x1b[0m"
	fmt.Println()
	fmt.Println(c + "   ✦ · ˚  ✧  S T A R D U S T   C R E W  ✧  ˚ · ✦" + r)
	fmt.Println(d + "   jeu multijoueur spatial — serveur v" + version + r)
	fmt.Println()
	fmt.Printf("   %sTransport 1 — TCP%s        localhost:%d   %s(client terminal)%s\n", b, r, tcpPort, d, r)
	fmt.Printf("   %sTransport 2 — WebSocket%s  ws://localhost:%d/ws\n", b, r, httpPort)
	fmt.Printf("   %sJouer dans le navigateur%s http://localhost:%d\n", b, r, httpPort)
	fmt.Printf("   %sTableau de classement%s    http://localhost:%d/classement\n", b, r, httpPort)
	fmt.Printf("   %sAPI REST%s                 http://localhost:%d/api/health\n", b, r, httpPort)
	for _, ip := range lanIPs() {
		fmt.Printf("   %sRéseau local%s             http://%s:%d  ·  TCP %s:%d\n", b, r, ip, httpPort, ip, tcpPort)
	}
	fmt.Println()
	fmt.Printf("   %sStockage%s  %s\n", b, r, dbInfo)
	fmt.Printf("   %sParties%s   1 à 4 joueurs · %d s · Ctrl+C pour arrêter\n", b, r, duration)
	fmt.Println()
	fmt.Println(c + "   Serveur prêt !" + r)
	fmt.Println()
}
