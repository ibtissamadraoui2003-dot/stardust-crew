package main

// Lecture du clavier en mode « brut » (raw) : chaque touche arrive tout de
// suite, sans attendre Entrée et sans s'afficher.

import (
	"os"
	"unicode/utf8"
)

// Codes des touches spéciales.
const (
	keyRune = iota
	keyUp
	keyDown
	keyLeft
	keyRight
	keyEnter
	keyEsc
	keyBackspace
	keyCtrlC
	keyTab
)

// Key est une touche pressée.
type Key struct {
	Code int
	Rune rune
}

// readKeys lit le clavier et envoie les touches dans le canal.
func readKeys(ch chan<- Key) {
	buf := make([]byte, 256)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			return
		}
		for _, k := range parseKeys(buf[:n]) {
			ch <- k
		}
	}
}

// parseKeys découpe une lecture en touches. Les flèches arrivent sous forme de
// séquences d'échappement : ESC [ A (haut), B (bas), C (droite), D (gauche).
func parseKeys(b []byte) []Key {
	var keys []Key
	for i := 0; i < len(b); {
		c := b[i]
		switch {
		case c == 0x1b:
			if i+2 < len(b) && (b[i+1] == '[' || b[i+1] == 'O') {
				code := 0
				switch b[i+2] {
				case 'A':
					code = keyUp
				case 'B':
					code = keyDown
				case 'C':
					code = keyRight
				case 'D':
					code = keyLeft
				}
				if code != 0 {
					keys = append(keys, Key{Code: code})
					i += 3
					continue
				}
				// autre séquence (F1, Suppr...) : on l'ignore jusqu'à sa lettre finale
				j := i + 2
				for j < len(b) && !(b[j] >= 0x40 && b[j] <= 0x7e) {
					j++
				}
				i = j + 1
				continue
			}
			keys = append(keys, Key{Code: keyEsc})
			i++
		case c == '\r' || c == '\n':
			keys = append(keys, Key{Code: keyEnter})
			i++
		case c == 127 || c == 8:
			keys = append(keys, Key{Code: keyBackspace})
			i++
		case c == 3:
			keys = append(keys, Key{Code: keyCtrlC})
			i++
		case c == '\t':
			keys = append(keys, Key{Code: keyTab})
			i++
		case c < 0x20:
			i++
		default:
			r, size := utf8.DecodeRune(b[i:])
			keys = append(keys, Key{Code: keyRune, Rune: r})
			i += size
		}
	}
	return keys
}
