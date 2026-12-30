// Package config loads process settings from the environment.
package config

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Config holds runtime settings.
type Config struct {
	ListenAddr         string
	HookSecret         string
	StreamSecret       string
	TokenMintSecret    string
	InstanceID         string
	Bus                string
	RedisURL           string
	NATSURL            string
	ReplayCapacity     int
	MaxChannels        int
	MaxSubscribers     int
	SubscriberBuf      int
	DefaultTokenTTL    int // seconds
	StreamWriteTimeout int // seconds
	AllowInsecure      bool
}

// LoadDotEnv reads KEY=VALUE lines from path. Missing files are ignored.
// Existing environment variables are left unchanged.
func LoadDotEnv(path string) error {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		value = strings.TrimSpace(value)
		value = strings.Trim(value, `"'`)
		if err := os.Setenv(key, value); err != nil {
			return err
		}
	}
	return sc.Err()
}

// FromEnv reads configuration with safe local defaults.
func FromEnv() Config {
	streamSecret := strings.TrimSpace(os.Getenv("STREAM_SECRET"))
	mint := strings.TrimSpace(os.Getenv("TOKEN_MINT_SECRET"))
	hook := strings.TrimSpace(os.Getenv("HOOK_SECRET"))
	if mint == "" {
		mint = hook
	}
	if mint == "" {
		mint = streamSecret
	}
	return Config{
		ListenAddr:         resolveListenAddr(),
		HookSecret:         hook,
		StreamSecret:       streamSecret,
		TokenMintSecret:    mint,
		InstanceID:         getenv("INSTANCE_ID", "relay-1"),
		Bus:                getenv("BUS", "memory"),
		RedisURL:           strings.TrimSpace(os.Getenv("REDIS_URL")),
		NATSURL:            getenv("NATS_URL", "nats://127.0.0.1:4222"),
		ReplayCapacity:     getenvInt("REPLAY_CAPACITY", 64),
		MaxChannels:        getenvInt("MAX_CHANNELS", 1024),
		MaxSubscribers:     getenvInt("MAX_SUBSCRIBERS", 4096),
		SubscriberBuf:      getenvInt("SUBSCRIBER_BUFFER", 16),
		DefaultTokenTTL:    getenvInt("TOKEN_TTL_SECONDS", 3600),
		StreamWriteTimeout: getenvInt("STREAM_WRITE_TIMEOUT", 10),
		AllowInsecure:      getenvBool("ALLOW_INSECURE"),
	}
}

// Validate rejects fail-open auth unless ALLOW_INSECURE is set.
func (c Config) Validate() error {
	if c.AllowInsecure {
		return nil
	}
	if c.HookSecret == "" || c.StreamSecret == "" {
		return fmt.Errorf("HOOK_SECRET and STREAM_SECRET are required unless ALLOW_INSECURE=1")
	}
	return nil
}

// resolveListenAddr prefers LISTEN_ADDR, then Railway/Render-style PORT, then local default.
func resolveListenAddr() string {
	if v := strings.TrimSpace(os.Getenv("LISTEN_ADDR")); v != "" {
		return v
	}
	if port := strings.TrimSpace(os.Getenv("PORT")); port != "" {
		return "0.0.0.0:" + port
	}
	return "127.0.0.1:8080"
}

func getenv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func getenvInt(key string, fallback int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return fallback
	}
	return n
}

func getenvBool(key string) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	return v == "1" || v == "true" || v == "yes"
}
