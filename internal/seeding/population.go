package seeding

import (
	"fmt"

	"github.com/mormm/boxing/internal/ai"
	"github.com/mormm/boxing/internal/model"
)

// PopulationGenerator orchestrates the generation of AI boxer populations.
type PopulationGenerator struct {
	nameGenerator  *NameGenerator
	totalGenerated int
}

// NewPopulationGenerator creates a new PopulationGenerator.
func NewPopulationGenerator() *PopulationGenerator {
	return &PopulationGenerator{
		nameGenerator:  NewNameGenerator(),
		totalGenerated: 0,
	}
}

// AIBoxer represents a complete AI boxer with all generated data.
type AIBoxer struct {
	Name      BoxerName
	Archetype FighterArchetype
	Stats     BoxerStats
	Career    CareerRecord
	Level     int
	PositionX float64
	PositionY float64
	UserID    int // The system/AI user ID this boxer belongs to
}

// GenerateAIBoxer creates a single AI boxer with all attributes.
func (g *PopulationGenerator) GenerateAIBoxer(userID int, worldSeed int64, index int) AIBoxer {
	// Per-boxer RNG: every core draw below is a pure function of (worldSeed, index),
	// so boxer i never depends on boxer i-1 and no shared RNG state exists.
	rng := ai.NewRng(populationSeed(worldSeed, index))

	// Determine gender (mostly male for traditional boxing feel, but include females)
	var gender string
	if rng.Float64() < 0.15 { // 15% female boxers
		gender = "female"
	} else {
		gender = "male"
	}

	// Generate name with nickname (70% include nickname)
	name := g.nameGenerator.GenerateBoxerName(gender, true, rng)

	// Select archetype
	archetype := RandomArchetype(rng)

	// Generate level (pyramid distribution)
	level := GenerateRandomLevel(rng)

	// Generate stats based on level and archetype
	stats := GenerateBoxerStats(level, archetype, rng)

	// Generate career record
	career := GenerateCareerRecord(level, archetype, stats, rng)

	// Generate map position
	posX, posY := GenerateMapPosition(rng)

	g.totalGenerated++

	return AIBoxer{
		Name:      name,
		Archetype: archetype,
		Stats:     stats,
		Career:    career,
		Level:     level,
		PositionX: posX,
		PositionY: posY,
		UserID:    userID,
	}
}

// GenerateAIPopulation creates a batch of AI boxers.
func (g *PopulationGenerator) GenerateAIPopulation(count int, userID int, worldSeed int64) []AIBoxer {
	boxers := make([]AIBoxer, count)
	for i := range boxers {
		boxers[i] = g.GenerateAIBoxer(userID, worldSeed, i)
	}
	return boxers
}

// ToBoxerCreate converts an AIBoxer to the model.BoxerCreate format.
func (b AIBoxer) ToBoxerCreate() *model.BoxerCreate {
	nickname := b.Name.Nickname

	return &model.BoxerCreate{
		Name:      b.Name.FullName,
		Nickname:  nickname,
		PositionX: b.PositionX,
		PositionY: b.PositionY,
		Strength:  b.Stats.Strength,
		Defense:   b.Stats.Defense,
		Agility:   b.Stats.Agility,
	}
}

// PrintSummary prints a human-readable summary of an AI boxer.
func (b AIBoxer) PrintSummary() {
	fmt.Printf("  %-35s (%s)\n", b.Name.DisplayName, b.Archetype.Name)
	fmt.Printf("    Level: %d\n", b.Level)
	fmt.Printf("    Stats: STR %.1f | DEF %.1f | AGI %.1f | HP %.0f | EN %.0f\n",
		b.Stats.Strength, b.Stats.Defense, b.Stats.Agility, b.Stats.Health, b.Stats.Energy)
	fmt.Printf("    Record: %dW-%dL-%dD (%d KO)\n", b.Career.Wins, b.Career.Losses, b.Career.Draws, b.Career.KOs)
	fmt.Printf("    Position: (%.1f, %.1f)\n", b.PositionX, b.PositionY)
}

// GenerateBoxersForSeeding generates the complete set of boxer creation requests.
// This is the main entry point for the seeding system.
func GenerateBoxersForSeeding(count int, userID int, worldSeed int64) ([]*model.BoxerCreate, error) {
	generator := NewPopulationGenerator()
	boxers := generator.GenerateAIPopulation(count, userID, worldSeed)

	creationRequests := make([]*model.BoxerCreate, count)
	for i, boxer := range boxers {
		creationRequests[i] = boxer.ToBoxerCreate()
	}

	return creationRequests, nil
}
