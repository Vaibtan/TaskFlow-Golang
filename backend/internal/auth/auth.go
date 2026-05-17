package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/httpx"
	platformmetrics "github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/metrics"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Service struct {
	db        *pgxpool.Pool
	secret    []byte
	tokenTTL  time.Duration
	telemetry platformmetrics.DomainRecorder
}

type User struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	CreatedAt time.Time `json:"created_at"`
}

type AuthResult struct {
	Token string `json:"token"`
	User  User   `json:"user"`
}

type Identity struct {
	UserID uuid.UUID
	Email  string
	// ExpiresAt is the token's expiry. Long-lived consumers (the collab
	// WebSocket gateway, #33) use it to close the connection at expiry;
	// the zero value means "no expiry enforcement".
	ExpiresAt time.Time
}

type registerRequest struct {
	Name     string `json:"name"`
	Email    string `json:"email"`
	Password string `json:"password"`
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type contextKey string

const identityContextKey contextKey = "identity"

func NewService(db *pgxpool.Pool, secret string, ttl time.Duration, telemetry platformmetrics.DomainRecorder) *Service {
	if telemetry == nil {
		telemetry = platformmetrics.NewNoopDomainRecorder()
	}

	return &Service{db: db, secret: []byte(secret), tokenTTL: ttl, telemetry: telemetry}
}

func (s *Service) MountRoutes(router chi.Router) {
	router.Post("/register", s.handleRegister)
	router.Post("/login", s.handleLogin)
}

func (s *Service) Register(ctx context.Context, req registerRequest) (result AuthResult, err error) {
	defer func() {
		s.telemetry.ObserveAuthAttempt("register", platformmetrics.ResultLabel(err))
	}()

	fields := make(map[string]string)
	if strings.TrimSpace(req.Name) == "" {
		fields["name"] = "is required"
	}
	if strings.TrimSpace(req.Email) == "" {
		fields["email"] = "is required"
	}
	if len(req.Password) < 8 {
		fields["password"] = "must be at least 8 characters"
	}
	if len(fields) > 0 {
		return AuthResult{}, httpx.ValidationError(fields)
	}

	passwordHash, err := bcrypt.GenerateFromPassword([]byte(req.Password), 12)
	if err != nil {
		return AuthResult{}, err
	}

	var user User
	err = s.db.QueryRow(
		ctx,
		`insert into users (name, email, password_hash)
		 values ($1, lower($2), $3)
		 returning id, name, email, created_at`,
		strings.TrimSpace(req.Name),
		strings.TrimSpace(req.Email),
		string(passwordHash),
	).Scan(&user.ID, &user.Name, &user.Email, &user.CreatedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return AuthResult{}, httpx.ValidationError(map[string]string{"email": "is already in use"})
		}
		return AuthResult{}, err
	}

	var token string
	token, err = s.issueToken(user)
	if err != nil {
		return AuthResult{}, err
	}

	return AuthResult{Token: token, User: user}, nil
}

func (s *Service) Login(ctx context.Context, req loginRequest) (result AuthResult, err error) {
	defer func() {
		s.telemetry.ObserveAuthAttempt("login", platformmetrics.ResultLabel(err))
	}()

	fields := make(map[string]string)
	if strings.TrimSpace(req.Email) == "" {
		fields["email"] = "is required"
	}
	if strings.TrimSpace(req.Password) == "" {
		fields["password"] = "is required"
	}
	if len(fields) > 0 {
		return AuthResult{}, httpx.ValidationError(fields)
	}

	var (
		user         User
		passwordHash string
	)
	err = s.db.QueryRow(
		ctx,
		`select id, name, email, created_at, password_hash from users where email = lower($1)`,
		strings.TrimSpace(req.Email),
	).Scan(&user.ID, &user.Name, &user.Email, &user.CreatedAt, &passwordHash)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return AuthResult{}, httpx.UnauthorizedError()
		}
		return AuthResult{}, err
	}

	if bcrypt.CompareHashAndPassword([]byte(passwordHash), []byte(req.Password)) != nil {
		return AuthResult{}, httpx.UnauthorizedError()
	}

	var token string
	token, err = s.issueToken(user)
	if err != nil {
		return AuthResult{}, err
	}

	return AuthResult{Token: token, User: user}, nil
}

func (s *Service) issueToken(user User) (string, error) {
	claims := jwt.MapClaims{
		"user_id": user.ID.String(),
		"email":   user.Email,
		"exp":     time.Now().Add(s.tokenTTL).Unix(),
		"iat":     time.Now().Unix(),
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(s.secret)
}

func (s *Service) ParseToken(rawToken string) (Identity, error) {
	token, err := jwt.Parse(rawToken, func(token *jwt.Token) (any, error) {
		if token.Method != jwt.SigningMethodHS256 {
			return nil, httpx.UnauthorizedError()
		}
		return s.secret, nil
	})
	if err != nil || !token.Valid {
		return Identity{}, httpx.UnauthorizedError()
	}

	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return Identity{}, httpx.UnauthorizedError()
	}

	rawUserID, ok := claims["user_id"].(string)
	if !ok {
		return Identity{}, httpx.UnauthorizedError()
	}

	userID, err := uuid.Parse(rawUserID)
	if err != nil {
		return Identity{}, httpx.UnauthorizedError()
	}

	email, _ := claims["email"].(string)

	var expiresAt time.Time
	if exp, ok := claims["exp"].(float64); ok {
		expiresAt = time.Unix(int64(exp), 0)
	}
	return Identity{UserID: userID, Email: email, ExpiresAt: expiresAt}, nil
}

func IdentityFromContext(ctx context.Context) (Identity, bool) {
	identity, ok := ctx.Value(identityContextKey).(Identity)
	return identity, ok
}

func (s *Service) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := r.Header.Get("Authorization")
		if !strings.HasPrefix(header, "Bearer ") {
			httpx.WriteError(w, r, httpx.UnauthorizedError())
			return
		}

		identity, err := s.ParseToken(strings.TrimPrefix(header, "Bearer "))
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}

		ctx := context.WithValue(r.Context(), identityContextKey, identity)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Service) handleRegister(w http.ResponseWriter, r *http.Request) {
	var req registerRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, httpx.ValidationError(map[string]string{"body": "is invalid"}))
		return
	}

	result, err := s.Register(r.Context(), req)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	httpx.WriteJSON(w, http.StatusCreated, result)
}

func (s *Service) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, httpx.ValidationError(map[string]string{"body": "is invalid"}))
		return
	}

	result, err := s.Login(r.Context(), req)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, result)
}
