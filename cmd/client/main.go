// Client de STARDUST CREW : jeu dans le terminal, bots et classement.
//
// Le client choisit son TRANSPORT avec -transport :
//
//	go run ./cmd/client                         joue en TCP (transport n°1, port 7777)
//	go run ./cmd/client -transport ws           joue en WebSocket (transport n°2, port 8080)
//	go run ./cmd/client -bots 4                 4 bots jouent une partie ensemble
//	go run ./cmd/client -bots 3 -join K7QX      3 bots rejoignent ta session K7QX
//	go run ./cmd/client -ranking                affiche le classement (API REST) et quitte
//
// Le navigateur (http://localhost:8080) est un troisième client, toujours en
// WebSocket : un navigateur ne sait pas ouvrir de connexion TCP brute.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"golang.org/x/term"

	"stardust/internal/models"
)

// clientConfig : options de la ligne de commande.
type clientConfig struct {
	transport  string
	host       string
	tcpPort    int
	httpPort   int
	name       string
	password   string
	bots       int
	games      int
	quiet      bool
	join       string
	create     bool
	quick      bool
	maxPlayers int
	ranking    bool
}

func main() {
	var cfg clientConfig
	flag.StringVar(&cfg.transport, "transport", "tcp", "transport : tcp (port TCP) ou ws (WebSocket)")
	flag.StringVar(&cfg.host, "server", "localhost", "adresse du serveur (ex : 192.168.1.20 pour jouer en réseau local)")
	flag.IntVar(&cfg.tcpPort, "tcp-port", 7777, "port TCP du serveur")
	flag.IntVar(&cfg.httpPort, "http-port", 8080, "port HTTP/WebSocket du serveur")
	flag.StringVar(&cfg.name, "name", "", "pseudo (demandé s'il est absent)")
	flag.StringVar(&cfg.password, "pass", "", "mot de passe (demandé s'il est absent)")
	flag.IntVar(&cfg.bots, "bots", 0, "lancer N bots au lieu de jouer")
	flag.IntVar(&cfg.games, "games", 1, "bots : nombre de parties à jouer (0 = sans fin)")
	flag.BoolVar(&cfg.quiet, "quiet", false, "bots : moins de messages")
	flag.StringVar(&cfg.join, "join", "", "rejoindre directement la session qui a ce code")
	flag.BoolVar(&cfg.create, "create", false, "créer directement une session")
	flag.IntVar(&cfg.maxPlayers, "max", 4, "nombre de places de la session créée avec -create (1 à 4)")
	flag.BoolVar(&cfg.quick, "quick", false, "partie rapide : rejoindre n'importe quelle session ouverte")
	flag.BoolVar(&cfg.ranking, "ranking", false, "afficher le classement et quitter")
	flag.Parse()

	cfg.transport = strings.ToLower(cfg.transport)
	if cfg.transport == "websocket" {
		cfg.transport = "ws"
	}
	if cfg.transport != "tcp" && cfg.transport != "ws" {
		fail("transport inconnu %q : utilise -transport tcp ou -transport ws", cfg.transport)
	}
	if cfg.maxPlayers < 1 || cfg.maxPlayers > 4 {
		fail("-max doit être entre 1 et 4")
	}

	switch {
	case cfg.ranking:
		if err := printRanking(cfg); err != nil {
			fail("%v", err)
		}
	case cfg.bots > 0:
		if err := runBots(cfg); err != nil {
			fail("%v", err)
		}
	default:
		askCredentials(&cfg)
		conn, err := Dial(cfg.transport, cfg.host, cfg.tcpPort, cfg.httpPort)
		if err != nil {
			fail("%v\n→ le serveur est-il lancé ? (go run ./cmd/server dans un autre terminal)", err)
		}
		conn.Send(models.MsgHello, models.HelloReq{Name: cfg.name, Password: cfg.password, Client: "terminal"})
		if err := runTUI(conn, cfg); err != nil {
			fail("%v", err)
		}
	}
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "erreur : "+format+"\n", args...)
	os.Exit(1)
}

var nameRe = regexp.MustCompile(`^[\p{L}\p{N}_\-]{3,16}$`)

// askCredentials demande le pseudo et le mot de passe s'ils ne sont pas
// donnés en option. Le compte est créé à la première connexion.
func askCredentials(cfg *clientConfig) {
	in := bufio.NewReader(os.Stdin)
	def := regexp.MustCompile(`[^\p{L}\p{N}_\-]`).ReplaceAllString(os.Getenv("USER"), "")
	if !nameRe.MatchString(def) {
		def = ""
	}
	fmt.Println("\x1b[1;38;5;87m✦ STARDUST CREW ✦\x1b[0m — connexion en " + strings.ToUpper(cfg.transport) +
		" (le compte est créé à la première connexion)")
	for !nameRe.MatchString(cfg.name) {
		if def != "" {
			fmt.Printf("Pseudo [%s] : ", def)
		} else {
			fmt.Print("Pseudo (3 à 16 lettres, chiffres, _ ou -) : ")
		}
		s, _ := in.ReadString('\n')
		cfg.name = strings.TrimSpace(s)
		if cfg.name == "" {
			cfg.name = def
		}
	}
	for len([]rune(cfg.password)) < 3 {
		fmt.Print("Mot de passe (3 caractères minimum) : ")
		if term.IsTerminal(int(os.Stdin.Fd())) {
			b, _ := term.ReadPassword(int(os.Stdin.Fd()))
			cfg.password = string(b)
			fmt.Println()
		} else {
			s, _ := in.ReadString('\n')
			cfg.password = strings.TrimSpace(s)
		}
	}
}

// printRanking interroge l'API REST du serveur (GET /api/ranking).
func printRanking(cfg clientConfig) error {
	u := fmt.Sprintf("http://%s:%d/api/ranking?by=best&limit=20", cfg.host, cfg.httpPort)
	cl := &http.Client{Timeout: 5 * time.Second}
	resp, err := cl.Get(u)
	if err != nil {
		return fmt.Errorf("serveur injoignable (%s) : %w", u, err)
	}
	defer resp.Body.Close()
	var body struct {
		Rows  []models.RankingRow `json:"rows"`
		Error string              `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return err
	}
	if body.Error != "" {
		return fmt.Errorf("%s", body.Error)
	}
	fmt.Println("\x1b[1;38;5;220mCLASSEMENT GALACTIQUE\x1b[0m (meilleur score) — " + (&url.URL{Scheme: "http", Host: fmt.Sprintf("%s:%d", cfg.host, cfg.httpPort), Path: "/classement"}).String())
	fmt.Println("  RANG  ASTRONAUTE         GRADE                  MEILLEUR    TOTAL  PARTIES  VICTOIRES")
	for _, r := range body.Rows {
		name := r.Name
		if r.IsBot {
			name += " (bot)"
		}
		fmt.Printf("  %4d  %-18s %-21s %9d %8d %8d %10d\n", r.Position, name, r.Grade, r.BestScore, r.TotalScore, r.Games, r.Wins)
	}
	if len(body.Rows) == 0 {
		fmt.Println("  (aucune partie terminée pour l'instant)")
	}
	return nil
}
