package main

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Config is read from environment variables, see deploy/.env.example.
type Config struct {
	Listen     string
	BaseURL    *url.URL
	DataDir    string
	Downloads  string // folder with the watch and Android app, offered on the web page
	MasterKey  []byte
	Accounts   []string      // phone numbers or account IDs that may link
	SignalCLI  string        // the program
	Password   string        // must be known to link an account or to ask for a sign-in code
	Keep       time.Duration // how long messages stay on the bridge
	TrustProxy bool          // take the client address from X-Forwarded-For
	PushHosts  []string      // extra Web Push origins, for tests
	LogLevel   string
}

// signalDir is where signal-cli keeps its keys and attachments.
func (c *Config) signalDir() string { return filepath.Join(c.DataDir, "signal") }

func list(s string) (out []string) {
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }) {
		out = append(out, strings.TrimSpace(p))
	}
	return
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// secretEnv reads a secret from a variable, or from the file that the variable with _FILE names.
func secretEnv(key string) (string, error) {
	file := os.Getenv(key + "_FILE")
	if file == "" {
		return strings.TrimSpace(os.Getenv(key)), nil
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return "", fmt.Errorf("%s_FILE: %w", key, err)
	}
	return strings.TrimSpace(string(b)), nil
}

func loadConfig() (*Config, error) {
	c := &Config{
		Listen:     envOr("LISTEN", ":8080"),
		DataDir:    envOr("DATA_DIR", "./data"),
		Downloads:  envOr("DOWNLOAD_DIR", "./downloads"),
		SignalCLI:  envOr("SIGNAL_CLI", "signal-cli"),
		TrustProxy: envOr("TRUST_PROXY", "false") == "true",
		PushHosts:  list(os.Getenv("PUSH_EXTRA_ORIGINS")),
		LogLevel:   envOr("LOG_LEVEL", "info"),
	}
	var err error
	if c.BaseURL, err = url.Parse(strings.TrimRight(os.Getenv("BASE_URL"), "/")); err != nil || c.BaseURL.Host == "" {
		return nil, errors.New("BASE_URL must be the public address, e.g. https://pebble.example.org")
	}
	// Numbers may be written with spaces, so only commas and line breaks separate them
	for _, account := range strings.FieldsFunc(os.Getenv("ALLOWED_ACCOUNTS"), func(r rune) bool { return r == ',' || r == '\n' }) {
		if account = strings.TrimSpace(account); account == "" {
			continue
		}
		if !strings.HasPrefix(account, "+") && !accountID.MatchString(account) {
			return nil, fmt.Errorf("ALLOWED_ACCOUNTS: %q is neither a number like +4915112345678 nor an account ID", account)
		}
		c.Accounts = append(c.Accounts, account)
	}
	if len(c.Accounts) == 0 {
		return nil, errors.New("ALLOWED_ACCOUNTS must name at least one phone number, e.g. +4915112345678")
	}
	if c.Password, err = secretEnv("SETUP_PASSWORD"); err != nil {
		return nil, err
	}
	if len(c.Password) < 16 {
		return nil, errors.New("SETUP_PASSWORD must have at least 16 characters, best random ones: openssl rand -hex 16")
	}
	days, err := strconv.Atoi(envOr("KEEP_DAYS", "30"))
	if err != nil || days < 1 || days > 3650 {
		return nil, errors.New("KEEP_DAYS must be a number of days, e.g. 30")
	}
	c.Keep = time.Duration(days) * 24 * time.Hour
	key, err := secretEnv("MASTER_KEY")
	if err != nil {
		return nil, err
	}
	c.MasterKey, err = base64.StdEncoding.DecodeString(strings.TrimSpace(key))
	if err != nil || len(c.MasterKey) != 32 {
		return nil, errors.New("MASTER_KEY must be 32 random bytes in base64: openssl rand -base64 32")
	}
	return c, nil
}

var accountID = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

// allowed says whether a Signal account may use this bridge.
func (c *Config) allowed(number string, user UserID) bool {
	for _, account := range c.Accounts {
		if strings.HasPrefix(account, "+") {
			if number != "" && digits(account) == digits(number) {
				return true
			}
		} else if strings.EqualFold(account, string(user)) {
			return true
		}
	}
	return false
}
