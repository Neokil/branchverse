package preview_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Neokil/branchverse/internal/preview"
)

func TestAPIKey(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	if key, err := f.service.APIKey(ctx); err != nil || key != nil {
		t.Fatalf("APIKey = %v, %v", key, err)
	}
	if err := f.service.Authorize(ctx, "anything"); !errors.Is(err, preview.ErrUnauthorized) {
		t.Errorf("Authorize without a key = %v", err)
	}

	first, created, err := f.service.CreateAPIKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(first, "bv_") || len(first) < 40 || strings.Contains(created.Hash, first) {
		t.Errorf("key = %q, stored %+v", first, created)
	}
	stored, err := f.service.APIKey(ctx)
	if err != nil || stored == nil || *stored != created {
		t.Errorf("APIKey = %v, %v; want %+v", stored, err, created)
	}
	if err := f.service.Authorize(ctx, first); err != nil {
		t.Errorf("Authorize = %v", err)
	}
	for _, wrong := range []string{"", first + "x", created.Hash} {
		if err := f.service.Authorize(ctx, wrong); !errors.Is(err, preview.ErrUnauthorized) {
			t.Errorf("Authorize(%q) = %v", wrong, err)
		}
	}

	second, _, err := f.service.CreateAPIKey(ctx)
	if err != nil || second == first {
		t.Fatalf("second key = %q, %v", second, err)
	}
	if err := f.service.Authorize(ctx, first); !errors.Is(err, preview.ErrUnauthorized) {
		t.Errorf("the replaced key still works: %v", err)
	}
	if err := f.service.Authorize(ctx, second); err != nil {
		t.Errorf("Authorize = %v", err)
	}
	if err := f.service.RevokeAPIKey(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.service.Authorize(ctx, second); !errors.Is(err, preview.ErrUnauthorized) {
		t.Errorf("the revoked key still works: %v", err)
	}
}

func TestWrongAPIKeysAreLimited(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	f.service.SetClock(func() time.Time { return now })
	key, _, err := f.service.CreateAPIKey(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// Missing keys are not guesses and do not count.
	for range 20 {
		if err := f.service.Authorize(ctx, ""); !errors.Is(err, preview.ErrUnauthorized) {
			t.Fatalf("Authorize = %v", err)
		}
	}
	for range 10 {
		if err := f.service.Authorize(ctx, "wrong"); !errors.Is(err, preview.ErrUnauthorized) {
			t.Fatalf("Authorize = %v", err)
		}
	}
	for _, attempt := range []string{"wrong", key} {
		if err := f.service.Authorize(ctx, attempt); !errors.Is(err, preview.ErrTooManyAttempts) {
			t.Errorf("Authorize after ten failures = %v", err)
		}
	}
	now = now.Add(time.Minute)
	if err := f.service.Authorize(ctx, key); err != nil {
		t.Errorf("Authorize a minute later = %v", err)
	}
}
