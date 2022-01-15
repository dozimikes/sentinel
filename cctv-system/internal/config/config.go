// Package config loads and validates application configuration from environment
// variables. No YAML/TOML files are required; twelve-factor style env vars are
// the single source of truth.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is the root application configuration.
type Config struct {
	Server    ServerConfig
	Database  DatabaseConfig
	Redis     RedisConfig
	JWT       JWTConfig
	RTSP      RTSPConfig
	Storage   StorageConfig
	Alerts    AlertsConfig
	Log       LogConfig
	Analytics AnalyticsConfig
	Kafka     KafkaConfig
}

type ServerConfig struct {
	Host            string
	Port            int
	ReadTimeout     time.Duration
	WriteTimeout    time.Duration
	ShutdownTimeout time.Duration
	CORSOrigins     []string
}

type DatabaseConfig struct {
	// DSN is the full PostgreSQL connection string.
	// If empty it is built from the individual DB_* fields.
	DSN             string
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
	// SSLMode controls PostgreSQL TLS: "disable", "require", "verify-ca",
	// "verify-full". Defaults to "require" (fail-safe).
	SSLMode string
}

type RedisConfig struct {
	Addr     string
	Password string
	DB       int
}

type JWTConfig struct {
	Secret          string
	AccessTokenTTL  time.Duration
	RefreshTokenTTL time.Duration
}

type RTSPConfig struct {
	BufferSize               int
	MaxReconnectInterval     time.Duration
	InitialReconnectInterval time.Duration
	DialTimeout              time.Duration
}

type StorageConfig struct {
	RecordingsDir  string
	MaxDiskUsageGB int
}

type AlertsConfig struct {
	SMTPHost     string
	SMTPPort     int
	SMTPUser     string
	SMTPPassword string
	SMTPFrom     string
	TwilioSID    string
	TwilioToken  string
	TwilioFrom   string
}

type LogConfig struct {
	Level string
	JSON  bool
}

// AnalyticsConfig holds motion and AI detection operational parameters.
// All values are configurable via environment variables so they can be tuned
// per deployment without recompiling.
type AnalyticsConfig struct {
	// MotionThreshold is the mean absolute luma difference per pixel that
	// triggers a motion event.  Typical range: 8–25.  Lower = more sensitive.
	MotionThreshold float64
	// MotionMinRegionPx is the minimum changed-pixel area (in pixels) before a
	// motion event is emitted.  Filters out sensor noise.
	MotionMinRegionPx int
	// MotionCooldown is the minimum time between consecutive motion events
	// for the same camera.
	MotionCooldown time.Duration
	// AIMinConfidence is the minimum detection confidence threshold (0.0–1.0).
	// Detections below this are discarded.
	AIMinConfidence float64
	// AICooldown is the minimum time between AI inference calls per camera.
	AICooldown time.Duration
}

// KafkaConfig holds Redpanda / Kafka integration settings.
type KafkaConfig struct {
	// Brokers is a comma-separated list of host:port addresses.
	// Loaded from KAFKA_BROKERS or SENTINEL_KAFKA_BROKERS env vars.
	Brokers []string
	// FramesEnabled controls whether raw Annex-B frame envelopes are published
	// to the sentinel.frames topic.  Off by default due to high throughput.
	// Enable only for cameras that are explicitly configured for cloud archival.
	FramesEnabled bool
}

// Load reads configuration from environment variables and returns a validated
// Config. Missing required variables return an error.
func Load() (*Config, error) {
	cfg := &Config{}

	// --- Server ---
	cfg.Server.Host = envStr("SERVER_HOST", "0.0.0.0")
	cfg.Server.Port = envInt("SERVER_PORT", 8080)
	cfg.Server.ReadTimeout = envDuration("SERVER_READ_TIMEOUT", 15*time.Second)
	cfg.Server.WriteTimeout = envDuration("SERVER_WRITE_TIMEOUT", 15*time.Second)
	cfg.Server.ShutdownTimeout = envDuration("SERVER_SHUTDOWN_TIMEOUT", 30*time.Second)
	cfg.Server.CORSOrigins = envStrSlice("CORS_ORIGINS", []string{"http://localhost:5173"})

	// --- Database ---
	cfg.Database.DSN = envStr("DATABASE_DSN", "")
	if cfg.Database.DSN == "" {
		host := envStr("DB_HOST", "localhost")
		port := envInt("DB_PORT", 5432)
		user := envStr("DB_USER", "")
		pass := envStr("DB_PASSWORD", "")
		dbname := envStr("DB_NAME", "cctv")
		sslMode := envStr("DB_SSLMODE", "require")

		if user == "" {
			return nil, fmt.Errorf("config: DB_USER must be set when DATABASE_DSN is not provided")
		}
		if dbname == "" {
			return nil, fmt.Errorf("config: DB_NAME must be set when DATABASE_DSN is not provided")
		}
		cfg.Database.DSN = fmt.Sprintf(
			"host=%s port=%d user=%s password=%s dbname=%s sslmode=%s",
			host, port, user, pass, dbname, sslMode,
		)
		cfg.Database.SSLMode = sslMode
	}
	cfg.Database.MaxOpenConns = envInt("DB_MAX_OPEN_CONNS", 25)
	cfg.Database.MaxIdleConns = envInt("DB_MAX_IDLE_CONNS", 10)
	cfg.Database.ConnMaxLifetime = envDuration("DB_CONN_MAX_LIFETIME", 5*time.Minute)

	// --- Redis ---
	cfg.Redis.Addr = envStr("REDIS_ADDR", "localhost:6379")
	cfg.Redis.Password = envStr("REDIS_PASSWORD", "")
	cfg.Redis.DB = envInt("REDIS_DB", 0)

	// --- JWT ---
	cfg.JWT.Secret = envStr("JWT_SECRET", "")
	if cfg.JWT.Secret == "" {
		return nil, fmt.Errorf("config: JWT_SECRET must be set")
	}
	if len(cfg.JWT.Secret) < 32 {
		return nil, fmt.Errorf("config: JWT_SECRET must be at least 32 characters")
	}
	cfg.JWT.AccessTokenTTL = envDuration("JWT_ACCESS_TTL", 15*time.Minute)
	cfg.JWT.RefreshTokenTTL = envDuration("JWT_REFRESH_TTL", 7*24*time.Hour)

	// --- RTSP ---
	cfg.RTSP.BufferSize = envInt("RTSP_BUFFER_SIZE", 512)
	cfg.RTSP.InitialReconnectInterval = envDuration("RTSP_RECONNECT_INITIAL", 2*time.Second)
	cfg.RTSP.MaxReconnectInterval = envDuration("RTSP_RECONNECT_MAX", 120*time.Second)
	cfg.RTSP.DialTimeout = envDuration("RTSP_DIAL_TIMEOUT", 10*time.Second)

	// --- Storage ---
	cfg.Storage.RecordingsDir = envStr("RECORDINGS_DIR", "/var/cctv/recordings")
	cfg.Storage.MaxDiskUsageGB = envInt("MAX_DISK_USAGE_GB", 500)

	// --- Alerts ---
	cfg.Alerts.SMTPHost = envStr("SMTP_HOST", "")
	cfg.Alerts.SMTPPort = envInt("SMTP_PORT", 587)
	cfg.Alerts.SMTPUser = envStr("SMTP_USER", "")
	cfg.Alerts.SMTPPassword = envStr("SMTP_PASSWORD", "")
	cfg.Alerts.SMTPFrom = envStr("SMTP_FROM", "")
	cfg.Alerts.TwilioSID = envStr("TWILIO_SID", "")
	cfg.Alerts.TwilioToken = envStr("TWILIO_TOKEN", "")
	cfg.Alerts.TwilioFrom = envStr("TWILIO_FROM", "")

	// --- Log ---
	cfg.Log.Level = envStr("LOG_LEVEL", "info")
	cfg.Log.JSON = envBool("LOG_JSON", false)

	// --- Analytics ---
	cfg.Analytics.MotionThreshold    = envFloat("MOTION_THRESHOLD", 12.0)
	cfg.Analytics.MotionMinRegionPx  = envInt("MOTION_MIN_REGION_PX", 800)
	cfg.Analytics.MotionCooldown     = envDuration("MOTION_COOLDOWN", 3*time.Second)
	cfg.Analytics.AIMinConfidence    = envFloat("AI_MIN_CONFIDENCE", 0.65)
	cfg.Analytics.AICooldown         = envDuration("AI_COOLDOWN", 500*time.Millisecond)

	// --- Kafka ---
	// Brokers are read from KAFKA_BROKERS (preferred) or SENTINEL_KAFKA_BROKERS.
	// They are validated here so main.go does not need to read env directly.
	cfg.Kafka.Brokers       = envStrSlice("KAFKA_BROKERS", envStrSlice("SENTINEL_KAFKA_BROKERS", nil))
	cfg.Kafka.FramesEnabled = envBool("KAFKA_FRAMES_ENABLED", false)

	return cfg, nil
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func envStr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if i, err := strconv.Atoi(v); err == nil {
			return i
		}
	}
	return def
}

func envBool(key string, def bool) bool {
	if v := os.Getenv(key); v != "" {
		switch strings.ToLower(v) {
		case "true", "1", "yes":
			return true
		case "false", "0", "no":
			return false
		}
	}
	return def
}

func envDuration(key string, def time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}

func envStrSlice(key string, def []string) []string {
	if v := os.Getenv(key); v != "" {
		parts := strings.Split(v, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			if t := strings.TrimSpace(p); t != "" {
				out = append(out, t)
			}
		}
		return out
	}
	return def
}

func envFloat(key string, def float64) float64 {
	if v := os.Getenv(key); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return def
}
