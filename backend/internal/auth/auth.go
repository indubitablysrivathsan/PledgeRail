package auth

import (
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/pledgerail/backend/internal/ledger"
	"github.com/pledgerail/backend/internal/repository"
	"github.com/pledgerail/backend/internal/shared"
)

const pbkdf2Iter = 210_000

func HashPassword(pw string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	k, err := pbkdf2.Key(sha256.New, pw, salt, pbkdf2Iter, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", pbkdf2Iter, hex.EncodeToString(salt), hex.EncodeToString(k)), nil
}

func VerifyPassword(pw, enc string) bool {
	p := strings.Split(enc, "$")
	if len(p) != 4 || p[0] != "pbkdf2-sha256" {
		return false
	}
	iter, _ := strconv.Atoi(p[1])
	salt, _ := hex.DecodeString(p[2])
	want, _ := hex.DecodeString(p[3])
	k, err := pbkdf2.Key(sha256.New, pw, salt, iter, 32)
	return err == nil && subtle.ConstantTimeCompare(k, want) == 1
}

type Claims struct {
	Sub   string      `json:"sub"`
	Role  shared.Role `json:"role"`
	Org   string      `json:"org"`
	Email string      `json:"email"`
	Exp   int64       `json:"exp"`
}

var b64 = base64.RawURLEncoding

func Sign(secret string, c Claims) string {
	h := b64.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	pl, _ := json.Marshal(c)
	body := h + "." + b64.EncodeToString(pl)
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(body))
	return body + "." + b64.EncodeToString(m.Sum(nil))
}

func Verify(secret, token string, now time.Time) (Claims, error) {
	var c Claims
	p := strings.Split(token, ".")
	if len(p) != 3 {
		return c, shared.Unauthorized("malformed token")
	}
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(p[0] + "." + p[1]))
	sig, err := b64.DecodeString(p[2])
	if err != nil || !hmac.Equal(sig, m.Sum(nil)) {
		return c, shared.Unauthorized("invalid token signature")
	}
	raw, err := b64.DecodeString(p[1])
	if err != nil || json.Unmarshal(raw, &c) != nil {
		return c, shared.Unauthorized("invalid token payload")
	}
	if now.Unix() >= c.Exp {
		return c, shared.Unauthorized("token expired")
	}
	return c, nil
}

type Service struct {
	store    *repository.Store
	secret   string
	ttl      time.Duration
	platform string
	Now      func() time.Time
}

func NewService(s *repository.Store, secret string, ttl time.Duration, platformOrg string) *Service {
	return &Service{store: s, secret: secret, ttl: ttl, platform: platformOrg, Now: time.Now}
}

type LoginResult struct {
	Token string      `json:"token"`
	User  shared.User `json:"user"`
}

func (s *Service) Login(ctx context.Context, email, pw string) (LoginResult, error) {
	u, ok, err := s.store.Users.Find(ctx, func(u shared.User) bool { return strings.EqualFold(u.Email, email) })
	if err != nil {
		return LoginResult{}, err
	}
	if !ok || !VerifyPassword(pw, u.PasswordHash) {
		return LoginResult{}, shared.Unauthorized("invalid credentials")
	}
	tok := Sign(s.secret, Claims{Sub: u.ID, Role: u.Role, Org: u.OrganisationID, Email: u.Email, Exp: s.Now().Add(s.ttl).Unix()})
	return LoginResult{tok, u.View()}, nil
}

// Register creates BORROWER accounts only; institutional users are provisioned by admins/seed.
func (s *Service) Register(ctx context.Context, name, email, pw string) (shared.User, error) {
	if name == "" || !strings.Contains(email, "@") || len(pw) < 8 {
		return shared.User{}, shared.BadRequest("name, valid email and password (min 8 chars) required")
	}
	s.store.Mu.Lock()
	defer s.store.Mu.Unlock()
	if _, ok, _ := s.store.Users.Find(ctx, func(u shared.User) bool { return strings.EqualFold(u.Email, email) }); ok {
		return shared.User{}, shared.Conflict("email already registered")
	}
	h, err := HashPassword(pw)
	if err != nil {
		return shared.User{}, err
	}
	u := shared.User{ID: shared.NewID(), Name: name, Email: strings.ToLower(email), Role: shared.RoleBorrower, PasswordHash: h, CreatedAt: s.Now().UTC()}
	return u.View(), s.store.Users.Put(ctx, u)
}

func (s *Service) Me(ctx context.Context, id string) (shared.User, error) {
	u, ok, err := s.store.Users.Get(ctx, id)
	if err != nil {
		return u, err
	}
	if !ok {
		return u, shared.NotFound("user not found")
	}
	return u.View(), nil
}

func (s *Service) Verify(token string) (Claims, error) { return Verify(s.secret, token, s.Now()) }

// Platform is the ledger identity used for borrower-initiated operations.
func (s *Service) Platform() ledger.Caller {
	return ledger.Caller{OrgID: s.platform, OrgType: shared.OrgNetworkOperator}
}

// CallerFor maps an authenticated institutional user to its ledger identity.
func (s *Service) CallerFor(ctx context.Context, orgID string) (ledger.Caller, error) {
	o, ok, err := s.store.Orgs.Get(ctx, orgID)
	if err != nil {
		return ledger.Caller{}, err
	}
	if !ok {
		return ledger.Caller{}, shared.Forbidden("user has no organisation")
	}
	return ledger.Caller{OrgID: o.ID, OrgType: o.OrganisationType}, nil
}
