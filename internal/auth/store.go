package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var (
	ErrSetupDone       = errors.New("setup already completed")
	ErrInvalidUsername = errors.New("username must be 1-64 characters: letters, digits, '.', '_' or '-'")
	ErrWeakPassword    = errors.New("password must be at least 8 characters")
	ErrBadCredentials  = errors.New("invalid username or password")
	ErrNoSession       = errors.New("no valid session")
	ErrNoUser          = errors.New("user not found")
	ErrBadRole         = errors.New("role must be admin or user")
	ErrUsernameTaken   = errors.New("username already taken")
	ErrBadQuota        = errors.New("monthly page quota must be a whole number from 0 to 1000000")
	ErrGuestNoPassword = errors.New("the guest account has no password")
	ErrGuestNameTaken  = errors.New(`a user named "guest" already exists; set TRUSTED_NETWORKS_USER to a user-role account`)
)

var usernameRE = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

type User struct {
	ID       int64
	Username string
	Role     string
	IsGuest  bool
}

func (u User) IsAdmin() bool { return u.Role == "admin" }

type Store struct {
	DB         *sql.DB
	Now        func() time.Time
	SessionTTL time.Duration
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Store) ttl() time.Duration {
	if s.SessionTTL > 0 {
		return s.SessionTTL
	}
	return 30 * 24 * time.Hour
}

// GuestUsername is the built-in account that trusted-network requests act as.
const GuestUsername = "guest"

// EnsureGuest returns the guest account, creating it if needed. It has no usable password.
func (s *Store) EnsureGuest(ctx context.Context) (User, error) {
	_, err := s.DB.ExecContext(ctx,
		`INSERT INTO users(username, password_hash, role, is_guest, created_at)
		 SELECT ?, '!', 'user', 1, ? WHERE NOT EXISTS (SELECT 1 FROM users WHERE is_guest = 1)
		 AND NOT EXISTS (SELECT 1 FROM users WHERE username = ?)`,
		GuestUsername, s.now().Unix(), GuestUsername)
	if err != nil {
		return User{}, err
	}
	u, err := s.UserByName(ctx, GuestUsername)
	if err != nil {
		return User{}, err
	}
	if !u.IsGuest {
		return User{}, ErrGuestNameTaken
	}
	return u, nil
}

// UserByName looks a user up, ignoring case.
func (s *Store) UserByName(ctx context.Context, name string) (User, error) {
	var u User
	var guest int
	err := s.DB.QueryRowContext(ctx, `SELECT id, username, role, is_guest FROM users WHERE username = ?`, name).
		Scan(&u.ID, &u.Username, &u.Role, &guest)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNoUser
	}
	u.IsGuest = guest != 0
	return u, err
}

func (s *Store) SetupNeeded(ctx context.Context) (bool, error) {
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE is_guest = 0`).Scan(&n); err != nil {
		return false, err
	}
	return n == 0, nil
}

func validate(username, pw string) error {
	if !usernameRE.MatchString(username) {
		return ErrInvalidUsername
	}
	if utf8.RuneCountInString(pw) < 8 {
		return ErrWeakPassword
	}
	return nil
}

// CreateFirstAdmin creates the admin only if no user exists. The check and insert
// are one statement, so concurrent callers cannot both succeed.
func (s *Store) CreateFirstAdmin(ctx context.Context, username, pw string) (User, error) {
	if err := validate(username, pw); err != nil {
		return User{}, err
	}
	hash, err := HashPassword(pw)
	if err != nil {
		return User{}, err
	}
	res, err := s.DB.ExecContext(ctx,
		`INSERT INTO users(username, password_hash, role, is_guest, created_at)
		 SELECT ?, ?, 'admin', 0, ? WHERE NOT EXISTS (SELECT 1 FROM users WHERE is_guest = 0)`,
		username, hash, s.now().Unix())
	if err != nil {
		return User{}, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return User{}, err
	} else if n == 0 {
		return User{}, ErrSetupDone
	}
	id, err := res.LastInsertId()
	if err != nil {
		return User{}, err
	}
	return User{ID: id, Username: username, Role: "admin"}, nil
}

// ValidQuota checks a monthly page quota; nil means no limit.
func ValidQuota(q *int) error {
	if q != nil && (*q < 0 || *q > 1_000_000) {
		return ErrBadQuota
	}
	return nil
}

// CreateUser adds an account; role is admin or user, quota nil means no limit.
func (s *Store) CreateUser(ctx context.Context, username, pw, role string, quota *int) (User, error) {
	if err := validate(username, pw); err != nil {
		return User{}, err
	}
	if role != "admin" && role != "user" {
		return User{}, ErrBadRole
	}
	if err := ValidQuota(quota); err != nil {
		return User{}, err
	}
	hash, err := HashPassword(pw)
	if err != nil {
		return User{}, err
	}
	res, err := s.DB.ExecContext(ctx,
		`INSERT INTO users(username, password_hash, role, is_guest, monthly_page_quota, created_at) VALUES (?,?,?,0,?,?)`,
		username, hash, role, quota, s.now().Unix())
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return User{}, ErrUsernameTaken
		}
		return User{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return User{}, err
	}
	return User{ID: id, Username: username, Role: role}, nil
}

// SetPassword replaces a user's password. Sessions are the caller's business.
func (s *Store) SetPassword(ctx context.Context, userID int64, pw string) error {
	if utf8.RuneCountInString(pw) < 8 {
		return ErrWeakPassword
	}
	var guest int
	err := s.DB.QueryRowContext(ctx, `SELECT is_guest FROM users WHERE id = ?`, userID).Scan(&guest)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNoUser
	}
	if err != nil {
		return err
	}
	if guest != 0 {
		return ErrGuestNoPassword
	}
	hash, err := HashPassword(pw)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, hash, userID)
	return err
}

// DeleteOtherSessions signs the user out everywhere except the session keepToken ("" = everywhere).
func (s *Store) DeleteOtherSessions(ctx context.Context, userID int64, keepToken string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND token_hash <> ?`, userID, hashToken(keepToken))
	return err
}

var (
	dummyOnce sync.Once
	dummyHash string
)

// Authenticate verifies credentials. A missing user still costs one argon2 verify.
func (s *Store) Authenticate(ctx context.Context, username, pw string) (User, error) {
	var u User
	var hash string
	var guest int
	err := s.DB.QueryRowContext(ctx,
		`SELECT id, username, role, is_guest, password_hash FROM users WHERE username = ?`, username).
		Scan(&u.ID, &u.Username, &u.Role, &guest, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		dummyOnce.Do(func() { dummyHash, _ = HashPassword("dummy-password") })
		VerifyPassword(dummyHash, pw)
		return User{}, ErrBadCredentials
	}
	if err != nil {
		return User{}, err
	}
	ok, err := VerifyPassword(hash, pw)
	if err != nil || !ok {
		return User{}, ErrBadCredentials
	}
	u.IsGuest = guest != 0
	return u, nil
}

func hashToken(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// NewSession returns a fresh token; only its SHA-256 is stored.
func (s *Store) NewSession(ctx context.Context, userID int64) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(b)
	now := s.now()
	_, err := s.DB.ExecContext(ctx,
		`INSERT INTO sessions(token_hash, user_id, expires_at, created_at) VALUES (?,?,?,?)`,
		hashToken(token), userID, now.Add(s.ttl()).Unix(), now.Unix())
	if err != nil {
		return "", err
	}
	return token, nil
}

// UserForToken resolves a session, extending it when less than half the TTL remains; extended
// reports that this call did.
func (s *Store) UserForToken(ctx context.Context, token string) (u User, extended bool, err error) {
	var guest int
	var expires int64
	th := hashToken(token)
	err = s.DB.QueryRowContext(ctx,
		`SELECT u.id, u.username, u.role, u.is_guest, s.expires_at
		 FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.token_hash = ?`, th).
		Scan(&u.ID, &u.Username, &u.Role, &guest, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, false, ErrNoSession
	}
	if err != nil {
		return User{}, false, err
	}
	now := s.now()
	if expires <= now.Unix() {
		s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, th)
		return User{}, false, ErrNoSession
	}
	if time.Unix(expires, 0).Sub(now) < s.ttl()/2 {
		if _, err := s.DB.ExecContext(ctx, `UPDATE sessions SET expires_at = ? WHERE token_hash = ?`,
			now.Add(s.ttl()).Unix(), th); err != nil {
			return User{}, false, err
		}
		extended = true
	}
	u.IsGuest = guest != 0
	return u, extended, nil
}

func (s *Store) DeleteSession(ctx context.Context, token string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hashToken(token))
	return err
}
