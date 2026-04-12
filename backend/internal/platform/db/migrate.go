package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	_ "github.com/lib/pq"
)

func RunMigrations(ctx context.Context, databaseURL string) error {
	migrationsPath, err := repoRelativePath("migrations")
	if err != nil {
		return err
	}

	for attempt := 0; attempt < 20; attempt++ {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("run migrations: %w", err)
		}

		retryable, runErr := runMigrationsOnce(ctx, databaseURL, migrationsPath)
		err = runErr
		if err == nil {
			return nil
		}
		if !retryable {
			return fmt.Errorf("run migrations: %w", err)
		}
		if err := waitForRetry(ctx, 2*time.Second); err != nil {
			return fmt.Errorf("run migrations: %w", err)
		}
	}

	return fmt.Errorf("run migrations: %w", err)
}

func runMigrationsOnce(ctx context.Context, databaseURL, migrationsPath string) (bool, error) {
	sqlDB, err := sql.Open("postgres", databaseURL)
	if err != nil {
		return false, fmt.Errorf("open sql db: %w", err)
	}
	defer sqlDB.Close()

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(pingCtx); err != nil {
		return true, fmt.Errorf("ping sql db: %w", err)
	}

	driver, err := postgres.WithInstance(sqlDB, &postgres.Config{})
	if err != nil {
		return true, fmt.Errorf("postgres driver: %w", err)
	}

	migrator, err := migrate.NewWithDatabaseInstance("file://"+filepath.ToSlash(migrationsPath), "postgres", driver)
	if err != nil {
		return false, fmt.Errorf("create migrator: %w", err)
	}
	defer func() {
		_, _ = migrator.Close()
	}()

	err = migrator.Up()
	if err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return false, err
	}

	return false, nil
}

func repoRelativePath(path string) (string, error) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		return "", fmt.Errorf("resolve runtime path")
	}

	return filepath.Clean(filepath.Join(filepath.Dir(filename), "..", "..", "..", path)), nil
}
