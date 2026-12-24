package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrTokenName = errors.New("token name must be 1-64 characters")
	ErrNoToken   = errors.New("token not found")
)

const tokenPrefix = "printery_"

// APIToken is a personal token as listed; the secret itself is never stored or listed.
type APIToken struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

// NewAPIToken creates a token and returns it with its plain secret, shown only this once.
func (s *Store) NewAPIToken(ctx context.Context, userID int64, name string) (APIToken, string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > 64 {
		return APIToken{}, "", ErrTokenName
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return APIToken{}, "", err
	}
	plain := tokenPrefix + base64.RawURLEncoding.EncodeToString(b)
	now := s.now()
	res, err := s.DB.ExecContext(ctx,
		`INSERT INTO api_tokens(user_id, name, token_hash, created_at) VALUES (?,?,?,?)`,
		userID, name, hashToken(plain), now.Unix())
	if err != nil {
		return APIToken{}, "", err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return APIToken{}, "", err
	}
	return APIToken{ID: id, Name: name, CreatedAt: time.Unix(now.Unix(), 0)}, plain, nil
}

func (s *Store) ListAPITokens(ctx context.Context, userID int64) ([]APIToken, error) {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT id, name, created_at, last_used_at FROM api_tokens WHERE user_id = ? ORDER BY id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIToken{}
	for rows.Next() {
		var t APIToken
		var created int64
		var used sql.NullInt64
		if err := rows.Scan(&t.ID, &t.Name, &created, &used); err != nil {
			return nil, err
		}
		t.CreatedAt = time.Unix(created, 0)
		if used.Valid {
			u := time.Unix(used.Int64, 0)
			t.LastUsedAt = &u
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// DeleteAPIToken revokes one of the user's own tokens.
func (s *Store) DeleteAPIToken(ctx context.Context, userID, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM api_tokens WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNoToken
	}
	return nil
}

// UserForAPIToken resolves a bearer token and records when it was last used.
func (s *Store) UserForAPIToken(ctx context.Context, token string) (User, error) {
	if !strings.HasPrefix(token, tokenPrefix) {
		return User{}, ErrNoSession
	}
	var u User
	var guest int
	th := hashToken(token)
	err := s.DB.QueryRowContext(ctx,
		`SELECT u.id, u.username, u.role, u.is_guest FROM api_tokens t JOIN users u ON u.id = t.user_id
		 WHERE t.token_hash = ?`, th).Scan(&u.ID, &u.Username, &u.Role, &guest)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNoSession
	}
	if err != nil {
		return User{}, err
	}
	// shortcut: one write per API call; fine for home polling rates, batch it if tokens get busy.
	if _, err := s.DB.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = ? WHERE token_hash = ?`, s.now().Unix(), th); err != nil {
		return User{}, err
	}
	u.IsGuest = guest != 0
	return u, nil
}
