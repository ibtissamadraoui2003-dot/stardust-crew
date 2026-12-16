package main

// Interface du jeu DANS LE TERMINAL (Terminal.app, iTerm2, terminal de VS Code).
// L'écran est redessiné ~15 fois par seconde avec des séquences ANSI.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"stardust/internal/models"
)

// ---- Couleurs ANSI (256 couleurs) -------------------------------------------------

const (
	reset  = "\x1b[0m"
	bold   = "\x1b[1m"
	dim    = "\x1b[2m"
	rev    = "\x1b[7m"
	cTitle = "\x1b[1;38;5;87m"
	cText  = "\x1b[38;5;252m"
	cMuted = "\x1b[38;5;244m"
	cGold  = "\x1b[38;5;220m"
	cRed   = "\x1b[38;5;203m"
	cGreen = "\x1b[38;5;120m"
	cCyan  = "\x1b[38;5;87m"
	cBlue  = "\x1b[38;5;45m"
	cViol  = "\x1b[38;5;177m"
	cKey   = "\x1b[1;38;5;229m"
)

var slotColors = []string{"\x1b[1;38;5;87m", "\x1b[1;38;5;213m", "\x1b[1;38;5;120m", "\x1b[1;38;5;215m"}

func slotColor(slot int) string {
	if slot >= 0 && slot < len(slotColors) {
		return slotColors[slot]
	}
	return cText
}

// line construit une ligne colorée sans dépasser la largeur de l'écran.
type line struct {
	b   strings.Builder
	w   int
	max int
}

func newLine(max int) *line { return &line{max: max} }

// t ajoute du texte avec un style (tronqué si la ligne est pleine).
func (l *line) t(style, s string) *line {
	if l.w >= l.max || s == "" {
		return l
	}
	rs := []rune(s)
	if len(rs) > l.max-l.w {
		rs = rs[:l.max-l.w]
	}
	if style != "" {
		l.b.WriteString(style)
	}
	l.b.WriteString(string(rs))
	if style != "" {
		l.b.WriteString(reset)
	}
	l.w += len(rs)
	return l
}

// to complète avec des espaces jusqu'à la colonne col.
func (l *line) to(col int) *line {
	if col > l.w {
		l.t("", strings.Repeat(" ", col-l.w))
	}
	return l
}

func (l *line) String() string { return l.b.String() }

func runeLen(s string) int { return len([]rune(s)) }

func fit(s string, n int) string {
	rs := []rune(s)
	if len(rs) > n {
		return string(rs[:n-1]) + "…"
	}
	return s + strings.Repeat(" ", n-len(rs))
}

// ---- Application ------------------------------------------------------------------

type screen int

const (
	scrLobby screen = iota
	scrRoom
	scrGame
	scrResults
)

type promptKind int

const (
	promptNone promptKind = iota
	promptCode
	promptMax
)

// App : état de l'interface terminal.
type App struct {
	conn *Conn
	cfg  clientConfig
	me   models.Player

	scr         screen
	sessions    []models.SessionInfo
	session     *models.SessionInfo
	countdown   int
	countdownAt time.Time
	game        *gameView
	over        *models.GameOver
	ranking     *models.RankingMsg
	showRanking bool
	rankingBy   string

	status      string
	statusColor string
	statusAt    time.Time
	prompt      promptKind
	promptText  string

	dirX, dirY   int
	boost        bool
	confirmLeave bool

	quit    bool
	quitMsg string
	out     *bufio.Writer
	tick    int
}

// runTUI lance l'interface terminal (la connexion est déjà établie et le
// message hello déjà envoyé).
func runTUI(conn *Conn, cfg clientConfig) error {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return fmt.Errorf("le client interactif doit être lancé dans un terminal (ou utilise -bots N)")
	}
	old, err := term.MakeRaw(fd)
	if err != nil {
		return err
	}
	enableVT()
	out := bufio.NewWriterSize(os.Stdout, 64*1024)
	fmt.Fprint(out, "\x1b[?1049h\x1b[?25l\x1b[2J") // écran alternatif, curseur caché
	out.Flush()
	restore := func() {
		fmt.Fprint(out, "\x1b[0m\x1b[?25h\x1b[?1049l")
		out.Flush()
		_ = term.Restore(fd, old)
	}
	defer restore()

	a := &App{conn: conn, cfg: cfg, out: out, rankingBy: "best"}
	keys := make(chan Key, 64)
	go readKeys(keys)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGHUP)
	frame := time.NewTicker(66 * time.Millisecond)
	defer frame.Stop()

	for !a.quit {
		select {
		case env := <-conn.In():
			a.handle(env)
		case k := <-keys:
			a.key(k)
		case <-frame.C:
			a.tick++
			a.render()
		case <-conn.Done():
			a.quit, a.quitMsg = true, "connexion perdue : "+conn.Reason()
		case <-sig:
			a.quit = true
		}
	}
	conn.Close()
	restore()
	if a.quitMsg != "" {
		fmt.Println(a.quitMsg)
	}
	fmt.Println("À bientôt, astronaute !")
	return nil
}

func (a *App) flash(color, msg string) {
	a.status, a.statusColor, a.statusAt = msg, color, time.Now()
}

// ---- Messages du serveur ------------------------------------------------------------

func (a *App) handle(env models.Envelope) {
	switch env.Type {
	case models.MsgWelcome:
		var w models.Welcome
		if json.Unmarshal(env.Data, &w) == nil {
			a.me = w.Player
			if w.Created {
				a.flash(cGreen, "Compte créé ! Bienvenue à bord, "+w.Player.Name+".")
			} else {
				a.flash(cGreen, "Connecté. Bon retour, "+w.Player.Name+" !")
			}
			a.afterLogin()
		}
	case models.MsgSessions:
		var s models.SessionsMsg
		if json.Unmarshal(env.Data, &s) == nil {
			a.sessions = s.Sessions
		}
	case models.MsgSession:
		var s models.SessionInfo
		if json.Unmarshal(env.Data, &s) == nil {
			a.session = &s
			if a.scr != scrGame {
				a.scr = scrRoom
			}
		}
	case models.MsgLeft:
		a.session, a.game, a.scr = nil, nil, scrLobby
		a.flash(cMuted, "Tu as quitté la session.")
	case models.MsgCountdown:
		var c models.CountdownMsg
		if json.Unmarshal(env.Data, &c) == nil {
			a.countdown, a.countdownAt = c.Seconds, time.Now()
		}
	case models.MsgGameStart:
		var s models.GameStart
		if json.Unmarshal(env.Data, &s) == nil {
			a.game = newGameView(s)
			a.scr, a.dirX, a.dirY, a.boost, a.confirmLeave = scrGame, 0, 0, false, false
			a.countdown = 0
		}
	case models.MsgState, models.MsgItems, models.MsgEvent, models.MsgEmote:
		if a.game != nil {
			a.game.apply(env)
		}
	case models.MsgGameOver:
		var o models.GameOver
		if json.Unmarshal(env.Data, &o) == nil {
			a.over, a.scr, a.session = &o, scrResults, nil
			a.conn.Send(models.MsgRanking, models.RankingReq{By: a.rankingBy, Limit: 10})
		}
	case models.MsgRanking:
		var r models.RankingMsg
		if json.Unmarshal(env.Data, &r) == nil {
			a.ranking = &r
		}
	case models.MsgError:
		var e models.ErrorMsg
		if json.Unmarshal(env.Data, &e) == nil {
			a.flash(cRed, e.Message)
			switch e.Code {
			case "replaced":
				a.quit, a.quitMsg = true, "Déconnecté : "+e.Message
			case "wrong_password", "bad_name", "bad_password":
				a.quit, a.quitMsg = true, "Connexion refusée : "+e.Message
			}
		}
	}
}

// afterLogin applique les options -create / -join / -quick.
func (a *App) afterLogin() {
	switch {
	case a.cfg.join != "":
		a.conn.Send(models.MsgJoinSession, models.JoinSessionReq{Code: strings.ToUpper(a.cfg.join)})
	case a.cfg.create:
		a.conn.Send(models.MsgCreateSession, models.CreateSessionReq{MaxPlayers: a.cfg.maxPlayers})
	case a.cfg.quick:
		a.conn.Send(models.MsgQuickJoin, nil)
	}
}

// ---- Clavier --------------------------------------------------------------------------

func (a *App) key(k Key) {
	if k.Code == keyCtrlC {
		a.quit = true
		return
	}
	if a.prompt != promptNone {
		a.promptKey(k)
		return
	}
	if a.showRanking {
		a.rankingKey(k)
		return
	}
	r := k.Rune
	if r >= 'a' && r <= 'z' {
		r -= 'a' - 'A' // majuscule
	}
	switch a.scr {
	case scrLobby:
		switch {
		case r == 'C':
			a.prompt = promptMax
		case r == 'J':
			a.prompt, a.promptText = promptCode, ""
		case r == 'P':
			a.conn.Send(models.MsgQuickJoin, nil)
		case r == 'R':
			a.openRanking()
		case r == 'X' || k.Code == keyEsc:
			a.quit = true
		case r >= '1' && r <= '9':
			i := int(r - '1')
			if i < len(a.sessions) {
				a.conn.Send(models.MsgJoinSession, models.JoinSessionReq{Code: a.sessions[i].Code})
			}
		}
	case scrRoom:
		switch r {
		case 'S':
			a.conn.Send(models.MsgStartSession, nil)
		case 'L':
			a.conn.Send(models.MsgLeaveSession, nil)
		case 'R':
			a.openRanking()
		case 'X':
			a.quit = true
		}
	case scrGame:
		a.gameKey(k, r)
	case scrResults:
		switch {
		case k.Code == keyEnter || k.Code == keyEsc:
			a.scr, a.over, a.game = scrLobby, nil, nil
			a.conn.Send(models.MsgListSessions, nil)
		case r == 'R':
			a.openRanking()
		case r == 'X':
			a.quit = true
		}
	}
}

func (a *App) gameKey(k Key, r rune) {
	if a.confirmLeave {
		switch r {
		case 'O', 'Y':
			a.conn.Send(models.MsgLeaveSession, nil)
		}
		a.confirmLeave = false
		return
	}
	switch {
	case k.Code == keyUp || r == 'W' || r == 'Z':
		a.steer(0, -1)
	case k.Code == keyDown || r == 'S':
		a.steer(0, 1)
	case k.Code == keyLeft || r == 'A' || r == 'Q':
		a.steer(-1, 0)
	case k.Code == keyRight || r == 'D':
		a.steer(1, 0)
	case r == ' ':
		a.dirX, a.dirY = 0, 0
		a.sendInput()
	case r == 'B':
		a.boost = !a.boost
		a.sendInput()
	case r >= '1' && r <= '4':
		a.conn.Send(models.MsgEmote, models.EmoteReq{ID: int(r - '1')})
	case k.Code == keyEsc:
		a.confirmLeave = true
	}
}

// steer : chaque flèche règle une composante de la direction. La flèche
// opposée annule d'abord la composante (→ puis ← = arrêt horizontal), ce qui
// permet les diagonales au clavier sans maintenir deux touches.
func (a *App) steer(dx, dy int) {
	if dx != 0 {
		if a.dirX == -dx {
			a.dirX = 0
		} else {
			a.dirX = dx
		}
	}
	if dy != 0 {
		if a.dirY == -dy {
			a.dirY = 0
		} else {
			a.dirY = dy
		}
	}
	a.sendInput()
}

func (a *App) sendInput() {
	a.conn.Send(models.MsgInput, models.InputReq{DX: float64(a.dirX), DY: float64(a.dirY), Boost: a.boost})
}

func (a *App) promptKey(k Key) {
	switch a.prompt {
	case promptMax:
		if k.Rune >= '1' && k.Rune <= '4' {
			a.conn.Send(models.MsgCreateSession, models.CreateSessionReq{MaxPlayers: int(k.Rune - '0')})
		}
		a.prompt = promptNone
	case promptCode:
		switch k.Code {
		case keyEnter:
			if runeLen(a.promptText) == 4 {
				a.conn.Send(models.MsgJoinSession, models.JoinSessionReq{Code: a.promptText})
			}
			a.prompt = promptNone
		case keyEsc:
			a.prompt = promptNone
		case keyBackspace:
			if len(a.promptText) > 0 {
				a.promptText = a.promptText[:len(a.promptText)-1]
			}
		case keyRune:
			r := k.Rune
			if r >= 'a' && r <= 'z' {
				r -= 'a' - 'A'
			}
			if ((r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')) && len(a.promptText) < 4 {
				a.promptText += string(r)
			}
		}
	}
}

func (a *App) openRanking() {
	a.showRanking = true
	a.conn.Send(models.MsgRanking, models.RankingReq{By: a.rankingBy, Limit: 15})
}

func (a *App) rankingKey(k Key) {
	by := map[rune]string{'1': "best", '2': "total", '3': "wins", '4': "avg"}
	if b, ok := by[k.Rune]; ok {
		a.rankingBy = b
		a.conn.Send(models.MsgRanking, models.RankingReq{By: b, Limit: 15})
		return
	}
	if k.Code == keyEsc || k.Rune == 'r' || k.Rune == 'R' || k.Code == keyEnter {
		a.showRanking = false
	}
}

// ---- Rendu ----------------------------------------------------------------------------

func (a *App) render() {
	w, h, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || w <= 0 {
		w, h = 100, 32
	}
	var lines []string
	if w < 64 || h < 22 {
		lines = []string{newLine(w).t(cRed, "Agrandis la fenêtre du terminal").String(),
			newLine(w).t(cMuted, fmt.Sprintf("(au moins 64 × 22 ; actuellement %d × %d)", w, h)).String()}
	} else {
		lines = append(lines, a.header(w))
		switch {
		case a.showRanking:
			lines = append(lines, a.rankingScreen(w)...)
		case a.scr == scrGame && a.game != nil:
			lines = append(lines, a.gameScreen(w, h)...)
		case a.scr == scrRoom && a.session != nil:
			lines = append(lines, a.roomScreen(w)...)
		case a.scr == scrResults && a.over != nil:
			lines = append(lines, a.resultsScreen(w)...)
		default:
			lines = append(lines, a.lobbyScreen(w)...)
		}
		for len(lines) < h-1 {
			lines = append(lines, "")
		}
		if len(lines) > h-1 {
			lines = lines[:h-1]
		}
		lines = append(lines, a.statusLine(w))
	}
	a.out.WriteString("\x1b[H")
	for i, l := range lines {
		a.out.WriteString(l)
		a.out.WriteString("\x1b[K")
		if i < len(lines)-1 {
			a.out.WriteString("\r\n")
		}
	}
	a.out.WriteString("\x1b[J")
	a.out.Flush()
}

func (a *App) header(w int) string {
	l := newLine(w).t(cTitle, " ✦ STARDUST CREW ✦ ")
	if a.me.ID != 0 {
		l.t(cText, " "+a.me.Name)
	}
	tr := strings.ToUpper(a.conn.transport)
	if tr == "WS" {
		tr = "WebSocket"
	}
	right := fmt.Sprintf("%s · ping %.1f ms ", tr, a.conn.RTT())
	l.to(w-runeLen(right)).t(cCyan, right)
	return l.String()
}

func (a *App) statusLine(w int) string {
	if a.status != "" && time.Since(a.statusAt) < 6*time.Second {
		return newLine(w).t(a.statusColor, " "+a.status).String()
	}
	return ""
}

func keyHelp(w int, pairs ...string) string {
	l := newLine(w).t("", " ")
	for i := 0; i+1 < len(pairs); i += 2 {
		l.t(cKey, "["+pairs[i]+"]").t(cMuted, " "+pairs[i+1]+"   ")
	}
	return l.String()
}

// seg : un morceau de texte coloré.
type seg struct{ style, text string }

const (
	cHelm  = "\x1b[1;38;5;255m"
	cSuit  = "\x1b[38;5;252m"
	cVisor = "\x1b[1;38;5;87m"
	cStar  = "\x1b[38;5;229m"
	cBoot  = "\x1b[38;5;213m"
)

// astroArt : l'astronaute de l'écran d'accueil (casque, visière, combinaison,
// bras, jambes et bottes).
var astroArt = [][]seg{
	{{cStar, "  ✦    "}, {cHelm, `.-"""""""-.`}, {cStar, "     ·"}},
	{{cHelm, "      /  .-----.  \\"}, {cStar, "    *"}},
	{{cHelm, "     |  /"}, {cVisor, "  *    "}, {cHelm, "\\  |"}},
	{{cHelm, "     |  \\"}, {cVisor, "     . "}, {cHelm, "/  |"}},
	{{cHelm, "      \\  '-----'  /"}},
	{{cSuit, "    .--'-._____.-'--."}},
	{{cSuit, "   /  /|   "}, {cGold, "[=]"}, {cSuit, "   |\\  \\"}},
	{{cSuit, "  (__/ |   ___   | \\__)"}},
	{{cSuit, "       |___| |___|"}},
	{{cBoot, "       (___) (___)"}},
}

// legend : les symboles de la carte du jeu, à droite de l'astronaute.
var legend = [][]seg{
	{{bold + cTitle, "STARDUST CREW"}, {cMuted, " — les collecteurs de poussière d'étoile"}},
	{{cText, "Une supernova approche : récolte, rapporte à la station, respire !"}},
	{},
	{{cHelm, "(o)"}, {cMuted, "  "}, {cHelm, "/"}, {rev + slotColors[0], "1"}, {cHelm, "\\"}, {cMuted, "  un astronaute (casque, visière, combinaison n°1)"}},
	{{"\x1b[38;5;226m", " *  "}, {cMuted, "  poussière d'étoile : 10 pts"}},
	{{"\x1b[1;38;5;177m", " ◆  "}, {cMuted, "  cristal de quasar : 40 pts (près du trou noir)"}},
	{{"\x1b[1;38;5;45m", " o  "}, {cMuted, "  bulle d'oxygène : +35 % d'O2"}},
	{{"\x1b[1;38;5;220m", " ¤  "}, {cMuted, "  comète dorée : +100 pts"}},
	{{"\x1b[1;38;5;202m", " #  "}, {cMuted, "  météore : renverse ta soute"}},
	{{"\x1b[1;38;5;201m", " @  "}, {cMuted, "  trou noir : il t'aspire (-15)"}},
	{{"\x1b[38;5;33m", "▒▒"}, {"\x1b[1;38;5;253m", "▓"}, {"\x1b[38;5;33m", "▒"}, {cMuted, "  station : dépose ta récolte (soute pleine ×1,5)"}},
}

func (a *App) lobbyScreen(w int) []string {
	out := []string{""}
	st := a.me.Stats
	out = append(out, newLine(w).t(cText, fmt.Sprintf("  Bienvenue %s", a.me.Name)).
		t(cMuted, fmt.Sprintf(" — meilleur score %d · %d partie(s) · %d victoire(s)", st.BestScore, st.GamesPlayed, st.Wins)).String())
	out = append(out, "")
	for i := 0; i < max(len(astroArt), len(legend)); i++ {
		l := newLine(w).t("", " ")
		if i < len(astroArt) {
			for _, sg := range astroArt[i] {
				l.t(sg.style, sg.text)
			}
		}
		if i < len(legend) && w >= 90 {
			l.to(30)
			for _, sg := range legend[i] {
				l.t(sg.style, sg.text)
			}
		}
		out = append(out, l.String())
	}
	out = append(out, "")
	out = append(out, newLine(w).t(bold+cGold, "  SESSIONS").String())
	out = append(out, newLine(w).t(cMuted, "  n°  CODE  MISSION                    JOUEURS  HÔTE              ÉTAT").String())
	if len(a.sessions) == 0 {
		out = append(out, newLine(w).t(cMuted, "      aucune session pour l'instant : crée la tienne avec [C] ou lance [P] partie rapide").String())
	}
	for i, s := range a.sessions {
		if i >= 9 {
			break
		}
		state, color := "en attente", cGreen
		switch s.Status {
		case models.StatusCountdown:
			state, color = "départ imminent", cGold
		case models.StatusPlaying:
			state, color = "en jeu", cMuted
		}
		out = append(out, newLine(w).t(cKey, fmt.Sprintf("  %d", i+1)).
			t(cCyan, fmt.Sprintf("   %s  ", s.Code)).
			t(cText, fit(s.Name, 26)+" ").
			t(cText, fmt.Sprintf(" %d/%d     ", len(s.Players), s.MaxPlayers)).
			t(cText, fit(s.HostName, 17)+" ").
			t(color, state).String())
	}
	out = append(out, "")
	out = append(out, keyHelp(w, "C", "créer une session", "J", "rejoindre avec un code", "1-9", "rejoindre la session n°"))
	out = append(out, keyHelp(w, "P", "partie rapide", "R", "classement", "X", "quitter"))
	if a.prompt == promptMax {
		out = append(out, "", newLine(w).t(cGold, "  Nombre de places de la session ? ").t(cKey, "[1] [2] [3] [4]").
			t(cMuted, "  (1 = partie solo, départ immédiat)").String())
	}
	if a.prompt == promptCode {
		out = append(out, "", newLine(w).t(cGold, "  Code de la session : ").t(rev+cKey, fit(a.promptText+"_", 5)).
			t(cMuted, "   Entrée pour valider, Échap pour annuler").String())
	}
	other := "ws"
	if a.conn.transport == "ws" {
		other = "tcp"
	}
	out = append(out, "", newLine(w).t(cMuted, fmt.Sprintf("  Transport actuel : %s — pour tester l'autre : go run ./cmd/client -transport %s",
		strings.ToUpper(a.conn.transport), other)).String())
	return out
}

func (a *App) roomScreen(w int) []string {
	s := a.session
	out := []string{""}
	out = append(out, newLine(w).t(bold+cGold, "  "+strings.ToUpper(s.Name)).String())
	out = append(out, newLine(w).t(cMuted, "  Code de la session : ").t(rev+bold+cCyan, " "+s.Code+" ").
		t(cMuted, "  ← à donner aux autres joueurs").String())
	out = append(out, "")
	out = append(out, newLine(w).t(cText, fmt.Sprintf("  Équipage (%d/%d)", len(s.Players), s.MaxPlayers)).String())
	bySlot := map[int]models.SessionPlayer{}
	for _, p := range s.Players {
		bySlot[p.Slot] = p
	}
	for slot := 0; slot < s.MaxPlayers; slot++ {
		p, ok := bySlot[slot]
		l := newLine(w).t(slotColor(slot), fmt.Sprintf("   %d  ", slot+1))
		if !ok {
			l.t(cMuted, "— place libre —")
		} else {
			l.t(slotColor(slot), fit(p.Name, 18))
			tr := "TCP"
			if p.Transport == "ws" {
				tr = "WebSocket"
			}
			l.t(cText, fit(tr, 11)).t(cMuted, fmt.Sprintf("ping %5.1f ms  ", p.RTT))
			if p.Host {
				l.t(cGold, "hôte ")
			}
			if p.IsBot {
				l.t(cMuted, "bot")
			}
		}
		out = append(out, l.String())
	}
	out = append(out, "")
	if s.Status == models.StatusCountdown && a.countdown > 0 {
		out = append(out, newLine(w).t(bold+cGold, fmt.Sprintf("  DÉPART DANS %d...", a.countdown)).String())
	} else {
		host := s.HostID == a.me.ID
		if host {
			out = append(out, newLine(w).t(cGreen, "  Tu es l'hôte : lance la partie quand l'équipage est prêt (départ automatique si la session est pleine).").String())
		} else {
			out = append(out, newLine(w).t(cMuted, "  En attente du lancement par l'hôte (ou départ automatique quand la session est pleine)...").String())
		}
	}
	out = append(out, "")
	out = append(out, keyHelp(w, "S", "lancer la partie (hôte)", "L", "quitter la session", "R", "classement", "X", "quitter"))
	out = append(out, "", newLine(w).t(cMuted, "  Astuce — ajouter des bots dans cette session (autre terminal) :").String())
	out = append(out, newLine(w).t(cCyan, fmt.Sprintf("    go run ./cmd/client -bots %d -join %s -transport %s",
		max(1, s.MaxPlayers-len(s.Players)), s.Code, a.conn.transport)).String())
	return out
}

func (a *App) resultsScreen(w int) []string {
	o := a.over
	out := []string{""}
	reason := map[string]string{"time_up": "temps écoulé", "all_left": "tout l'équipage est parti", "server_stop": "arrêt du serveur"}[o.Reason]
	out = append(out, newLine(w).t(bold+cGold, "  FIN DE MISSION — "+o.Name).t(cMuted, " ("+reason+")").String())
	l := newLine(w).t(cText, fmt.Sprintf("  Objectif d'équipe : %d / %d   ", o.TeamScore, o.MissionGoal))
	if o.MissionSuccess {
		l.t(bold+cGreen, "MISSION ACCOMPLIE (+100 pour chacun)")
	} else {
		l.t(cRed, "objectif manqué")
	}
	out = append(out, l.String(), "")
	out = append(out, newLine(w).t(cMuted, "  PLACE  ASTRONAUTE        SCORE  POUSSIÈRE  CRISTAUX  COMÈTES  DÉPÔTS  CHOCS  TRANSPORT  PING").String())
	for _, r := range o.Results {
		place := "  " + ordinal(r.Place)
		l := newLine(w).t(cText, fit(place, 9)).t(slotColor(r.Slot), fit(r.Name, 17)).
			t(bold+cGold, fmt.Sprintf("%6d", r.Score)).
			t(cText, fmt.Sprintf("  %9d  %8d  %7d  %6d  %5d  ", r.Dust, r.Crystals, r.Comets, r.Deposits, r.Hits)).
			t(cCyan, fit(strings.ToUpper(r.Transport), 9)).t(cMuted, fmt.Sprintf("%5.1f ms", r.RTT.Avg))
		if r.Won {
			l.t(bold+cGold, "  VAINQUEUR")
		}
		if r.LeftEarly {
			l.t(cMuted, "  parti")
		}
		out = append(out, l.String())
	}
	out = append(out, "")
	for _, r := range o.Results {
		if r.PlayerID != a.me.ID {
			continue
		}
		l := newLine(w).t(cText, "  Toi : ")
		if r.NewBest {
			l.t(bold+cGreen, "NOUVEAU RECORD PERSONNEL !  ")
		}
		if r.RankPos > 0 {
			l.t(cGold, ordinal(r.RankPos)+" au classement général")
		}
		out = append(out, l.String())
	}
	if o.Saved {
		out = append(out, newLine(w).t(cMuted, "  Résultats enregistrés (MySQL : scores et classement · MongoDB : rapport et journal).").String())
	} else {
		out = append(out, newLine(w).t(cRed, "  Attention : les résultats n'ont pas pu être enregistrés (base indisponible).").String())
	}
	if a.ranking != nil && len(a.ranking.Rows) > 0 {
		out = append(out, "", newLine(w).t(bold+cGold, "  TOP 5").String())
		for i, r := range a.ranking.Rows {
			if i >= 5 {
				break
			}
			style := cText
			if r.PlayerID == a.me.ID {
				style = bold + cCyan
			}
			out = append(out, newLine(w).t(style, fmt.Sprintf("   %2d. %-16s %6d pts  (%s)", r.Position, r.Name, r.BestScore, r.Grade)).String())
		}
	}
	out = append(out, "", keyHelp(w, "Entrée", "retour au lobby", "R", "classement complet", "X", "quitter"))
	return out
}

func (a *App) rankingScreen(w int) []string {
	names := map[string]string{"best": "meilleur score", "total": "score total", "wins": "victoires", "avg": "score moyen"}
	out := []string{"", newLine(w).t(bold+cGold, "  CLASSEMENT GALACTIQUE").t(cMuted, " — tri : "+names[a.rankingBy]).String(), ""}
	out = append(out, keyHelp(w, "1", "meilleur", "2", "total", "3", "victoires", "4", "moyenne", "R", "fermer"), "")
	out = append(out, newLine(w).t(cMuted, "  RANG  ASTRONAUTE        GRADE                  MEILLEUR    TOTAL  PARTIES  VICT.  MISSIONS  MOY.").String())
	if a.ranking == nil {
		out = append(out, newLine(w).t(cMuted, "  chargement...").String())
		return out
	}
	if len(a.ranking.Rows) == 0 {
		out = append(out, newLine(w).t(cMuted, "  personne n'a encore terminé de partie").String())
	}
	row := func(r models.RankingRow, style string) string {
		name := r.Name
		if r.IsBot {
			name += " (bot)"
		}
		return newLine(w).t(style, fmt.Sprintf("  %4d  %s%s%8d %8d %8d %6d %9d %5d", r.Position, fit(name, 18),
			fit(r.Grade, 21), r.BestScore, r.TotalScore, r.Games, r.Wins, r.Missions, r.AvgScore)).String()
	}
	for _, r := range a.ranking.Rows {
		style := cText
		if r.PlayerID == a.me.ID {
			style = bold + cCyan
		} else if r.Position <= 3 {
			style = cGold
		}
		out = append(out, row(r, style))
	}
	if y := a.ranking.You; y != nil {
		out = append(out, "", newLine(w).t(cMuted, "  Toi :").String(), row(*y, bold+cCyan))
	}
	return out
}

// ---- Écran de jeu -------------------------------------------------------------------------

type cell struct {
	ch    rune
	style string
}

func hash2(x, y int) uint32 {
	h := uint32(x)*374761393 + uint32(y)*668265263
	h = (h ^ (h >> 13)) * 1274126177
	return h ^ (h >> 16)
}

func (a *App) gameScreen(w, h int) []string {
	g := a.game
	st := g.state
	// Taille de la carte : on garde à peu près les proportions du monde
	// (un caractère est environ deux fois plus haut que large).
	mw := min(w-2, 150)
	mh := min(h-10, int(float64(mw)*0.30+0.5))
	if mh < 10 {
		mh = 10
	}
	mw = min(mw, int(float64(mh)/0.30))
	worldW, worldH := g.start.Width, g.start.Height
	cw, ch := worldW/float64(mw), worldH/float64(mh)

	grid := make([][]cell, mh)
	for y := range grid {
		grid[y] = make([]cell, mw)
		for x := range grid[y] {
			c := cell{' ', ""}
			switch v := hash2(x, y); {
			case v%41 == 0:
				c = cell{'.', "\x1b[38;5;240m"}
			case v%173 == 0:
				c = cell{'+', "\x1b[38;5;61m"}
			}
			grid[y][x] = c
		}
	}
	put := func(x, y float64, c cell) (int, int, bool) {
		cx, cy := int(x/cw), int(y/ch)
		if cx < 0 || cy < 0 || cx >= mw || cy >= mh {
			return 0, 0, false
		}
		grid[cy][cx] = c
		return cx, cy, true
	}
	// Trou noir et station : on parcourt les cases proches.
	hole, sta := st.Hole, g.start.Station
	for y := 0; y < mh; y++ {
		for x := 0; x < mw; x++ {
			wx, wy := (float64(x)+0.5)*cw, (float64(y)+0.5)*ch
			hd := math.Hypot(wx-hole.X, wy-hole.Y)
			sd := math.Hypot(wx-sta.X, wy-sta.Y)
			switch {
			case hd < hole.Core:
				grid[y][x] = cell{'@', "\x1b[1;38;5;201m"}
			case hd < hole.Core*2.3:
				swirl := []rune("~-=~")[(int(math.Atan2(wy-hole.Y, wx-hole.X)*2)+a.tick/3)&3]
				grid[y][x] = cell{swirl, "\x1b[38;5;90m"}
			case math.Abs(hd-hole.Range) < cw*0.55 && (x+y)%3 == 0:
				grid[y][x] = cell{'.', "\x1b[38;5;54m"}
			case math.Abs(sd-sta.Dock) < cw*0.6:
				grid[y][x] = cell{'·', "\x1b[38;5;30m"}
			}
		}
	}
	// La station : coque au centre, panneaux solaires de chaque côté.
	//    ▒▒/▓▓▓\▒▒
	//    ▒▒|▓+▓|▒▒
	//    ▒▒\▓▓▓/▒▒
	{
		scx, scy := int(sta.X/cw), int(sta.Y/ch)
		panel, hull, frame := "\x1b[38;5;33m", "\x1b[1;38;5;253m", "\x1b[1;38;5;87m"
		rows := [3]string{"▒▒/▓▓▓\\▒▒", "▒▒|▓+▓|▒▒", "▒▒\\▓▓▓/▒▒"}
		for dy, row := range rows {
			for dx, r := range []rune(row) {
				x, y := scx-4+dx, scy-1+dy
				if x < 0 || y < 0 || x >= mw || y >= mh {
					continue
				}
				style := hull
				switch r {
				case '▒':
					style = panel
				case '/', '\\', '|':
					style = frame
				case '+':
					style = "\x1b[1;38;5;220m"
				}
				grid[y][x] = cell{r, style}
			}
		}
	}

	// Objets.
	for _, it := range g.items {
		switch it.Kind {
		case models.ItemDust:
			style := "\x1b[38;5;226m"
			if it.TTL > 0 {
				style = "\x1b[38;5;178m"
			}
			put(it.X, it.Y, cell{'*', style})
		case models.ItemCrystal:
			style := "\x1b[1;38;5;177m"
			if it.TTL > 0 && it.TTL < 3 && a.tick%4 < 2 {
				style = "\x1b[38;5;96m"
			}
			put(it.X, it.Y, cell{'◆', style})
		case models.ItemOxygen:
			put(it.X, it.Y, cell{'o', "\x1b[1;38;5;45m"})
		}
	}
	for _, c := range st.Comets {
		sp := math.Hypot(c.VX, c.VY)
		if sp > 0 {
			for k := 1; k <= 3; k++ {
				put(c.X-c.VX/sp*cw*float64(k), c.Y-c.VY/sp*ch*float64(k)*0.5, cell{'~', "\x1b[38;5;214m"})
			}
		}
		put(c.X, c.Y, cell{'¤', "\x1b[1;38;5;220m"})
	}
	for _, m := range st.Meteors {
		put(m.X, m.Y, cell{'#', "\x1b[1;38;5;202m"})
		if m.R > 14 {
			put(m.X+cw, m.Y, cell{'#', "\x1b[38;5;166m"})
		}
	}
	// Astronautes : un petit personnage de 3 × 2 caractères.
	//    (o)   casque, visière à la couleur du joueur (x quand il est étourdi)
	//    /1\   bras et combinaison portant son numéro
	// Le jetpack crache une flamme (~ ou *) à l'opposé de son mouvement.
	type label struct {
		x, y int
		text string
	}
	var labels []label
	set := func(x, y int, c cell) {
		if x >= 0 && y >= 0 && x < mw && y < mh {
			grid[y][x] = c
		}
	}
	for _, p := range st.Players {
		if p.Gone {
			continue
		}
		info := g.players[p.ID]
		cx := min(max(int(p.X/cw), 1), mw-2)
		cy := min(max(int(p.Y/ch), 1), mh-1)
		suit := slotColor(info.Slot)
		helm := "\x1b[1;38;5;255m"
		if p.ID == g.start.You {
			helm = "\x1b[1;38;5;226m" // mon astronaute : casque jaune
		}
		visor := 'o'
		if p.Stun > 0 {
			visor = 'x'
			if a.tick%4 < 2 {
				helm, suit = cMuted, cMuted
			}
		}
		if p.Inv > 0 && p.Stun <= 0 && a.tick%4 < 2 {
			helm, suit = cMuted, cMuted
		}
		if p.Thrust {
			if sp := math.Hypot(p.VX, p.VY); sp > 5 {
				ux, uy := -p.VX/sp, -p.VY/sp
				flame := cell{'~', "\x1b[1;38;5;208m"}
				if p.Boost {
					flame = cell{'~', "\x1b[1;38;5;159m"}
				}
				switch {
				case uy > 0.6: // il monte : flamme sous ses pieds
					flame.ch = '*'
					set(cx+int(math.Round(ux)), cy+1, flame)
				case uy < -0.6: // il descend : flamme au-dessus du casque
					flame.ch = '*'
					set(cx+int(math.Round(ux)), cy-2, flame)
				default: // il file à gauche ou à droite
					dx := 2
					if ux < 0 {
						dx = -2
					}
					set(cx+dx, cy, flame)
					if p.Boost {
						set(cx+dx+dx/2, cy, flame)
					}
				}
			}
		}
		set(cx-1, cy-1, cell{'(', helm})
		set(cx, cy-1, cell{visor, suit})
		set(cx+1, cy-1, cell{')', helm})
		set(cx-1, cy, cell{'/', helm})
		set(cx, cy, cell{rune('1' + info.Slot), rev + suit})
		set(cx+1, cy, cell{'\\', helm})
		if e, ok := g.emotes[p.ID]; ok && time.Since(e.at) < 2500*time.Millisecond && cy > 1 {
			labels = append(labels, label{cx, cy - 2, emoteTexts[e.id]})
		}
	}
	for _, lb := range labels {
		rs := []rune(lb.text)
		start := max(0, min(lb.x-len(rs)/2, mw-len(rs))) // centré au-dessus, sans dépasser du cadre
		for i, r := range rs {
			if x := start + i; x < mw {
				grid[lb.y][x] = cell{r, "\x1b[1;38;5;231m"}
			}
		}
	}

	out := make([]string, 0, mh+8)
	border := "\x1b[38;5;60m"
	if st.Phase == models.PhaseSupernova {
		border = "\x1b[38;5;160m"
	}
	out = append(out, border+"┌"+strings.Repeat("─", mw)+"┐"+reset)
	for y := 0; y < mh; y++ {
		var sb strings.Builder
		sb.WriteString(border + "│" + reset)
		cur := ""
		for x := 0; x < mw; x++ {
			c := grid[y][x]
			if c.style != cur {
				sb.WriteString(reset + c.style)
				cur = c.style
			}
			sb.WriteRune(c.ch)
		}
		sb.WriteString(reset + border + "│" + reset)
		out = append(out, sb.String())
	}
	out = append(out, border+"└"+strings.Repeat("─", mw)+"┘"+reset)
	out = append(out, a.hud(w)...)
	return out
}

func bar(frac float64, n int) string {
	frac = math.Max(0, math.Min(1, frac))
	full := int(frac*float64(n) + 0.5)
	return strings.Repeat("█", full) + strings.Repeat("░", n-full)
}

var arrows = map[[2]int]string{{0, 0}: "·", {0, -1}: "↑", {1, -1}: "↗", {1, 0}: "→", {1, 1}: "↘",
	{0, 1}: "↓", {-1, 1}: "↙", {-1, 0}: "←", {-1, -1}: "↖"}

func (a *App) hud(w int) []string {
	g := a.game
	st := g.state
	var out []string
	if !g.hasState {
		return []string{newLine(w).t(cMuted, " en attente des données du serveur...").String()}
	}
	// Ligne 1 : temps, objectif d'équipe, phase.
	left := int(math.Ceil(st.Left))
	timeStyle := cGold
	if st.Left <= 20 {
		timeStyle = bold + cRed
	}
	l := newLine(w).t(timeStyle, fmt.Sprintf(" Temps %02d:%02d ", left/60, left%60)).
		t(cMuted, "  Mission ").t(cCyan, "▕"+bar(float64(st.Team)/math.Max(1, float64(st.Goal)), 20)+"▏").
		t(cText, fmt.Sprintf(" %d/%d", st.Team, st.Goal))
	if st.Mission {
		l.t(bold+cGreen, "  ACCOMPLIE !")
	}
	if st.Phase == models.PhaseSupernova {
		l.t(bold+cRed, "   SUPERNOVA !")
	}
	out = append(out, l.String())

	// Ligne 2 : mon astronaute.
	if me := g.me(); me != nil && !me.Gone {
		info := g.players[me.ID]
		cargo := ""
		for i := 0; i < g.start.CargoMax; i++ {
			switch {
			case i < len(me.Cargo) && me.Cargo[i] == 'c':
				cargo += "◆"
			case i < len(me.Cargo):
				cargo += "■"
			default:
				cargo += "□"
			}
		}
		o2Style := cBlue
		if me.O2 < 30 {
			o2Style = bold + cRed
		}
		l := newLine(w).t(slotColor(info.Slot), fmt.Sprintf(" [%d] %s ", info.Slot+1, info.Name)).
			t(bold+cGold, fmt.Sprintf(" %d pts ", me.Score)).
			t(cMuted, " soute ").t(cGold, cargo).
			t(cMuted, "  O2 ").t(o2Style, "▕"+bar(me.O2/100, 10)+"▏"+fmt.Sprintf("%3.0f%%", me.O2)).
			t(cMuted, "  cap ").t(cText, arrows[[2]int{a.dirX, a.dirY}]).
			t(cMuted, "  turbo ").t(map[bool]string{true: bold + cGold, false: cMuted}[a.boost], map[bool]string{true: "ON", false: "off"}[a.boost])
		if me.Docked {
			l.t(cCyan, "  amarré")
		}
		if me.Stun > 0 {
			l.t(cRed, "  étourdi")
		}
		out = append(out, l.String())
	} else {
		out = append(out, newLine(w).t(cMuted, " tu as quitté la partie").String())
	}

	// Ligne 3 : tableau des scores.
	ps := append([]models.PlayerState(nil), st.Players...)
	sort.Slice(ps, func(i, j int) bool { return ps[i].Score > ps[j].Score })
	l = newLine(w).t("", " ")
	for i, p := range ps {
		info := g.players[p.ID]
		tr := "TCP"
		if info.Transport == "ws" {
			tr = "WS"
		}
		name := info.Name
		if p.Gone {
			name += " (parti)"
		}
		l.t(slotColor(info.Slot), fmt.Sprintf("%d. %s %d", i+1, name, p.Score)).
			t(cMuted, fmt.Sprintf(" (%s %.1f ms)", tr, p.RTT))
		if i < len(ps)-1 {
			l.t(cMuted, "  │  ")
		}
	}
	out = append(out, l.String())

	// Lignes 4-5 : fil des évènements récents.
	var recent []feedEntry
	for _, f := range g.feed {
		if time.Since(f.at) < 7*time.Second {
			recent = append(recent, f)
		}
	}
	if len(recent) > 2 {
		recent = recent[len(recent)-2:]
	}
	for i := 0; i < 2; i++ {
		if i < len(recent) {
			out = append(out, newLine(w).t(recent[i].color, " » "+recent[i].text).String())
		} else {
			out = append(out, "")
		}
	}
	if a.confirmLeave {
		out = append(out, newLine(w).t(bold+cGold, " Quitter la partie ? [O] oui / autre touche : non").String())
	} else {
		out = append(out, keyHelp(w, "←↑↓→/ZQSD", "diriger", "Espace", "stop", "B", "turbo", "1-4", "messages", "Échap", "quitter"))
	}
	return out
}
