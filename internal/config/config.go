// Package config loads the application configuration from environment variables.
package config

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds all settings of the application (see table in the README).
type Config struct {
	ListenAddress      string         // APP_ADDR, e.g. ":8080"
	DatabaseURL        string         // DATABASE_URL
	Environment        string         // APP_ENV: "production" or "development"
	Location           *time.Location // APP_TIMEZONE, for dates and input
	IsRegistrationOpen bool           // APP_REGISTRATION: public registration allowed
	UseSecureCookies   bool           // APP_COOKIE_SECURE: send cookies only over HTTPS
	MediaDirectory     string         // MEDIA_DIR: storage for uploaded images
	// THEME_DIR: folder with own themes, one per subfolder (templates, theme.css, assets; see
	// docs/betrieb/theme.md), usually mounted read-only; empty = no theme folder
	ThemeDirectory string
	// APP_TRUSTED_PROXIES: reverse proxies whose X-Forwarded-For header is believed
	// (see internal/clientip)
	TrustedProxies []netip.Prefix
	// APP_SAMPLE_DATA: on first start create test accounts and an explanatory news post
	// (only effective together with APP_ENV=development, see internal/sampledata)
	ShouldCreateSampleData bool
	// APP_SAMPLE_KEYCLOAK_ISSUER_URL / APP_SAMPLE_KEYCLOAK_INTERNAL_URL: only used together with
	// the sample data (like ShouldCreateSampleData): when the issuer URL is set, the sample data
	// enables the Keycloak connection and links some participant accounts. The internal URL is
	// the address the app itself uses to reach Keycloak (compose network); may be empty.
	SampleKeycloakIssuerURL   string
	SampleKeycloakInternalURL string
	// APP_SECRET_KEY: 32 bytes (64 hex characters) that encrypt secrets entered in the admin
	// area, e.g. the Keycloak client secret (see internal/secrets and the table in docs/betrieb/konfiguration.md).
	// nil = not configured; features that need it then refuse to store secrets. Production does not start
	// with the key of the development system.
	SecretKey []byte
	// RegistrationFillTimeOverride replaces the minimum time between showing and submitting the
	// registration form (internal/account, 3 seconds). Not read from the environment: nil keeps
	// the default; only the integration tests set 0, so they can register without waiting.
	RegistrationFillTimeOverride *time.Duration
	// LoginAnswerStepOverride replaces the step at which a failed login is answered (internal/account, one second). Not read from the
	// environment: nil keeps the default; only the integration tests set 0, because they fail to log in hundreds of times.
	LoginAnswerStepOverride *time.Duration
	// ActivityWindowOverride replaces how long a visit counts as "active" (internal/activity, five
	// minutes). Not read from the environment: nil keeps the default; only the integration tests set
	// more than one run takes, so no visitor drops out between two measurements.
	ActivityWindowOverride *time.Duration
	// DiscordBaseURL is where the Discord REST client sends its requests (internal/discord).
	// Not read from the environment: Load always sets https://discord.com; only the
	// integration tests set another value to point at the fake Discord (discordtest).
	DiscordBaseURL string
	// DiscordCDNBaseURL is where the server card downloads the server's icon and banner
	// (internal/discord). Not read from the environment: Load always sets
	// https://cdn.discordapp.com; only the integration tests and the screenshot server set
	// another value to point at the fake Discord (discordtest).
	DiscordCDNBaseURL string
	// PayPalBaseURL is where the PayPal REST client sends its requests (internal/paypal).
	// Not read from the environment: Load leaves it empty, so the client picks PayPal's
	// address of the mode (live or sandbox, Admin → PayPal); only the integration tests and
	// the screenshot server set it to point at the fake PayPal (paypaltest).
	PayPalBaseURL string
	// WebPushTestHosts replaces the list of push services a device may use (internal/webpush) and
	// also allows plain http on any port, so the integration tests can point devices at the fake
	// push service on 127.0.0.1. Not read from the environment: Load leaves it empty, which
	// means the push services of the browser vendors over https only.
	WebPushTestHosts []string
	// TemplateOverrides holds template files that replace blocks of the built-in templates
	// (web.Options.TemplateOverrides) and takes the place of the templates of the active theme.
	// Not read from the environment: Load leaves it nil; the integration tests set it to render
	// every page with a dump of its data.
	TemplateOverrides fs.FS
}

// Load reads the configuration from the environment variables and sets default values.
// Only DATABASE_URL is mandatory; invalid values (mode, time zone, true/false) lead to
// an error at startup instead of surprising behavior in operation.
func Load() (Config, error) {
	config := Config{
		ListenAddress:     stringFromEnvironment("APP_ADDR", ":8080"),
		DatabaseURL:       os.Getenv("DATABASE_URL"),
		Environment:       stringFromEnvironment("APP_ENV", environmentProduction),
		MediaDirectory:    stringFromEnvironment("MEDIA_DIR", "/data/media"),
		ThemeDirectory:    os.Getenv("THEME_DIR"),
		DiscordBaseURL:    "https://discord.com",
		DiscordCDNBaseURL: "https://cdn.discordapp.com",
	}

	if config.DatabaseURL == "" {
		return config, errors.New("DATABASE_URL is not set")
	}

	// Only the two known modes: a typo like "dev" would otherwise silently mean production
	// (no sample data, cached static files) and only show up much later.
	if !isKnownEnvironment(config.Environment) {
		return config, fmt.Errorf("APP_ENV: %q is unknown (production or development)", config.Environment)
	}

	timezoneName := stringFromEnvironment("APP_TIMEZONE", "Europe/Berlin")
	location, err := time.LoadLocation(timezoneName)
	if err != nil {
		return config, fmt.Errorf("APP_TIMEZONE %q: %w", timezoneName, err)
	}
	config.Location = location

	if config.IsRegistrationOpen, err = boolFromEnvironment("APP_REGISTRATION", true); err != nil {
		return config, err
	}
	if config.UseSecureCookies, err = boolFromEnvironment("APP_COOKIE_SECURE", false); err != nil {
		return config, err
	}
	if config.TrustedProxies, err = prefixesFromEnvironment("APP_TRUSTED_PROXIES"); err != nil {
		return config, err
	}
	if config.ShouldCreateSampleData, err = boolFromEnvironment("APP_SAMPLE_DATA", false); err != nil {
		return config, err
	}

	config.SampleKeycloakIssuerURL = os.Getenv("APP_SAMPLE_KEYCLOAK_ISSUER_URL")
	config.SampleKeycloakInternalURL = os.Getenv("APP_SAMPLE_KEYCLOAK_INTERNAL_URL")

	if config.SecretKey, err = secretKeyFromEnvironment("APP_SECRET_KEY"); err != nil {
		return config, err
	}
	if !config.IsDevelopment() && isDevelopmentSecretKey(config.SecretKey) {
		return config, errors.New("APP_SECRET_KEY: this is the development key from the published source code – " +
			"set a key of your own (openssl rand -hex 32), steps in docs/betrieb/fehlersuche.md")
	}

	return config, nil
}

// secretKeyFromEnvironment reads the optional encryption key: empty means "not
// configured" (nil), otherwise exactly 64 hex characters (32 bytes, AES-256). A wrong
// key is a startup error – silently ignoring it would later store secrets under
// a key nobody remembers.
func secretKeyFromEnvironment(key string) ([]byte, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return nil, nil
	}
	secretKey, err := hex.DecodeString(value)
	if err != nil || len(secretKey) != 32 {
		return nil, fmt.Errorf("%s: must be 64 hex characters (openssl rand -hex 32)", key)
	}
	return secretKey, nil
}

// developmentSecretKey is the APP_SECRET_KEY of compose.dev.yaml and of make run. Everybody can read it, so production refuses it
// (TestPublishedKeysAreRefused compares it with those files).
const developmentSecretKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// isDevelopmentSecretKey reports whether secretKey is the published one. It compares the bytes: the same key in upper case is the
// same key.
func isDevelopmentSecretKey(secretKey []byte) bool {
	return hex.EncodeToString(secretKey) == developmentSecretKey
}

// Values of APP_ENV.
const (
	environmentProduction  = "production"
	environmentDevelopment = "development"
)

// isKnownEnvironment reports whether value is one of the modes of APP_ENV.
func isKnownEnvironment(value string) bool {
	return value == environmentProduction || value == environmentDevelopment
}

// IsDevelopment reports development mode (APP_ENV=development), e.g. for
// disabled browser caching of the static files.
func (config Config) IsDevelopment() bool {
	return config.Environment == environmentDevelopment
}

// stringFromEnvironment returns the value of an environment variable or the
// default value if it is missing or empty.
func stringFromEnvironment(key, fallback string) string {
	if value, isSet := os.LookupEnv(key); isSet && value != "" {
		return value
	}
	return fallback
}

// boolFromEnvironment reads a truth value (true/false, 1/0 …) from an environment variable.
func boolFromEnvironment(key string, fallback bool) (bool, error) {
	value := os.Getenv(key)
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("%s: %q is not a boolean (true/false)", key, value)
	}
	return parsed, nil
}

// prefixesFromEnvironment reads a comma-separated list of CIDR prefixes
// ("10.89.0.0/16") or single addresses ("127.0.0.1", "::1") from an environment
// variable. Spaces around entries are ignored, empty means none. A single address
// becomes a /32 or /128 prefix. An invalid entry is an error so that a typo does
// not silently leave the proxy untrusted.
func prefixesFromEnvironment(key string) ([]netip.Prefix, error) {
	var prefixes []netip.Prefix
	for _, entry := range strings.Split(os.Getenv(key), ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(entry)
		if err != nil {
			address, addressErr := netip.ParseAddr(entry)
			if addressErr != nil {
				return nil, fmt.Errorf("%s %q: %w", key, entry, err)
			}
			prefix = netip.PrefixFrom(address, address.BitLen())
		}
		prefixes = append(prefixes, prefix)
	}
	return prefixes, nil
}
