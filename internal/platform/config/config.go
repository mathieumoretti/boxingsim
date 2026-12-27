package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
)

// Config represents the complete application configuration.
type Config struct {
	Database     DatabaseConfig     `mapstructure:"database"`
	Redis        RedisConfig        `mapstructure:"redis"`
	JWT          JWTConfig          `mapstructure:"jwt"`
	Server       ServerConfig       `mapstructure:"server"`
	Logging      LoggingConfig      `mapstructure:"logging"`
	Worker       WorkerConfig       `mapstructure:"worker"`
	Fight        FightConfig        `mapstructure:"fight"`
	Events       EventsConfig       `mapstructure:"events"`
	Development  DevelopmentConfig  `mapstructure:"development"`
	Goals        GoalsConfig        `mapstructure:"goals"`
	Condition    ConditionConfig    `mapstructure:"condition"`
	AIScheduling AISchedulingConfig `mapstructure:"ai_scheduling"`
	WorldEvents  WorldEventsConfig  `mapstructure:"world_events"`
	Snapshot     SnapshotConfig     `mapstructure:"snapshot"`
}

// DevelopmentConfig holds the AI boxer development engine settings (MAT-183).
type DevelopmentConfig struct {
	PeriodDays int     `mapstructure:"period_days"` // Evaluation period in game days (default: 7)
	MaxDelta   float64 `mapstructure:"max_delta"`   // Bound per stat per evaluation (default: 3)
}

// GoalsConfig holds the AI career-goal engine settings (MAT-184).
type GoalsConfig struct {
	MaxAgeDays int `mapstructure:"max_age_days"` // Max age of an active goal in game days (default: 30)
	MaxActive  int `mapstructure:"max_active"`   // Max simultaneous active goals per boxer (default: 3)
	MinActive  int `mapstructure:"min_active"`   // Min active goals; re-select below this (default: 1)
}

// ConditionConfig holds the AI condition-manager engine settings (MAT-186): the
// bounds and cadence of autonomous train/rest/idle decisions. Zero-valued
// fields fall back to the defaults in applyDefaults.
type ConditionConfig struct {
	IntervalHours    int     `mapstructure:"interval_hours"`     // Condition tick cadence in game hours (default: 12)
	MaxTrainHours    float64 `mapstructure:"max_train_hours"`    // Upper bound on a single training session (default: 8)
	MinRestHours     int     `mapstructure:"min_rest_hours"`     // Lower bound on a rest period (default: 4)
	MaxRestHours     int     `mapstructure:"max_rest_hours"`     // Upper bound on a rest period (default: 24)
	TrainEnergyFloor float64 `mapstructure:"train_energy_floor"` // Min energy to still train (default: 30)
	FightLeadHours   float64 `mapstructure:"fight_lead_hours"`   // Min lead time before a fight to still train (default: 24)
}

// AISchedulingConfig holds the AI fight-scheduling pacing settings (MAT-190):
// how the AI circuit books bouts, kept distinct from the player
// fight.min_schedule_hours. Zero-valued fields fall back to the defaults in
// applyDefaults.
type AISchedulingConfig struct {
	MinGapDays        int     `mapstructure:"min_gap_days"`        // Min gap between a boxer's fights, game days (default: 14)
	MaxConcurrent     int     `mapstructure:"max_concurrent"`      // Max scheduled/in_progress fights per boxer (default: 1)
	MaxTotalScheduled int     `mapstructure:"max_total_scheduled"` // Cap on total scheduled AI fights (default: 50)
	FightLeadHours    float64 `mapstructure:"fight_lead_hours"`    // How far ahead fights are scheduled, game hours (default: 72)
	BatchPerTick      int     `mapstructure:"batch_per_tick"`      // Max boxers processed per worker tick (default: 20)
}

// WorldEventsConfig holds the world event importance rule table (MAT-181,
// ADR-010 §7). Zero-valued fields fall back to these ADR defaults.
type WorldEventsConfig struct {
	UpsetMinRankGap  int `mapstructure:"upset_min_rank_gap"`  // Rank gap that makes an upset major (default: 3)
	RankMovementTopN int `mapstructure:"rank_movement_top_n"` // Entering/leaving this band is a major rank movement (default: 10)
	WorldTopN        int `mapstructure:"world_top_n"`         // Top-N band for world-level events (default: 3)
}

// SnapshotConfig holds snapshot save/load settings (MAT-45).
type SnapshotConfig struct {
	Dir             string `mapstructure:"dir"`              // Default: "snapshots"
	DockerContainer string `mapstructure:"docker_container"` // Default: "boxing-postgres"
}

// DatabaseConfig holds PostgreSQL connection settings.
type DatabaseConfig struct {
	Host     string `mapstructure:"host"`
	Port     int    `mapstructure:"port"`
	User     string `mapstructure:"user"`
	Password string `mapstructure:"password"`
	Name     string `mapstructure:"name"`
}

// RedisConfig holds Redis connection settings.
type RedisConfig struct {
	Addr     string `mapstructure:"addr"`
	Password string `mapstructure:"password"`
}

// JWTConfig holds JWT authentication settings.
type JWTConfig struct {
	Secret string `mapstructure:"secret"`
}

// ServerConfig holds HTTP server settings.
type ServerConfig struct {
	Port int    `mapstructure:"port"`
	Host string `mapstructure:"host"`
}

// LoggingConfig holds logging settings.
type LoggingConfig struct {
	Level string `mapstructure:"level"`
}

// WorkerConfig holds worker process settings.
type WorkerConfig struct {
	PollIntervalMS     int     `mapstructure:"poll_interval_ms"`
	StartupJitterMaxMS int     `mapstructure:"startup_jitter_max_ms"`
	GameSpeedFactor    float64 `mapstructure:"game_speed_factor"`
}

// FightSimulationConfig holds fight simulation parameters.
type FightSimulationConfig struct {
	Version          string  `mapstructure:"version"`
	MaxRounds        int     `mapstructure:"max_rounds"`
	DamageMultiplier float64 `mapstructure:"damage_multiplier"`
	EvasionThreshold float64 `mapstructure:"evasion_threshold"`
	EnergyDrain      float64 `mapstructure:"energy_drain"`
	ExperienceGain   float64 `mapstructure:"experience_gain"`
}

// FightConfig holds fight scheduling and simulation settings.
type FightConfig struct {
	MinScheduleHours int                   `mapstructure:"min_schedule_hours"`
	Simulation       FightSimulationConfig `mapstructure:"simulation"`
}

// EventsConfig holds scheduled event management settings.
type EventsConfig struct {
	Cleanup CleanupConfig `mapstructure:"cleanup"`
}

// CleanupConfig holds automatic cleanup job settings for old failed events (MAT-143).
type CleanupConfig struct {
	AbandonAgeHours    int `mapstructure:"abandon_age_hours"`    // Default: 168 hours (1 week)
	RunIntervalMinutes int `mapstructure:"run_interval_minutes"` // Default: 60 minutes
}

// TestDBConfig represents test database configuration for integration tests.
type TestDBConfig struct {
	Host     string
	Port     int
	User     string
	Password string
}

// Load initializes and returns application configuration from Viper.
func Load() (*Config, error) {
	v := newViper()

	// Read environment variables explicitly for reliable nested struct support
	readEnvConfig(v)

	cfg := &Config{}
	if err := v.Unmarshal(cfg); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}

	// Apply defaults for non-secret fields (only if not set by env vars or config file)
	applyDefaults(cfg)

	// Validate required fields
	if err := validateRequiredFields(cfg); err != nil {
		return nil, fmt.Errorf("config validation failed: %w", err)
	}

	return cfg, nil
}

func applyDefaults(cfg *Config) {
	if cfg.Database.Host == "" {
		cfg.Database.Host = "localhost"
	}
	if cfg.Database.Port == 0 {
		cfg.Database.Port = 5432
	}
	if cfg.Database.User == "" {
		cfg.Database.User = "boxing"
	}
	if cfg.Database.Password == "" {
		cfg.Database.Password = "boxing123"
	}
	if cfg.Database.Name == "" {
		cfg.Database.Name = "boxing"
	}
	if cfg.Server.Port == 0 {
		cfg.Server.Port = 8080
	}
	if cfg.Server.Host == "" {
		cfg.Server.Host = "localhost"
	}
	if cfg.Redis.Addr == "" {
		cfg.Redis.Addr = "localhost:6379"
	}
	if cfg.Logging.Level == "" {
		cfg.Logging.Level = "info"
	}
	if cfg.JWT.Secret == "" {
		cfg.JWT.Secret = "default-jwt-secret-change-in-production"
	}

	// Worker defaults
	if cfg.Worker.PollIntervalMS == 0 {
		cfg.Worker.PollIntervalMS = 500 // 500ms default poll interval
	}
	if cfg.Worker.StartupJitterMaxMS == 0 {
		cfg.Worker.StartupJitterMaxMS = 5000 // 5 second max jitter
	}
	if cfg.Worker.GameSpeedFactor == 0 {
		cfg.Worker.GameSpeedFactor = 600.0 // 1 real second = 10 game minutes (600x speed) for faster testing
	}

	// Fight scheduling defaults
	if cfg.Fight.MinScheduleHours == 0 {
		cfg.Fight.MinScheduleHours = 12 // Minimum 12 hours from game time for fight scheduling
	}

	// Fight simulation defaults (MAT-114)
	if cfg.Fight.Simulation.Version == "" {
		cfg.Fight.Simulation.Version = "1.0.0"
	}
	if cfg.Fight.Simulation.MaxRounds == 0 {
		cfg.Fight.Simulation.MaxRounds = 12
	}
	if cfg.Fight.Simulation.DamageMultiplier == 0 {
		cfg.Fight.Simulation.DamageMultiplier = 0.1
	}
	if cfg.Fight.Simulation.EvasionThreshold == 0 {
		cfg.Fight.Simulation.EvasionThreshold = 0.4
	}
	if cfg.Fight.Simulation.EnergyDrain == 0 {
		cfg.Fight.Simulation.EnergyDrain = 10.0
	}
	if cfg.Fight.Simulation.ExperienceGain == 0 {
		cfg.Fight.Simulation.ExperienceGain = 50.0
	}

	// Events cleanup defaults (MAT-143)
	if cfg.Events.Cleanup.AbandonAgeHours == 0 {
		cfg.Events.Cleanup.AbandonAgeHours = 168 // 1 week default
	}
	if cfg.Events.Cleanup.RunIntervalMinutes == 0 {
		cfg.Events.Cleanup.RunIntervalMinutes = 60 // Run cleanup every hour
	}

	// AI development defaults (MAT-183)
	if cfg.Development.PeriodDays == 0 {
		cfg.Development.PeriodDays = 7 // Weekly evaluation in game time
	}
	if cfg.Development.MaxDelta == 0 {
		cfg.Development.MaxDelta = 3.0 // Max stat swing per evaluation
	}

	// AI career-goal defaults (MAT-184)
	if cfg.Goals.MaxAgeDays == 0 {
		cfg.Goals.MaxAgeDays = 30 // Goals expire after 30 game days
	}
	if cfg.Goals.MaxActive == 0 {
		cfg.Goals.MaxActive = 3 // Up to 3 simultaneous active goals
	}
	if cfg.Goals.MinActive == 0 {
		cfg.Goals.MinActive = 1 // Re-select when below 1 active goal
	}

	// AI condition-manager defaults (MAT-186)
	if cfg.Condition.IntervalHours == 0 {
		cfg.Condition.IntervalHours = 12 // Condition tick every 12 game hours
	}
	if cfg.Condition.MaxTrainHours == 0 {
		cfg.Condition.MaxTrainHours = 8.0 // At most an 8-hour training session
	}
	if cfg.Condition.MinRestHours == 0 {
		cfg.Condition.MinRestHours = 4 // Rest at least 4 game hours
	}
	if cfg.Condition.MaxRestHours == 0 {
		cfg.Condition.MaxRestHours = 24 // Rest at most 24 game hours
	}
	if cfg.Condition.TrainEnergyFloor == 0 {
		cfg.Condition.TrainEnergyFloor = 30.0 // Won't train below 30 energy
	}
	if cfg.Condition.FightLeadHours == 0 {
		cfg.Condition.FightLeadHours = 24.0 // Won't train within 24h of a fight
	}

	// AI fight-scheduling defaults (MAT-190)
	if cfg.AIScheduling.MinGapDays == 0 {
		cfg.AIScheduling.MinGapDays = 14 // A boxer fights at most ~every 2 weeks
	}
	if cfg.AIScheduling.MaxConcurrent == 0 {
		cfg.AIScheduling.MaxConcurrent = 1 // At most one upcoming fight per boxer
	}
	if cfg.AIScheduling.MaxTotalScheduled == 0 {
		cfg.AIScheduling.MaxTotalScheduled = 50 // Keep the AI calendar meaningful
	}
	if cfg.AIScheduling.FightLeadHours == 0 {
		cfg.AIScheduling.FightLeadHours = 72.0 // Schedule fights ~3 days out
	}
	if cfg.AIScheduling.BatchPerTick == 0 {
		cfg.AIScheduling.BatchPerTick = 20 // Bounded per worker tick
	}

	// Snapshot defaults (MAT-45)
	if cfg.Snapshot.Dir == "" {
		cfg.Snapshot.Dir = "snapshots"
	}
	if cfg.Snapshot.DockerContainer == "" {
		cfg.Snapshot.DockerContainer = "boxing-postgres"
	}

	// World event importance rule table (MAT-181, ADR-010 §7)
	if cfg.WorldEvents.UpsetMinRankGap == 0 {
		cfg.WorldEvents.UpsetMinRankGap = 3
	}
	if cfg.WorldEvents.RankMovementTopN == 0 {
		cfg.WorldEvents.RankMovementTopN = 10
	}
	if cfg.WorldEvents.WorldTopN == 0 {
		cfg.WorldEvents.WorldTopN = 3
	}
}

func validateRequiredFields(cfg *Config) error {
	// Validate port ranges
	if cfg.Database.Port <= 0 || cfg.Database.Port > 65535 {
		return fmt.Errorf("DATABASE_PORT must be a valid port number (1-65535), got: %d", cfg.Database.Port)
	}

	if cfg.Server.Port != 0 && (cfg.Server.Port <= 0 || cfg.Server.Port > 65535) {
		return fmt.Errorf("SERVER_PORT must be a valid port number (1-65535), got: %d", cfg.Server.Port)
	}

	return nil
}

// LoadTestDBConfig loads test database configuration.
// Priority: TEST_DB_* env vars → main DATABASE config from file/env → defaults.
// Using TEST_DB_* allows isolating tests from the main development database.
func LoadTestDBConfig() (*TestDBConfig, error) {
	cfg := &TestDBConfig{}

	// Check if explicit test DB is configured via env vars
	testHost := os.Getenv("TEST_DB_HOST")
	testPort := os.Getenv("TEST_DB_PORT")
	testUser := os.Getenv("TEST_DB_USER")
	testPassword := os.Getenv("TEST_DB_PASSWORD")

	// If any TEST_DB_* var is set, all must be set (partial config is error-prone)
	if testHost != "" || testPort != "" || testUser != "" || testPassword != "" {
		if testHost == "" {
			return nil, errors.New("TEST_DB_HOST environment variable is required when using TEST_DB_* configuration")
		}
		cfg.Host = testHost

		if testPort == "" {
			return nil, errors.New("TEST_DB_PORT environment variable is required when using TEST_DB_* configuration")
		}
		port, err := strconv.Atoi(testPort)
		if err != nil {
			return nil, fmt.Errorf("invalid TEST_DB_PORT value: %w", err)
		}
		if port <= 0 || port > 65535 {
			return nil, fmt.Errorf("TEST_DB_PORT must be a valid port number (1-65535), got: %d", port)
		}
		cfg.Port = port

		if testUser == "" {
			return nil, errors.New("TEST_DB_USER environment variable is required when using TEST_DB_* configuration")
		}
		cfg.User = testUser

		if testPassword == "" {
			return nil, errors.New("TEST_DB_PASSWORD environment variable is required when using TEST_DB_* configuration")
		}
		cfg.Password = testPassword

		return cfg, nil
	}

	// Fall back to main DATABASE config (from config file or BOXING_DATABASE_* env vars)
	mainCfg, err := Load()
	if err != nil {
		return nil, fmt.Errorf("failed to load main config for tests: %w", err)
	}

	cfg.Host = mainCfg.Database.Host
	cfg.Port = mainCfg.Database.Port
	cfg.User = mainCfg.Database.User
	cfg.Password = mainCfg.Database.Password

	return cfg, nil
}

// func isDockerEnv() bool {
//	_, err := os.Stat("/.dockerenv")
//	if err == nil {
//		return true
//	}

//	dockerHost := os.Getenv("DOCKER_HOST")
//	if dockerHost != "" {
//		return true
//	}

//	return false
//}
