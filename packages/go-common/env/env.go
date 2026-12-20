// Package env reads configuration from the environment. Secrets may come from a file
// named by KEY_FILE, which is how Docker Compose mounts them.
package env

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Reader collects every problem so that a bad configuration is reported in one go.
type Reader struct{ errs []error }

func (r *Reader) lookup(key string) (string, bool) {
	if path := os.Getenv(key + "_FILE"); path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			r.errs = append(r.errs, fmt.Errorf("%s_FILE: %w", key, err))
			return "", false
		}
		return strings.TrimRight(string(b), "\r\n"), true
	}
	return os.LookupEnv(key)
}

func (r *Reader) Required(key string) string {
	v, _ := r.lookup(key)
	if v == "" {
		r.errs = append(r.errs, fmt.Errorf("%s is required", key))
	}
	return v
}

func (r *Reader) String(key, fallback string) string {
	if v, ok := r.lookup(key); ok && v != "" {
		return v
	}
	return fallback
}

func (r *Reader) Int(key string, fallback int) int {
	return parse(r, key, fallback, strconv.Atoi)
}

func (r *Reader) Bool(key string, fallback bool) bool {
	return parse(r, key, fallback, strconv.ParseBool)
}

func (r *Reader) Duration(key string, fallback time.Duration) time.Duration {
	return parse(r, key, fallback, time.ParseDuration)
}

func parse[T any](r *Reader, key string, fallback T, f func(string) (T, error)) T {
	s, ok := r.lookup(key)
	if !ok || s == "" {
		return fallback
	}
	v, err := f(s)
	if err != nil {
		// The value is left out on purpose, it may be a secret in the wrong variable.
		r.errs = append(r.errs, fmt.Errorf("%s is not a valid %T", key, fallback))
		return fallback
	}
	return v
}

func (r *Reader) Err() error { return errors.Join(r.errs...) }
