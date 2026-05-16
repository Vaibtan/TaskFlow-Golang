package config

import "os"

type Config struct {
	Environment      string
	Port             string
	DatabaseURL      string
	RedisURL         string
	JWTSecret        string
	JWTTTLHours      int
	SeedUserName     string
	SeedUserEmail    string
	SeedUserPassword string
}

func Load() Config {
	return Config{
		Environment:      getEnv("APP_ENV", "development"),
		Port:             getEnv("PORT", "8080"),
		DatabaseURL:      getEnv("DATABASE_URL", "postgres://taskflow:taskflow@db:5432/taskflow?sslmode=disable"),
		RedisURL:         getEnv("REDIS_URL", "redis://redis:6379/0"),
		JWTSecret:        getEnv("JWT_SECRET", ""),
		JWTTTLHours:      24,
		SeedUserName:     getEnv("SEED_USER_NAME", "TaskFlow Demo"),
		SeedUserEmail:    getEnv("SEED_USER_EMAIL", "test@example.com"),
		SeedUserPassword: getEnv("SEED_USER_PASSWORD", "password123"),
	}
}

func getEnv(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok && value != "" {
		return value
	}

	return fallback
}
