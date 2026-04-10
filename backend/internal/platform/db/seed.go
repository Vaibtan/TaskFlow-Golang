package db

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"github.com/jackc/pgx/v5/pgxpool"
)

type SeedConfig struct {
	Name     string
	Email    string
	Password string
}

func Seed(ctx context.Context, pool *pgxpool.Pool, cfg SeedConfig) error {
	var exists bool
	if err := pool.QueryRow(ctx, `select exists(select 1 from users where email = $1)`, cfg.Email).Scan(&exists); err != nil {
		return fmt.Errorf("check seed user: %w", err)
	}

	if exists {
		return nil
	}

	passwordHash, err := bcrypt.GenerateFromPassword([]byte(cfg.Password), 12)
	if err != nil {
		return fmt.Errorf("hash seed password: %w", err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin seed tx: %w", err)
	}
	defer tx.Rollback(ctx)

	var userID string
	if err := tx.QueryRow(
		ctx,
		`insert into users (name, email, password_hash) values ($1, $2, $3) returning id`,
		cfg.Name,
		cfg.Email,
		string(passwordHash),
	).Scan(&userID); err != nil {
		return fmt.Errorf("insert seed user: %w", err)
	}

	seedPath, err := repoRelativePath(filepath.Join("seeds", "seed.sql"))
	if err != nil {
		return err
	}

	seedSQL, err := os.ReadFile(seedPath)
	if err != nil {
		return fmt.Errorf("read seed sql: %w", err)
	}

	seedStatement := strings.ReplaceAll(string(seedSQL), "{{USER_ID}}", userID)
	if _, err := tx.Exec(ctx, seedStatement); err != nil {
		return fmt.Errorf("exec seed sql: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit seed tx: %w", err)
	}

	return nil
}
