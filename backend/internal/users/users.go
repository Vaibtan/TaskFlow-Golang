package users

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/httpx"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Service struct {
	db *pgxpool.Pool
}

type UserSummary struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Email string    `json:"email"`
}

func NewService(db *pgxpool.Pool) *Service {
	return &Service{db: db}
}

func (s *Service) MountRoutes(router chi.Router) {
	router.Get("/", s.handleSearch)
}

func (s *Service) handleSearch(w http.ResponseWriter, r *http.Request) {
	query := strings.TrimSpace(r.URL.Query().Get("query"))
	if query == "" {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"users": []UserSummary{}})
		return
	}

	rows, err := s.db.Query(r.Context(), `
		select id, name, email
		from users
		where name ilike $1 or email ilike $1
		order by name asc
		limit 10
	`, "%"+query+"%")
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	defer rows.Close()

	users := make([]UserSummary, 0)
	for rows.Next() {
		var user UserSummary
		if err := rows.Scan(&user.ID, &user.Name, &user.Email); err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		users = append(users, user)
	}
	if err := rows.Err(); err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{"users": users})
}
