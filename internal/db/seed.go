package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"math/rand"
	"strings"
	"time"

	"github.com/mormm/boxing/internal/auth"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/seeding"
)

// SeedDatabase populates the database with sample data. It seeds with the
// default world seed; use SeedDatabaseWithSeed to seed explicitly.
func SeedDatabase(db *sql.DB, mode string, count int) error {
	return SeedDatabaseWithSeed(db, mode, count, seeding.DefaultWorldSeed)
}

// SeedDatabaseWithSeed populates the database, threading worldSeed into the
// AI-population path so personas are reproducible (MAT-180).
func SeedDatabaseWithSeed(db *sql.DB, mode string, count int, worldSeed int64) error {
	fmt.Println("Seeding database with sample data (mode:", mode+")...")

	authService := auth.NewAuthService(nil) // nil config is fine - we just need password hashing functionality

	switch mode {
	case "reference":
		return seedReferenceData(db, authService)
	case "development", "dev":
		return seedDevelopmentData(db, authService)
	case "population":
		return seedAIPopulationWithCount(db, authService, count, worldSeed)
	default:
		fmt.Println("Unknown mode:", mode+", using 'reference' as default")
		return seedReferenceData(db, authService)
	}
}

// createAdminUser creates or retrieves the admin user for championship boxers.
func createAdminUser(db *sql.DB, authService *auth.AuthService) (*model.User, error) {
	adminUser, _ := GetUserByUsername(db, "admin")
	if adminUser != nil {
		fmt.Printf("  Admin user already exists (ID: %d)\n", adminUser.ID)
		return adminUser, nil
	}

	passwordHash, err := authService.HashPassword("BoxingSim123!")
	if err != nil {
		return nil, fmt.Errorf("failed to hash password: %w", err)
	}

	err = CreateUser(db, &model.UserCreate{
		Username:       "admin",
		Email:          "admin@boxingsim.local",
		HashedPassword: passwordHash,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create admin user: %w", err)
	}

	adminUser, _ = GetUserByUsername(db, "admin")
	fmt.Printf("  Created admin user with ID: %d\n", adminUser.ID)
	return adminUser, nil
}

type championBoxer struct {
	name     string
	nickname string
	strength float64
	defense  float64
	agility  float64
}

// seedReferenceData creates championship boxer references.
func seedReferenceData(db *sql.DB, authService *auth.AuthService) error {
	fmt.Println("Seeding with championship boxer references...")

	adminUser, err := createAdminUser(db, authService)
	if err != nil {
		return fmt.Errorf("failed to create admin user: %w", err)
	}

	champions := []championBoxer{
		{"Mike Tyson", "Iron Mike", 85.0, 72.0, 91.0},
		{"Floyd Mayweather Jr.", "Money", 78.0, 95.0, 82.0},
		{"Muhammad Ali", "The Greatest", 83.0, 68.0, 94.0},
		{"Manny Pacquiao", "PacMan", 79.0, 71.0, 88.0},
		{"Sugar Ray Leonard", "High on Action", 75.0, 76.0, 93.0},
		{"Roberto Duran", "Hands of Stone", 74.0, 82.0, 81.0},
		{"Thomas Hearns", "The Hitman", 77.0, 58.0, 86.0},
		{"Marvelous Marvin Hagler", "Marvelous", 89.0, 73.0, 72.0},
		{"Oscar De La Hoya", "The Golden Boy", 71.0, 65.0, 84.0},
		{"George Foreman", "Big George", 96.0, 70.0, 45.0},
		{"Joe Frazier", "Smiling Joe", 82.0, 75.0, 73.0},
	}

	for _, champ := range champions {
		existingBoxers, _ := ListBoxerByName(db, champ.name)
		if len(existingBoxers) > 0 {
			fmt.Printf("  Skipping %s (already exists)\n", champ.name)
			continue
		}

		nicknameStr := champ.nickname
		boxer := &model.BoxerCreate{
			Name:      champ.name,
			Nickname:  &nicknameStr,
			PositionX: rand.Float64()*80 + 10,
			PositionY: rand.Float64()*53.33 + 10,
			Strength:  champ.strength,
			Defense:   champ.defense,
			Agility:   champ.agility,
		}

		createdBoxer, err := CreateBoxerForUser(db, adminUser.ID, boxer)
		if err != nil {
			log.Printf("Warning: Failed to create champion %s: %v", champ.name, err)
			continue
		}

		nicknameDisplay := "N/A"
		if createdBoxer.Nickname != nil && *createdBoxer.Nickname != "" {
			nicknameDisplay = *createdBoxer.Nickname
		}
		fmt.Printf("  Created championship boxer: %s (%s)\n", createdBoxer.Name, nicknameDisplay)
	}

	fmt.Println("Reference seeding completed!")
	return nil
}

type sampleUser struct {
	username   string
	email      string
	password   string
	boxerCount int
}

// seedDevelopmentData creates users with their personal boxers and training history.
func seedDevelopmentData(db *sql.DB, authService *auth.AuthService) error {
	seedErr := seedReferenceData(db, authService)
	if seedErr != nil && !strings.Contains(seedErr.Error(), "already exists") {
		log.Printf("Warning during reference seeding: %v", seedErr)
	}

	fmt.Println("\nCreating sample user accounts...")

	sampleUsers := []sampleUser{
		{"johndoe", "john.doe@example.com", "password123", 5},
		{"janedoe", "jane.doe@example.com", "securepass42", 3},
		{"boxerfan99", "fan@boxingsim.local", "fighting!champion", 7},
	}

	for _, su := range sampleUsers {
		err := createCompleteUserData(db, authService, &su)
		if err != nil {
			log.Printf("Warning: Failed to create user %s data: %v\n", su.username, err)
		} else {
			fmt.Println("  Created user:", su.username+" (password: "+su.password+")")
		}
	}

	return seedErr
}

// boxerTemplate defines a template for generating sample boxers.
type boxerTemplate struct {
	name     string
	nickname string
}

// createSampleBoxersForUser creates sample personal/fighter-style custom boxers.
func createSampleBoxersForUser(db *sql.DB, userID int, existingNames *map[string]bool, count int) error {
	templates := []boxerTemplate{
		{"Thunder Punch", "The Storm"},
		{"Iron Fist Fighter", ""},
		{"Storm Breaker", ""},
		{"Blaze Warrior", ""},
		{"Shadow Strike", ""},
		{"Lightning Bolt", "Quick Draw"},
		{"Steel Uppercut", ""},
		{"Night Hawk", ""},
		{"Golden Gloves", ""},
		{"Crimson Tide", ""},
	}

	var createdCount int
	for _, t := range templates {
		if createdCount >= count {
			break
		}

		name := fmt.Sprintf("%s %d", t.name, rand.Intn(100)+2000) // Add random suffix for uniqueness.

		nicknamePtr := (*string)(nil)
		if t.nickname != "" {
			nicknamePtr = &t.nickname
		}

		boxerCreate := &model.BoxerCreate{
			Name:      name,
			Nickname:  nicknamePtr,
			PositionX: rand.Float64()*80 + 10,
			PositionY: rand.Float64()*53.33 + 10,
			Strength:  rand.Float64()*50 + 25,
			Defense:   rand.Float64()*50 + 25,
			Agility:   rand.Float64()*50 + 25,
		}

		createdBoxer, err := CreateBoxerForUser(db, userID, boxerCreate)
		if err != nil {
			log.Printf("Warning: Failed to create boxer %s for user %d: %v", name, userID, err)
			continue
		}

		nicknameDisplay := "N/A"
		if createdBoxer.Nickname != nil && *createdBoxer.Nickname != "" {
			nicknameDisplay = *createdBoxer.Nickname
		}
		fmt.Printf("    - Created boxer: %s (%s)\n", createdBoxer.Name, nicknameDisplay)

		(*existingNames)[name] = true
		createdCount++
	}

	return nil
}

// createCompleteUserData creates a complete user profile with boxers and training.
func createCompleteUserData(db *sql.DB, authService *auth.AuthService, userData *sampleUser) error {
	existingUser, _ := GetUserByUsername(db, userData.username)

	if existingUser != nil {
		fmt.Printf("  User %s already exists (ID: %d)\n", userData.username, existingUser.ID)
		return updateExistingUserData(db, authService, userData, existingUser)
	}

	passwordHash, err := authService.HashPassword(userData.password)
	if err != nil {
		return fmt.Errorf("failed to hash password: %w", err)
	}

	err = CreateUser(db, &model.UserCreate{
		Username:       userData.username,
		Email:          userData.email,
		HashedPassword: passwordHash,
	})
	if err != nil {
		return fmt.Errorf("failed to create user %s: %w", userData.username, err)
	}

	// Get the newly created user ID
	newUser, _ := GetUserByUsername(db, userData.username)
	userID := newUser.ID

	existingNames := make(map[string]bool)
	err = createSampleBoxersForUser(db, userID, &existingNames, userData.boxerCount)
	if err != nil {
		return fmt.Errorf("failed to create boxers: %w", err)
	}

	boxers, _ := ListBoxersByUserID(db, userID)
	fmt.Printf("  Created user %s with %d boxers (password: %s)\n", userData.username, len(boxers), userData.password)
	return nil
}

// updateExistingUserData updates an existing user's data.
func updateExistingUserData(db *sql.DB, authService *auth.AuthService, userData *sampleUser,
	existingUser *model.User,
) error {
	boxers, err := ListBoxersByUserID(db, existingUser.ID)
	if err != nil {
		return fmt.Errorf("failed to list boxers: %w", err)
	}

	if len(boxers) >= userData.boxerCount {
		fmt.Printf("  User %s already has sufficient data (%d boxers)\n", userData.username, len(boxers))
		return nil
	}

	existingNames := make(map[string]bool)
	for _, b := range boxers {
		existingNames[b.Name] = true
	}

	newCount := userData.boxerCount - len(boxers)
	err = createSampleBoxersForUser(db, existingUser.ID, &existingNames, newCount)
	if err != nil {
		return fmt.Errorf("failed to add boxers: %w", err)
	}

	allBoxers, _ := ListBoxersByUserID(db, existingUser.ID)
	fmt.Printf("  Updated user %s to have %d boxers\n", userData.username, len(allBoxers))
	return nil
}

// seedAIPopulationWithCount generates AI-controlled boxers for the population.
func seedAIPopulationWithCount(db *sql.DB, authService *auth.AuthService, count int, worldSeed int64) error {
	fmt.Println("Seeding with AI boxer population...")

	// Create or retrieve admin user to own the AI boxers
	adminUser, err := createAdminUser(db, authService)
	if err != nil {
		return fmt.Errorf("failed to create admin user: %w", err)
	}

	// Use provided count or default
	if count <= 0 {
		count = 100
	}
	fmt.Printf("Generating %d AI boxers...\n", count)

	// Use the population generator (MAT-180): same boxer data and RNG stream
	// as before, but AIBoxer keeps level/career accessible (MAT-185) and the
	// loop builds the BoxerCreate per boxer via ToBoxerCreate.
	aiBoxers := seeding.NewPopulationGenerator().GenerateAIPopulation(count, adminUser.ID, worldSeed)

	// Create each boxer in the database
	successCount := 0
	failCount := 0
	var createdBoxers []model.Boxer // MAT-184: created this run; the goal-seeding second pass needs their stats

	ctx := context.Background()

	// Age records anchor to the world clock (MAT-182): fetch the current game
	// time once before the loop. Best-effort — a missing/unreadable clock
	// falls back to the wall clock with a warning instead of failing the seed.
	asOf := time.Now()
	if gt, gtErr := (&model.WorldClockModel{}).GetCurrentGameTime(ctx, db); gtErr == nil && !gt.IsZero() {
		asOf = gt
	} else if gtErr != nil {
		log.Printf("Warning: game time unavailable, using wall clock for age_as_of: %v", gtErr)
	}

	for _, aiBoxer := range aiBoxers {
		boxerCreate := aiBoxer.ToBoxerCreate()

		// Check if boxer already exists by name (idempotent seeding)
		existingBoxers, _ := ListBoxerByName(db, boxerCreate.Name)
		if len(existingBoxers) > 0 {
			fmt.Printf("  Skipping %s (already exists)\n", boxerCreate.Name)
			continue
		}

		createdBoxer, err := CreateBoxerForUser(db, adminUser.ID, boxerCreate)
		if err != nil {
			log.Printf("Warning: Failed to create AI boxer %s: %v", boxerCreate.Name, err)
			failCount++
			continue
		}

		// Record this AI boxer's stable, reproducible persona (MAT-180). Best-effort:
		// a failure must not abort the seed (warn + continue, as above). Written with a
		// raw *sql.DB statement because internal/db cannot import internal/store
		// (import cycle) — see Global Constraints.
		persona := seeding.GeneratePersona(worldSeed, createdBoxer.ID)
		if err := upsertPersonaRow(db, ctx, &persona); err != nil {
			log.Printf("Warning: failed to write persona for AI boxer %s: %v", boxerCreate.Name, err)
		}

		// Record this AI boxer's seeded age + its world-clock anchor (MAT-182).
		// Best-effort, same warn-and-continue semantics as the persona write.
		age := seeding.GenerateAge(worldSeed, createdBoxer.ID, createdBoxer.Level,
			createdBoxer.Wins+createdBoxer.Losses+createdBoxer.Draws)
		if err := setBoxerAge(db, ctx, createdBoxer.ID, age, asOf); err != nil {
			log.Printf("Warning: failed to set age for AI boxer %s: %v", boxerCreate.Name, err)
		}

		successCount++
		createdBoxers = append(createdBoxers, *createdBoxer)

		// Print boxer details
		nicknameDisplay := "N/A"
		if createdBoxer.Nickname != nil && *createdBoxer.Nickname != "" {
			nicknameDisplay = *createdBoxer.Nickname
		}
		fmt.Printf("  Created: %s (%s) - L%d [STR:%.1f DEF:%.1f AGI:%.1f]\n",
			createdBoxer.Name, nicknameDisplay, createdBoxer.Level,
			createdBoxer.Strength, createdBoxer.Defense, createdBoxer.Agility)
	}

	// MAT-184: seed each boxer created this run with a deterministic initial
	// goal set. The rival pool is the created AI population minus the boxer
	// itself (GenerateInitialGoals' Select guards self again). Best-effort,
	// same warn-and-continue semantics as the persona/age writes above.
	for i := range createdBoxers {
		boxerID := createdBoxers[i].ID
		pool := make([]int, 0, len(createdBoxers))
		for j := range createdBoxers {
			if createdBoxers[j].ID != boxerID {
				pool = append(pool, createdBoxers[j].ID)
			}
		}
		persona := seeding.GeneratePersona(worldSeed, boxerID)
		initialGoals := seeding.GenerateInitialGoals(worldSeed, boxerID, persona, createdBoxers[i], pool)
		if err := insertGoalsRows(db, ctx, boxerID, initialGoals, asOf); err != nil {
			log.Printf("Warning: failed to seed goals for AI boxer %d: %v", boxerID, err)
		}
	}

	fmt.Printf("\nAI Population Seeding Complete!\n")
	fmt.Printf("  Successfully created: %d boxers\n", successCount)
	if failCount > 0 {
		fmt.Printf("  Failed: %d boxers\n", failCount)
	}

	return nil
}

// upsertPersonaRow writes or refreshes one AI boxer's persona row (MAT-180).
// Raw SQL here because internal/db cannot import internal/store (that would be a
// store->db->store import cycle). Mirrors store.PersonaStore.UpsertTx — keep the
// two statements in sync if the personas schema changes.
func upsertPersonaRow(db *sql.DB, ctx context.Context, p *model.Persona) error {
	_, err := db.ExecContext(ctx, `
		INSERT INTO personas (boxer_id, archetype, aggression, discipline, ambition, caution, potential, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, now())
		ON CONFLICT (boxer_id) DO UPDATE SET
			archetype  = EXCLUDED.archetype,
			aggression = EXCLUDED.aggression,
			discipline = EXCLUDED.discipline,
			ambition   = EXCLUDED.ambition,
			caution    = EXCLUDED.caution,
			potential  = EXCLUDED.potential,
			updated_at = now()`,
		p.BoxerID, p.Archetype, p.Aggression, p.Discipline, p.Ambition, p.Caution, p.Potential)
	return err
}

// setBoxerAge writes one AI boxer's seeded age and its world-clock anchor
// (MAT-182). Raw SQL here for the same import-cycle reason as upsertPersonaRow.
func setBoxerAge(db *sql.DB, ctx context.Context, boxerID int, age int, asOf time.Time) error {
	_, err := db.ExecContext(ctx, `
		UPDATE boxers SET age = $1, age_as_of = $2, updated_at = now() WHERE id = $3`,
		age, asOf, boxerID)
	return err
}

// insertGoalsRows writes one AI boxer's seeded initial goal set (MAT-184).
// Raw SQL here because internal/db cannot import internal/store (that would
// be a store->db->store import cycle) — see upsertPersonaRow. Mirrors
// store.GoalStore.Insert; keep in sync if the goals schema changes.
// asOf is the current GAME time (world clock): goal timestamps are game time
// because the max-age and API freshness windows are measured in game time —
// see the GoalStore doc.
func insertGoalsRows(db *sql.DB, ctx context.Context, boxerID int, gs []model.Goal, asOf time.Time) error {
	for _, g := range gs {
		params, err := json.Marshal(g.Params)
		if err != nil {
			return fmt.Errorf("marshal params for %s goal of boxer %d: %w", g.Type, boxerID, err)
		}
		if _, err := db.ExecContext(ctx, `
			INSERT INTO goals (boxer_id, type, params, priority, status, created_at, updated_at)
			VALUES ($1, $2, $3, $4, 'active', $5, $5)`,
			boxerID, g.Type, params, g.Priority, asOf); err != nil {
			return err
		}
	}
	return nil
}
