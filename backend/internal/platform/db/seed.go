package db

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/workspaces"
)

type SeedConfig struct {
	Name     string
	Email    string
	Password string
}

func Seed(ctx context.Context, pool *pgxpool.Pool, cfg SeedConfig) error {
	seedEmail := strings.ToLower(strings.TrimSpace(cfg.Email))
	seedName := strings.TrimSpace(cfg.Name)

	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin seed tx: %w", err)
	}
	defer tx.Rollback(ctx)

	var userID string
	if err := tx.QueryRow(ctx, `select id from users where email = $1`, seedEmail).Scan(&userID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			passwordHash, hashErr := bcrypt.GenerateFromPassword([]byte(cfg.Password), 12)
			if hashErr != nil {
				return fmt.Errorf("hash seed password: %w", hashErr)
			}

			if err := tx.QueryRow(
				ctx,
				`insert into users (name, email, password_hash) values ($1, $2, $3) returning id`,
				seedName,
				seedEmail,
				string(passwordHash),
			).Scan(&userID); err != nil {
				return fmt.Errorf("insert seed user: %w", err)
			}
		} else {
			return fmt.Errorf("load seed user: %w", err)
		}
	}

	parsedUserID, err := uuid.Parse(userID)
	if err != nil {
		return fmt.Errorf("parse seed user id: %w", err)
	}

	workspaceID, err := workspaces.EnsurePersonal(ctx, tx, parsedUserID)
	if err != nil {
		return fmt.Errorf("ensure seed workspace: %w", err)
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
	seedStatement = strings.ReplaceAll(seedStatement, "{{WORKSPACE_ID}}", workspaceID.String())
	if _, err := tx.Exec(ctx, seedStatement); err != nil {
		return fmt.Errorf("exec seed sql: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit seed tx: %w", err)
	}

	return nil
}
