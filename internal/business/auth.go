package business

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"stardust/internal/dao"
	"stardust/internal/models"
)

// AuthService gère la connexion des joueurs.
type AuthService struct {
	players dao.PlayerDAO
}

// NewAuthService crée le service d'authentification.
func NewAuthService(players dao.PlayerDAO) *AuthService {
	return &AuthService{players: players}
}

// Login connecte un joueur. Si le pseudo n'existe pas encore, le compte est
// créé (inscription automatique). Renvoie aussi created = true dans ce cas.
func (a *AuthService) Login(ctx context.Context, name, password string, isBot bool) (*models.Player, bool, error) {
	for attempt := 0; attempt < 2; attempt++ {
		p, err := a.players.FindPlayerByName(ctx, name)
		switch {
		case err == nil:
			if !VerifyPassword(p.PasswordHash, password) {
				return nil, false, ErrWrongPassword
			}
			now := time.Now().UTC()
			if err := a.players.TouchLogin(ctx, p.ID, now); err == nil {
				p.LastLogin = now
			}
			return p, false, nil

		case errors.Is(err, dao.ErrNotFound):
			p, err = a.players.CreatePlayer(ctx, name, HashPassword(password), isBot)
			if errors.Is(err, dao.ErrDuplicate) {
				continue // créé au même instant par une autre connexion : on recommence
			}
			if err != nil {
				log.Printf("[auth] création du compte %q impossible : %v", name, err)
				return nil, false, ErrStorage
			}
			return p, true, nil

		default:
			log.Printf("[auth] lecture du compte %q impossible : %v", name, err)
			return nil, false, ErrStorage
		}
	}
	return nil, false, ErrStorage
}

// ---- Mots de passe -----------------------------------------------------------
//
// Les mots de passe ne sont jamais stockés en clair : on stocke
// PBKDF2-HMAC-SHA256(mot de passe, sel aléatoire, 10 000 itérations).
// Format : pbkdf2-sha256$<itérations>$<sel hex>$<empreinte hex>

const pbkdf2Iterations = 10000

// HashPassword calcule l'empreinte d'un mot de passe avec un sel aléatoire.
func HashPassword(password string) string {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		panic(err) // le générateur aléatoire du système ne peut pas échouer en pratique
	}
	dk := pbkdf2SHA256([]byte(password), salt, pbkdf2Iterations, 32)
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", pbkdf2Iterations, hex.EncodeToString(salt), hex.EncodeToString(dk))
}

// VerifyPassword compare un mot de passe à une empreinte stockée (comparaison
// en temps constant pour ne rien révéler par la durée du calcul).
func VerifyPassword(stored, password string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1 || iter > 1_000_000 {
		return false
	}
	salt, err1 := hex.DecodeString(parts[2])
	want, err2 := hex.DecodeString(parts[3])
	if err1 != nil || err2 != nil || len(want) == 0 {
		return false
	}
	got := pbkdf2SHA256([]byte(password), salt, iter, len(want))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// pbkdf2SHA256 implémente PBKDF2 (RFC 8018) avec HMAC-SHA256.
func pbkdf2SHA256(password, salt []byte, iter, keyLen int) []byte {
	prf := hmac.New(sha256.New, password)
	hLen := prf.Size()
	blocks := (keyLen + hLen - 1) / hLen
	dk := make([]byte, 0, blocks*hLen)
	u := make([]byte, hLen)
	for block := 1; block <= blocks; block++ {
		prf.Reset()
		prf.Write(salt)
		prf.Write([]byte{byte(block >> 24), byte(block >> 16), byte(block >> 8), byte(block)})
		dk = prf.Sum(dk)
		t := dk[len(dk)-hLen:]
		copy(u, t)
		for n := 2; n <= iter; n++ {
			prf.Reset()
			prf.Write(u)
			u = prf.Sum(u[:0])
			for i := range u {
				t[i] ^= u[i]
			}
		}
	}
	return dk[:keyLen]
}
