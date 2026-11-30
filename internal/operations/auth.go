package operations

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

const sessionCookie = "ledgerflow_session"

type User struct {
	ID          string `json:"id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
	CSRFToken   string `json:"csrf_token,omitempty"`
}

type authContextKey struct{}

func BootstrapDemoUser(ctx context.Context, pool *pgxpool.Pool, email, displayName, password, role string) error {
	if email == "" || password == "" {
		return nil
	}
	if len(password) < 12 {
		return errors.New("demo password must contain at least 12 characters")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	_, err = pool.Exec(ctx, `INSERT INTO operations_users(email,display_name,password_hash,role)
		VALUES ($1,$2,$3,$4) ON CONFLICT ((lower(email))) DO UPDATE
		SET display_name=EXCLUDED.display_name,password_hash=EXCLUDED.password_hash,role=EXCLUDED.role,active=true,updated_at=now()`,
		strings.ToLower(email), displayName, string(hash), role)
	return err
}

func randomToken() (string, error) {
	value := make([]byte, 32)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return hex.EncodeToString(value), nil
}

func hashToken(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

func (h *Handler) authenticate(r *http.Request) (User, error) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil || cookie.Value == "" {
		return User{}, pgx.ErrNoRows
	}
	var user User
	var csrfHash string
	err = h.pool.QueryRow(r.Context(), `SELECT u.id::text,u.email,u.display_name,u.role,s.csrf_hash
		FROM operations_sessions s JOIN operations_users u ON u.id=s.user_id
		WHERE s.token_hash=$1 AND s.expires_at>now() AND u.active`, hashToken(cookie.Value)).Scan(
		&user.ID, &user.Email, &user.DisplayName, &user.Role, &csrfHash)
	if err != nil {
		return User{}, err
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if csrf := r.Header.Get("X-CSRF-Token"); csrf == "" || subtle.ConstantTimeCompare([]byte(hashToken(csrf)), []byte(csrfHash)) != 1 {
			return User{}, errCSRF
		}
	}
	_, _ = h.pool.Exec(r.Context(), "UPDATE operations_sessions SET last_seen_at=now() WHERE token_hash=$1", hashToken(cookie.Value))
	return user, nil
}

var errCSRF = errors.New("invalid CSRF token")

func (h *Handler) requireAuth(operatorOnly bool, next func(http.ResponseWriter, *http.Request, User)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, err := h.authenticate(r)
		if err != nil {
			code, message := http.StatusUnauthorized, "authentication required"
			if errors.Is(err, errCSRF) {
				code, message = http.StatusForbidden, "invalid CSRF token"
			}
			writeError(w, code, "unauthorized", message)
			return
		}
		if operatorOnly && user.Role != "operator" {
			writeError(w, http.StatusForbidden, "forbidden", "operator role required")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), authContextKey{}, user)), user)
	}
}

func setSessionCookie(w http.ResponseWriter, token string, secure bool, expires time.Time) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", HttpOnly: true,
		Secure: secure, SameSite: http.SameSiteStrictMode, Expires: expires, MaxAge: int(time.Until(expires).Seconds())})
}
