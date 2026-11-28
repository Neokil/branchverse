package preview

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"time"
)

const (
	apiKeyPrefix = "bv_"
	apiKeyBytes  = 32

	maxFailedAttempts = 10
	attemptWindow     = time.Minute
)

// APIKey is the stored form of the key that may request refreshes. The key
// itself is not kept.
type APIKey struct {
	// Hash is the SHA-256 of the key in hexadecimal.
	Hash      string
	CreatedAt time.Time
}

// CreateAPIKey replaces the API key and returns the new one. It cannot be read
// again later.
func (s *Service) CreateAPIKey(ctx context.Context) (string, APIKey, error) {
	random := make([]byte, apiKeyBytes)
	// Read never fails; the program stops if the system has no randomness.
	_, _ = rand.Read(random)
	secret := apiKeyPrefix + base64.RawURLEncoding.EncodeToString(random)
	key := APIKey{Hash: hashKey(secret), CreatedAt: s.now().UTC().Truncate(time.Millisecond)}
	if err := s.repo.SaveAPIKey(ctx, key); err != nil {
		return "", APIKey{}, fmt.Errorf("save API key: %w", err)
	}
	return secret, key, nil
}

// APIKey describes the current key; it is nil if there is none.
func (s *Service) APIKey(ctx context.Context) (*APIKey, error) {
	key, err := s.repo.APIKey(ctx)
	if errors.Is(err, ErrNoAPIKey) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read API key: %w", err)
	}
	return &key, nil
}

// RevokeAPIKey removes the key.
func (s *Service) RevokeAPIKey(ctx context.Context) error {
	if err := s.repo.DeleteAPIKey(ctx); err != nil {
		return fmt.Errorf("delete API key: %w", err)
	}
	return nil
}

// Authorize checks a presented API key. After several wrong keys within a
// minute every attempt is refused until the minute has passed.
func (s *Service) Authorize(ctx context.Context, secret string) error {
	if secret == "" {
		return ErrUnauthorized
	}
	s.attempts.Lock()
	defer s.attempts.Unlock()
	now := s.now()
	s.failedAttempts = slices.DeleteFunc(s.failedAttempts, func(at time.Time) bool {
		return now.Sub(at) >= attemptWindow
	})
	if len(s.failedAttempts) >= maxFailedAttempts {
		return ErrTooManyAttempts
	}
	key, err := s.APIKey(ctx)
	if err != nil {
		return err
	}
	if key == nil || subtle.ConstantTimeCompare([]byte(hashKey(secret)), []byte(key.Hash)) != 1 {
		s.failedAttempts = append(s.failedAttempts, now)
		return ErrUnauthorized
	}
	return nil
}

func hashKey(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}
