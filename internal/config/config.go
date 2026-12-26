package config

import (
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type Config struct {
	HTTPAddr            string
	LogLevel            slog.Level
	SessionCookieSecure bool
	StorageDir          string
	FrontendDir         string
	MaxPhotoSize        int64
	MaxFileSize         int64
	Postgres            PostgresConfig
}

func (cfg Config) PhotoStorageDir() string {
	return filepath.Join(cfg.StorageDir, "users", "photos")
}

func (cfg Config) FileStorageDir() string {
	return filepath.Join(cfg.StorageDir, "conversations", "files")
}

type PostgresConfig struct {
	Host     string
	Port     string
	Database string
	User     string
	Password string
	SSLMode  string
}

func (cfg PostgresConfig) ConnectionString() string {
	u := url.URL{
		Scheme:   "postgres",
		Host:     net.JoinHostPort(cfg.Host, cfg.Port),
		User:     url.UserPassword(cfg.User, cfg.Password),
		Path:     "/" + cfg.Database,
		RawQuery: url.Values{"sslmode": {cfg.SSLMode}}.Encode(),
	}
	return u.String()
}

func Default() Config {
	return Config{
		HTTPAddr:            "127.0.0.1:8080",
		LogLevel:            slog.LevelInfo,
		SessionCookieSecure: true,
		MaxFileSize:         10 * 1024 * 1024,
	}
}

func Load() (Config, error) {
	cfg := Default()

	if addr := os.Getenv("HTTP_ADDR"); addr != "" {
		cfg.HTTPAddr = addr
	}
	if value := os.Getenv("LOG_LEVEL"); value != "" {
		level, err := parseLogLevel(value)
		if err != nil {
			return Config{}, err
		}
		cfg.LogLevel = level
	}
	if sessionCookieSecureValue := os.Getenv("SESSION_COOKIE_SECURE"); sessionCookieSecureValue != "" {
		secure, err := strconv.ParseBool(sessionCookieSecureValue)
		if err != nil {
			return Config{}, fmt.Errorf("SESSION_COOKIE_SECURE must be a valid boolean")
		}
		cfg.SessionCookieSecure = secure
	}
	cfg.StorageDir = os.Getenv("STORAGE_DIR")
	cfg.FrontendDir = strings.TrimSpace(os.Getenv("FRONTEND_DIR"))
	if strings.TrimSpace(cfg.StorageDir) == "" {
		return Config{}, fmt.Errorf("STORAGE_DIR is required")
	}
	maxPhotoSizeValue := os.Getenv("MAX_PHOTO_SIZE")
	maxPhotoSize, err := strconv.ParseInt(maxPhotoSizeValue, 10, 64)
	if err != nil || maxPhotoSize <= 0 {
		return Config{}, fmt.Errorf("MAX_PHOTO_SIZE must be a positive integer number of bytes")
	}
	cfg.MaxPhotoSize = maxPhotoSize
	if value, exists := os.LookupEnv("MAX_FILE_SIZE"); exists {
		maxFileSize, err := strconv.ParseInt(value, 10, 64)
		if err != nil || maxFileSize <= 0 {
			return Config{}, fmt.Errorf("MAX_FILE_SIZE must be a positive integer number of bytes")
		}
		cfg.MaxFileSize = maxFileSize
	}

	cfg.Postgres = PostgresConfig{
		Host:     os.Getenv("POSTGRES_HOST"),
		Port:     os.Getenv("POSTGRES_PORT"),
		Database: os.Getenv("POSTGRES_DB"),
		User:     os.Getenv("POSTGRES_USER"),
		Password: os.Getenv("POSTGRES_PASSWORD"),
		SSLMode:  os.Getenv("POSTGRES_SSLMODE"),
	}

	if err := cfg.Postgres.validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func parseLogLevel(value string) (slog.Level, error) {
	switch strings.ToUpper(strings.TrimSpace(value)) {
	case "DEBUG":
		return slog.LevelDebug, nil
	case "INFO":
		return slog.LevelInfo, nil
	case "WARN":
		return slog.LevelWarn, nil
	case "ERROR":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("LOG_LEVEL must be DEBUG, INFO, WARN or ERROR")
	}
}

func (cfg PostgresConfig) validate() error {
	for _, field := range []struct{ name, value string }{
		{"POSTGRES_HOST", cfg.Host},
		{"POSTGRES_PORT", cfg.Port},
		{"POSTGRES_DB", cfg.Database},
		{"POSTGRES_USER", cfg.User},
		{"POSTGRES_SSLMODE", cfg.SSLMode},
	} {
		if strings.TrimSpace(field.value) == "" {
			return fmt.Errorf("%s is required", field.name)
		}
	}
	if cfg.Password == "" {
		return fmt.Errorf("POSTGRES_PASSWORD is required")
	}
	port, err := strconv.ParseUint(cfg.Port, 10, 16)
	if err != nil || port == 0 {
		return fmt.Errorf("POSTGRES_PORT must be an integer between 1 and 65535")
	}

	switch cfg.SSLMode {
	case "disable", "allow", "prefer", "require", "verify-ca", "verify-full":
		return nil
	default:
		return fmt.Errorf("POSTGRES_SSLMODE must be disable, allow, prefer, require, verify-ca or verify-full")
	}
}
