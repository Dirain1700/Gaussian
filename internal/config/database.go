// Package config reads startup settings without changing the process environment.
package config

import (
	"errors"
	"net"
	"net/url"
	"os"
	"strconv"

	"github.com/joho/godotenv"
)

// DatabaseURL uses environment variables before values from the optional env file.
// An explicit DATABASE_URL retains compatibility with existing deployments.
func DatabaseURL(envFile string) (string, error) {
	values := map[string]string{}
	if envFile != "" {
		var err error
		values, err = godotenv.Read(envFile)
		if err != nil && (envFile != ".env" || !errors.Is(err, os.ErrNotExist)) {
			// Parser errors can contain the original line, including a password.
			return "", errors.New("cannot read or parse environment file")
		}
	}
	lookup := func(key, fallback string) string {
		value, exists := os.LookupEnv(key)
		if !exists {
			value = values[key]
		}
		if value == "" {
			return fallback
		}
		return value
	}
	if explicit := lookup("DATABASE_URL", ""); explicit != "" {
		return explicit, nil
	}
	password := lookup("POSTGRES_PASSWORD", "")
	if password == "" {
		return "", errors.New("POSTGRES_PASSWORD is required (or set DATABASE_URL)")
	}
	port := lookup("POSTGRES_PORT", "5432")
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", errors.New("POSTGRES_PORT must be between 1 and 65535")
	}
	database := lookup("POSTGRES_DB", "gaussian")
	u := url.URL{
		Scheme:  "postgresql",
		Host:    net.JoinHostPort(lookup("POSTGRES_HOST", "127.0.0.1"), strconv.Itoa(n)),
		User:    url.UserPassword(lookup("POSTGRES_USER", "gaussian"), password),
		Path:    "/" + database,
		RawPath: "/" + url.PathEscape(database),
	}
	query := url.Values{"sslmode": {lookup("POSTGRES_SSLMODE", "disable")}}
	u.RawQuery = query.Encode()
	if _, err := url.Parse(u.String()); err != nil {
		return "", errors.New("invalid POSTGRES connection settings")
	}
	return u.String(), nil
}
