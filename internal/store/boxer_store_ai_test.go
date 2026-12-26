package store

import (
	"context"
	"database/sql"
	"testing"

	"github.com/mormm/boxing/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestUser(t *testing.T, ctx context.Context, testDB *sql.DB) int {
	t.Helper()
	query := `INSERT INTO users (username, email, hashed_password, created_at, updated_at)
		VALUES ($1, $2, $3, NOW(), NOW()) RETURNING id`
	var userID int
	err := testDB.QueryRowContext(ctx, query, "listai_user", "listai@example.com", "hashed").Scan(&userID)
	require.NoError(t, err)
	return userID
}

func createAIBoxer(t *testing.T, ctx context.Context, bs *BoxerStore, ps *PersonaStore, userID int, name string, level int, archetype string) *model.Boxer {
	t.Helper()
	boxer := &model.Boxer{
		UserID:   userID,
		Name:     name,
		Energy:   100.0,
		Health:   100.0,
		Strength: 70.0,
		Defense:  60.0,
		Agility:  80.0,
		Level:    level,
	}
	require.NoError(t, bs.Create(ctx, boxer))
	require.NoError(t, ps.Upsert(ctx, &model.Persona{
		BoxerID:    boxer.ID,
		Archetype:  archetype,
		Aggression: 0.7,
		Discipline: 0.6,
		Ambition:   0.8,
		Caution:    0.4,
		Potential:  85.0,
	}))
	return boxer
}

func TestBoxerStore_ListAI_FiltersByPersona(t *testing.T) {
	testDB := setupTestDB(t)
	ctx := context.Background()
	bs := NewBoxerStore(testDB)
	ps := NewPersonaStore(testDB)
	userID := newTestUser(t, ctx, testDB)

	// Player boxer: no persona row.
	player := &model.Boxer{UserID: userID, Name: "Player", Energy: 100.0, Health: 100.0, Strength: 70.0, Defense: 60.0, Agility: 80.0, Level: 10}
	require.NoError(t, bs.Create(ctx, player))

	ai := createAIBoxer(t, ctx, bs, ps, userID, "AI One", 3, "brawler")

	got, err := bs.ListAI(ctx, "")
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, ai.ID, got[0].ID)
}

func TestBoxerStore_ListAI_ArchetypeFilter(t *testing.T) {
	testDB := setupTestDB(t)
	ctx := context.Background()
	bs := NewBoxerStore(testDB)
	ps := NewPersonaStore(testDB)
	userID := newTestUser(t, ctx, testDB)

	brawler := createAIBoxer(t, ctx, bs, ps, userID, "Brawny", 5, "brawler")
	createAIBoxer(t, ctx, bs, ps, userID, "Smarty", 5, "strategist")

	got, err := bs.ListAI(ctx, "brawler")
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, brawler.ID, got[0].ID)

	// Unknown archetype returns an empty list, not an error.
	none, err := bs.ListAI(ctx, "ghost")
	require.NoError(t, err)
	assert.Empty(t, none)
}

func TestBoxerStore_ListAI_Ordering(t *testing.T) {
	testDB := setupTestDB(t)
	ctx := context.Background()
	bs := NewBoxerStore(testDB)
	ps := NewPersonaStore(testDB)
	userID := newTestUser(t, ctx, testDB)

	// Levels: Mid=9, Zeta=5, Alpha=5. Expected order: Mid, Alpha, Zeta.
	mid := createAIBoxer(t, ctx, bs, ps, userID, "Mid", 9, "brawler")
	zeta := createAIBoxer(t, ctx, bs, ps, userID, "Zeta", 5, "brawler")
	alpha := createAIBoxer(t, ctx, bs, ps, userID, "Alpha", 5, "brawler")

	got, err := bs.ListAI(ctx, "")
	require.NoError(t, err)
	require.Len(t, got, 3)
	assert.Equal(t, mid.ID, got[0].ID)
	assert.Equal(t, alpha.ID, got[1].ID)
	assert.Equal(t, zeta.ID, got[2].ID)
}

func TestBoxerStore_GetNames(t *testing.T) {
	testDB := setupTestDB(t)
	ctx := context.Background()
	bs := NewBoxerStore(testDB)
	ps := NewPersonaStore(testDB)
	userID := newTestUser(t, ctx, testDB)

	one := createAIBoxer(t, ctx, bs, ps, userID, "Boxer One", 5, "brawler")
	two := createAIBoxer(t, ctx, bs, ps, userID, "Boxer Two", 5, "strategist")

	names, err := bs.GetNames(ctx, []int{one.ID, 999999, two.ID})
	require.NoError(t, err)
	assert.Len(t, names, 2)
	assert.Equal(t, "Boxer One", names[one.ID])
	assert.Equal(t, "Boxer Two", names[two.ID])
	_, hasUnknown := names[999999]
	assert.False(t, hasUnknown)
}

func TestBoxerStore_GetNames_NilIDs(t *testing.T) {
	testDB := setupTestDB(t)
	bs := NewBoxerStore(testDB)

	names, err := bs.GetNames(context.Background(), nil)
	require.NoError(t, err)
	assert.Empty(t, names)
}
