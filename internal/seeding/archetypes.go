package seeding

import (
	"math"

	"github.com/mormm/boxing/internal/ai"
)

// FighterArchetype defines a fighting style with stat distribution templates.
type FighterArchetype struct {
	Name             string       // Human-readable name (e.g., "Brawler", "Technician")
	Description      string       // Detailed description of the fighting style
	StatDistribution StatTemplate // Relative weights for stats
}

// StatTemplate defines the min/max multipliers for each stat based on archetype.
type StatTemplate struct {
	StrengthRange [2]float64 // Min/max multiplier (e.g., [0.8, 1.2])
	DefenseRange  [2]float64
	AgilityRange  [2]float64
	HealthRange   [2]float64
	EnergyRange   [2]float64
}

// Archetypes defines all fighter archetypes available in the system.
var Archetypes = []FighterArchetype{
	{
		Name:        "Brawler",
		Description: "Power-focused fighter with devastating strength but lower agility. Relies on knockout power.",
		StatDistribution: StatTemplate{
			StrengthRange: [2]float64{0.9, 1.3},
			DefenseRange:  [2]float64{0.7, 0.95},
			AgilityRange:  [2]float64{0.6, 0.85},
			HealthRange:   [2]float64{0.85, 1.1},
			EnergyRange:   [2]float64{0.8, 1.0},
		},
	},
	{
		Name:        "Technician",
		Description: "Highly skilled boxer with excellent footwork and precision. Balanced fighter with agility focus.",
		StatDistribution: StatTemplate{
			StrengthRange: [2]float64{0.75, 0.95},
			DefenseRange:  [2]float64{0.85, 1.05},
			AgilityRange:  [2]float64{1.0, 1.3},
			HealthRange:   [2]float64{0.8, 1.0},
			EnergyRange:   [2]float64{0.9, 1.15},
		},
	},
	{
		Name:        "Tank",
		Description: "Defensive specialist with high durability and stamina. Hard to knock down but slow.",
		StatDistribution: StatTemplate{
			StrengthRange: [2]float64{0.8, 1.0},
			DefenseRange:  [2]float64{1.0, 1.35},
			AgilityRange:  [2]float64{0.6, 0.8},
			HealthRange:   [2]float64{1.1, 1.3},
			EnergyRange:   [2]float64{1.05, 1.25},
		},
	},
	{
		Name:        "Glass Cannon",
		Description: "Explosive fighter with incredible power and speed but poor defense. High risk, high reward.",
		StatDistribution: StatTemplate{
			StrengthRange: [2]float64{1.0, 1.35},
			DefenseRange:  [2]float64{0.5, 0.75},
			AgilityRange:  [2]float64{0.95, 1.25},
			HealthRange:   [2]float64{0.7, 0.85},
			EnergyRange:   [2]float64{0.7, 0.9},
		},
	},
	{
		Name:        "All-Rounder",
		Description: "Balanced fighter with no major weaknesses. Reliable across all stats.",
		StatDistribution: StatTemplate{
			StrengthRange: [2]float64{0.85, 1.05},
			DefenseRange:  [2]float64{0.85, 1.05},
			AgilityRange:  [2]float64{0.85, 1.05},
			HealthRange:   [2]float64{0.9, 1.1},
			EnergyRange:   [2]float64{0.9, 1.1},
		},
	},
	{
		Name:        "Counterpuncher",
		Description: "Patient fighter who waits for openings. Excellent defense and timing with moderate power.",
		StatDistribution: StatTemplate{
			StrengthRange: [2]float64{0.7, 0.9},
			DefenseRange:  [2]float64{0.95, 1.2},
			AgilityRange:  [2]float64{0.85, 1.1},
			HealthRange:   [2]float64{0.8, 1.0},
			EnergyRange:   [2]float64{0.95, 1.2},
		},
	},
	{
		Name:        "Speedster",
		Description: "Lightning-fast fighter who overwhelms opponents with speed and combinations.",
		StatDistribution: StatTemplate{
			StrengthRange: [2]float64{0.65, 0.85},
			DefenseRange:  [2]float64{0.75, 0.95},
			AgilityRange:  [2]float64{1.1, 1.35},
			HealthRange:   [2]float64{0.75, 0.9},
			EnergyRange:   [2]float64{0.85, 1.05},
		},
	},
	{
		Name:        "Warrior",
		Description: "Balanced fighter with above-average strength and health. Fights with heart and determination.",
		StatDistribution: StatTemplate{
			StrengthRange: [2]float64{0.9, 1.15},
			DefenseRange:  [2]float64{0.85, 1.05},
			AgilityRange:  [2]float64{0.75, 0.95},
			HealthRange:   [2]float64{1.0, 1.2},
			EnergyRange:   [2]float64{0.9, 1.1},
		},
	},
	{
		Name:        "Defensive Specialist",
		Description: "Master of defense and movement. Tiring opponents while looking for openings.",
		StatDistribution: StatTemplate{
			StrengthRange: [2]float64{0.6, 0.8},
			DefenseRange:  [2]float64{1.1, 1.35},
			AgilityRange:  [2]float64{0.95, 1.15},
			HealthRange:   [2]float64{0.85, 1.0},
			EnergyRange:   [2]float64{1.0, 1.2},
		},
	},
	{
		Name:        "Pressure Fighter",
		Description: "Constant forward pressure with strong chin and good power. Relentless aggressor.",
		StatDistribution: StatTemplate{
			StrengthRange: [2]float64{0.85, 1.1},
			DefenseRange:  [2]float64{0.85, 1.05},
			AgilityRange:  [2]float64{0.7, 0.9},
			HealthRange:   [2]float64{0.95, 1.15},
			EnergyRange:   [2]float64{1.0, 1.2},
		},
	},
}

// GetArchetypeByName returns an archetype by its name.
func GetArchetypeByName(name string) *FighterArchetype {
	for i := range Archetypes {
		if Archetypes[i].Name == name {
			return &Archetypes[i]
		}
	}
	return nil
}

// archetypeWeights is the weighted distribution for the 10 archetypes,
// parallel to Archetypes by index.
var archetypeWeights = []float64{0.15, 0.15, 0.10, 0.05, 0.20, 0.10, 0.08, 0.10, 0.05, 0.02}

// pickArchetype maps a draw r in [0,1) to an archetype using the weighted
// table. Pure in r: the same r always returns the same archetype.
func pickArchetype(r float64) FighterArchetype {
	cumulative := 0.0
	for i, w := range archetypeWeights {
		cumulative += w
		if r < cumulative {
			return Archetypes[i]
		}
	}
	return Archetypes[4] // All-Rounder fallback (unchanged from today)
}

// RandomArchetype returns a random archetype with the weighted distribution.
func RandomArchetype(rng *ai.Rng) FighterArchetype { return pickArchetype(rng.Float64()) }

// ValidArchetype reports whether name is in the closed archetype vocabulary.
func ValidArchetype(name string) bool { return GetArchetypeByName(name) != nil }

// CalculateStat calculates a stat value based on level, archetype, and base ranges.
// Level 1 boxers start at 20-40 range, max level (50) capped at 80-95.
func CalculateStat(level int, templateRange [2]float64, baseMin float64, baseMax float64, rng *ai.Rng) float64 {
	if level < 1 {
		level = 1
	}

	// Determine the stat range based on level
	// Level progression: linear scaling from L1 to L50
	levelProgress := math.Max(0, math.Min(float64(level-1), 49)) / 49.0 // 0.0 at L1, 1.0 at L50

	// Base stat range for this level
	levelMin := baseMin + (baseMax-baseMin)*levelProgress
	levelMax := baseMin*1.3 + (baseMax*1.3-baseMin*1.3)*levelProgress // Allow some variance

	// Apply archetype multiplier
	multiplierRange := templateRange[1] - templateRange[0]
	multiplier := templateRange[0] + rng.Float64()*multiplierRange

	// Calculate final stat within the level range, modified by archetype
	statMin := levelMin * 0.85 // Allow slight deviation below expected min
	statMax := levelMax * 1.15 // Allow slight deviation above expected max

	// Add variance for more natural feel
	varianceRange := statMax - statMin
	baseStat := statMin + rng.Float64()*varianceRange

	// Apply archetype bonus/penalty
	finalStat := baseStat * multiplier

	// Clamp to reasonable bounds (5-98 range, never 100 for AI)
	if finalStat < 5 {
		finalStat = 5 + rng.Float64()*3 // Minimum viable stat
	}
	if finalStat > 98 {
		finalStat = 95 + rng.Float64()*3 // Maximum AI stat (never perfect 100)
	}

	return roundToOneDecimal(finalStat)
}

// CalculateHealth calculates health based on level and archetype.
func CalculateHealth(level int, templateRange [2]float64, rng *ai.Rng) float64 {
	// Health scales with level: L1 base = 50, L50 base = ~300
	// With multiplier range [0.9, 1.1]: L1 ≈ 45-55, L50 ≈ 270-330
	baseHealth := 50.0 + float64(level)*4.5

	multiplierRange := templateRange[1] - templateRange[0]
	multiplier := templateRange[0] + rng.Float64()*multiplierRange

	health := baseHealth * multiplier

	// Clamp health (30-260 reasonable range)
	if health < 30 {
		health = 30 + rng.Float64()*10
	}
	if health > 260 {
		health = 250 + rng.Float64()*10
	}

	return roundToOneDecimal(health)
}

// CalculateEnergy calculates energy/stamina based on level and archetype.
func CalculateEnergy(level int, templateRange [2]float64, rng *ai.Rng) float64 {
	// Energy scales with level - endurance increases
	baseEnergy := 40.0 + float64(level)*1.2 // L1=41, L50=100 base
	maxEnergy := baseEnergy * 1.3

	multiplierRange := templateRange[1] - templateRange[0]
	multiplier := templateRange[0] + rng.Float64()*multiplierRange

	energy := baseEnergy + rng.Float64()*(maxEnergy-baseEnergy)
	energy = energy * multiplier

	// Clamp energy (25-150 reasonable range)
	if energy < 25 {
		energy = 25 + rng.Float64()*8
	}
	if energy > 150 {
		energy = 140 + rng.Float64()*10
	}

	return roundToOneDecimal(energy)
}

// roundToOneDecimal rounds a float to one decimal place.
func roundToOneDecimal(val float64) float64 {
	return math.Round(val*10) / 10
}
