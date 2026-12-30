//go:build integration

package integration

import (
	"context"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/db"
	"github.com/mormm/boxing/internal/store"
)

// setupNewsReadTest creates a fresh migrated database with two users and a
// NewsStore over it, returning the store plus both user ids.
func setupNewsReadTest(t *testing.T) (*store.NewsStore, int, int) {
	t.Helper()
	testDB, _ := db.FreshDatabaseWithMigrations(t, "news_reads", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	ctx := context.Background()

	insertUser := func(username, email string) int {
		t.Helper()
		var id int
		if err := testDB.QueryRowContext(ctx, `
			INSERT INTO users (username, email, hashed_password, created_at, updated_at)
			VALUES ($1, $2, $3, NOW(), NOW()) RETURNING id`,
			username, email, "hashed").Scan(&id); err != nil {
			t.Fatalf("create user %s: %v", username, err)
		}
		return id
	}

	user1 := insertUser("news_read_user1", "news_read1@example.com")
	user2 := insertUser("news_read_user2", "news_read2@example.com")
	return store.NewNewsStore(testDB), user1, user2
}

func TestNewsStore_MarkNewsRead_PerPlayerIndependent(t *testing.T) {
	ns, user1, user2 := setupNewsReadTest(t)
	ctx := context.Background()

	// Never-marked player: no row, false.
	_, found, err := ns.GetLastSeenNews(ctx, user1)
	if err != nil {
		t.Fatalf("GetLastSeenNews before mark: %v", err)
	}
	if found {
		t.Fatalf("expected no row for user1 before marking read")
	}

	seenAt := time.Now().UTC().Truncate(time.Millisecond)
	if err := ns.MarkNewsRead(ctx, user1, seenAt); err != nil {
		t.Fatalf("MarkNewsRead: %v", err)
	}

	got, found, err := ns.GetLastSeenNews(ctx, user1)
	if err != nil {
		t.Fatalf("GetLastSeenNews after mark: %v", err)
	}
	if !found || !got.Equal(seenAt) {
		t.Fatalf("expected seen=%v found=true, got seen=%v found=%v", seenAt, got, found)
	}

	// The second player is untouched — per-player independence (ticket AC).
	_, found2, err := ns.GetLastSeenNews(ctx, user2)
	if err != nil {
		t.Fatalf("GetLastSeenNews user2: %v", err)
	}
	if found2 {
		t.Fatalf("user2 must not see user1's read state")
	}
}

func TestNewsStore_MarkNewsRead_UpsertUpdates(t *testing.T) {
	ns, user1, _ := setupNewsReadTest(t)
	ctx := context.Background()

	first := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Millisecond)
	second := time.Now().UTC().Truncate(time.Millisecond)

	if err := ns.MarkNewsRead(ctx, user1, first); err != nil {
		t.Fatalf("first MarkNewsRead: %v", err)
	}
	if err := ns.MarkNewsRead(ctx, user1, second); err != nil {
		t.Fatalf("second MarkNewsRead (upsert): %v", err)
	}

	got, found, err := ns.GetLastSeenNews(ctx, user1)
	if err != nil {
		t.Fatalf("GetLastSeenNews after upsert: %v", err)
	}
	if !found || !got.Equal(second) {
		t.Fatalf("expected seen=%v (upserted), got seen=%v found=%v", second, got, found)
	}
}