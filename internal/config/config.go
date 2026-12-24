// Package config loads runtime settings from environment variables.
package config

import (
	"fmt"
	"log/slog"
	"net/netip"
	"strconv"
	"time"

	"github.com/bytefoss/printery/internal/clientip"
)

type Config struct {
	Port           int
	CupsPort       int // where shared printers are reachable; opened only while one is shared
	DataDir        string
	MaxUploadBytes int64
	FileRetention  time.Duration // 0 = delete when the job ends
	ConvertTimeout time.Duration // longest one Office conversion may run
	SessionTTL     time.Duration
	CupsServer     string
	LogLevel       slog.Level

	TrustedNetworks     []netip.Prefix
	TrustedProxies      []netip.Prefix
	TrustedNetworksUser string
	TLSCertFile         string
	TLSKeyFile          string
}

// Load reads settings via getenv; empty values fall back to defaults.
func Load(getenv func(string) string) (Config, error) {
	str := func(k, def string) string {
		if v := getenv(k); v != "" {
			return v
		}
		return def
	}
	// num parses a positive integer (min 1) variable, or def when unset.
	num := func(k string, def, max int) (int, error) {
		v := getenv(k)
		if v == "" {
			return def, nil
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > max {
			return 0, fmt.Errorf("%s: %q must be an integer from 1 to %d", k, v, max)
		}
		return n, nil
	}

	c := Config{
		DataDir:        str("DATA_DIR", "/data"),
		CupsServer:     str("CUPS_SERVER", "/run/cups/cups.sock"),
		FileRetention:  24 * time.Hour,
		ConvertTimeout: 120 * time.Second,
	}
	var err error
	if c.Port, err = num("PORT", 8080, 65535); err != nil {
		return c, err
	}
	if c.CupsPort, err = num("CUPS_PORT", 631, 65535); err != nil {
		return c, err
	}
	if c.CupsPort == c.Port {
		return c, fmt.Errorf("CUPS_PORT: must differ from PORT")
	}
	mb, err := num("MAX_UPLOAD_MB", 50, 1<<20)
	if err != nil {
		return c, err
	}
	c.MaxUploadBytes = int64(mb) << 20
	days, err := num("SESSION_DAYS", 30, 3650)
	if err != nil {
		return c, err
	}
	c.SessionTTL = time.Duration(days) * 24 * time.Hour

	if v := getenv("FILE_RETENTION"); v != "" {
		if v == "0" {
			c.FileRetention = 0
		} else if d, err := time.ParseDuration(v); err != nil || d < 0 {
			return c, fmt.Errorf("FILE_RETENTION: %q must be a duration like 24h, or 0", v)
		} else {
			c.FileRetention = d
		}
	}
	if v := getenv("CONVERT_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < 10*time.Second || d > 30*time.Minute {
			return c, fmt.Errorf("CONVERT_TIMEOUT: %q must be a duration between 10s and 30m", v)
		}
		c.ConvertTimeout = d
	}
	for _, v := range []struct {
		key string
		dst *[]netip.Prefix
	}{{"TRUSTED_NETWORKS", &c.TrustedNetworks}, {"TRUSTED_PROXIES", &c.TrustedProxies}} {
		if *v.dst, err = clientip.ParsePrefixes(getenv(v.key)); err != nil {
			return c, fmt.Errorf("%s: %w", v.key, err)
		}
	}
	c.TrustedNetworksUser = getenv("TRUSTED_NETWORKS_USER")
	c.TLSCertFile, c.TLSKeyFile = getenv("TLS_CERT_FILE"), getenv("TLS_KEY_FILE")
	if (c.TLSCertFile == "") != (c.TLSKeyFile == "") {
		return c, fmt.Errorf("TLS_CERT_FILE and TLS_KEY_FILE must be set together")
	}
	if v := getenv("LOG_LEVEL"); v != "" {
		if err := c.LogLevel.UnmarshalText([]byte(v)); err != nil {
			return c, fmt.Errorf("LOG_LEVEL: %q must be debug, info, warn or error", v)
		}
	}
	return c, nil
}
