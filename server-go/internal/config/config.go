package config

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Port    int
	DBPath  string
	DataDir string

	// Mode is "installation" (default) or "hub". A hub has no site of its own:
	// its landing page is the aggregated board.
	Mode string

	// HubURL and HubPushToken turn on the push reporter: this installation
	// posts its summary to that hub instead of waiting to be called. Outbound
	// only, for networks that accept no inbound connections.
	HubURL          string
	HubPushToken    string
	HubPushInterval time.Duration

	HAOSURL           string
	HAOSToken         string
	HAOSAllowInsecure bool

	PriceImport float64
	PriceExport float64
	Co2PerKwh   float64

	SessionTTL     time.Duration
	TrustedProxies []string

	VAPIDPublicKey  string
	VAPIDPrivateKey string
	VAPIDSubject    string

	// DemoUser / DemoPass turn on demo mode (#415): the login page shows
	// these credentials and that account cannot change itself. Both must be
	// set; empty means a normal installation.
	DemoUser string
	DemoPass string
}

func envList(key string) []string {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return nil
	}
	var values []string
	for _, item := range strings.Split(raw, ",") {
		if item = strings.TrimSpace(item); item != "" {
			values = append(values, item)
		}
	}
	return values
}

func envBool(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func envInt(key string, def int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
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

func Load() (*Config, error) {
	dataDir := os.Getenv("HELIOS_DATA_DIR")
	if dataDir == "" {
		dataDir = os.Getenv("DATA_DIR") // compat con el .env del servidor Node
	}
	if dataDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		dataDir = filepath.Join(home, ".local", "share", "helios")
	}

	dbPath := os.Getenv("HELIOS_DB_PATH")
	if dbPath == "" {
		dbPath = filepath.Join(dataDir, "helios.db")
	}

	port := 8080
	if p := os.Getenv("PORT"); p != "" {
		if parsed, err := strconv.Atoi(p); err == nil && parsed > 0 {
			port = parsed
		}
	}

	haosURL := os.Getenv("HAOS_URL")
	if haosURL == "" {
		haosURL = "http://192.168.10.244:8123"
	}

	mode := strings.ToLower(strings.TrimSpace(os.Getenv("HELIOS_MODE")))
	if mode != "hub" {
		mode = "installation"
	}

	pushEvery := time.Duration(envInt("HUB_PUSH_INTERVAL_SECONDS", 60)) * time.Second
	if pushEvery < 15*time.Second {
		pushEvery = 15 * time.Second
	}
	demoUser, demoPass := demoCredentials(mode)

	return &Config{
		Port:      port,
		DBPath:    dbPath,
		DataDir:   dataDir,
		Mode:      mode,
		HAOSURL:   haosURL,
		HAOSToken: os.Getenv("HAOS_TOKEN"),

		HubURL:          strings.TrimRight(strings.TrimSpace(os.Getenv("HUB_URL")), "/"),
		HubPushToken:    strings.TrimSpace(os.Getenv("HUB_PUSH_TOKEN")),
		HubPushInterval: pushEvery,

		HAOSAllowInsecure: envBool("HAOS_ALLOW_INSECURE"),

		PriceImport: envFloat("PRICE_IMPORT_EUR", 0.15),
		PriceExport: envFloat("PRICE_EXPORT_EUR", 0.08),
		Co2PerKwh:   envFloat("CO2_KG_PER_KWH", 0.25),

		SessionTTL:     30 * 24 * time.Hour,
		TrustedProxies: envList("TRUSTED_PROXIES"),

		VAPIDPublicKey:  os.Getenv("VAPID_PUBLIC_KEY"),
		VAPIDPrivateKey: os.Getenv("VAPID_PRIVATE_KEY"),
		VAPIDSubject:    os.Getenv("VAPID_SUBJECT"),

		DemoUser: demoUser,
		DemoPass: demoPass,
	}, nil
}

// demoCredentials reads HELIOS_DEMO_USER / HELIOS_DEMO_PASS. Demo mode needs
// both, and never applies to a hub.
func demoCredentials(mode string) (string, string) {
	user := strings.TrimSpace(os.Getenv("HELIOS_DEMO_USER"))
	pass := os.Getenv("HELIOS_DEMO_PASS")
	if user == "" || pass == "" || mode == "hub" {
		return "", ""
	}
	return user, pass
}

// IsHub reports whether this instance is the aggregated hub instead of an
// installation.
func (c *Config) IsHub() bool { return c.Mode == "hub" }

// PushesToHub reports whether this installation sends its summary to a hub.
// Both halves are needed: an address without a credential would be rejected.
func (c *Config) PushesToHub() bool { return c.HubURL != "" && c.HubPushToken != "" }
