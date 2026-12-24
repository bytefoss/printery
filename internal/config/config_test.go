package config

import (
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadDefaults(t *testing.T) {
	c, err := Load(func(string) string { return "" })
	require.NoError(t, err)
	assert.Equal(t, 8080, c.Port)
	assert.Equal(t, "/data", c.DataDir)
	assert.Equal(t, int64(50<<20), c.MaxUploadBytes)
	assert.Equal(t, 24*time.Hour, c.FileRetention)
	assert.Equal(t, 30*24*time.Hour, c.SessionTTL)
	assert.Equal(t, "/run/cups/cups.sock", c.CupsServer)
	assert.Equal(t, slog.LevelInfo, c.LogLevel)
}

func TestTrustAndTLSVars(t *testing.T) {
	c, err := Load(env(map[string]string{
		"TRUSTED_NETWORKS": "192.168.1.0/24", "TRUSTED_PROXIES": "127.0.0.1",
		"TRUSTED_NETWORKS_USER": "kids", "TLS_CERT_FILE": "/c.pem", "TLS_KEY_FILE": "/k.pem",
	}))
	require.NoError(t, err)
	assert.Equal(t, "192.168.1.0/24", c.TrustedNetworks[0].String())
	assert.Equal(t, "127.0.0.1/32", c.TrustedProxies[0].String())
	assert.Equal(t, "kids", c.TrustedNetworksUser)
	assert.Equal(t, "/c.pem", c.TLSCertFile)
	assert.Equal(t, "/k.pem", c.TLSKeyFile)

	_, err = Load(env(map[string]string{"TRUSTED_PROXIES": "nope"}))
	assert.ErrorContains(t, err, "TRUSTED_PROXIES: ")
	_, err = Load(env(map[string]string{"TRUSTED_NETWORKS": "1.2.3.4/99"}))
	assert.ErrorContains(t, err, "TRUSTED_NETWORKS: ")
	_, err = Load(env(map[string]string{"TLS_CERT_FILE": "/c.pem"}))
	assert.EqualError(t, err, "TLS_CERT_FILE and TLS_KEY_FILE must be set together")
}

func TestLoadOverrides(t *testing.T) {
	c, err := Load(env(map[string]string{
		"PORT": "9000", "DATA_DIR": "/x", "MAX_UPLOAD_MB": "2", "FILE_RETENTION": "90m",
		"SESSION_DAYS": "7", "CUPS_SERVER": "/s.sock", "LOG_LEVEL": "debug",
	}))
	require.NoError(t, err)
	assert.Equal(t, 9000, c.Port)
	assert.Equal(t, "/x", c.DataDir)
	assert.Equal(t, int64(2<<20), c.MaxUploadBytes)
	assert.Equal(t, 90*time.Minute, c.FileRetention)
	assert.Equal(t, 7*24*time.Hour, c.SessionTTL)
	assert.Equal(t, "/s.sock", c.CupsServer)
	assert.Equal(t, slog.LevelDebug, c.LogLevel)
}

func TestLoadRetentionZero(t *testing.T) {
	c, err := Load(env(map[string]string{"FILE_RETENTION": "0"}))
	require.NoError(t, err)
	assert.Equal(t, time.Duration(0), c.FileRetention)
}

func TestLoadRejectsBad(t *testing.T) {
	for _, tc := range []struct{ name, val string }{
		{"PORT", "abc"}, {"PORT", "70000"}, {"MAX_UPLOAD_MB", "-1"}, {"MAX_UPLOAD_MB", "0"},
		{"FILE_RETENTION", "soon"}, {"FILE_RETENTION", "-1h"}, {"SESSION_DAYS", "0"}, {"LOG_LEVEL", "loud"},
	} {
		_, err := Load(env(map[string]string{tc.name: tc.val}))
		require.Error(t, err, "%s=%s", tc.name, tc.val)
		assert.Contains(t, err.Error(), tc.name)
	}
}

func TestConvertTimeoutVar(t *testing.T) {
	c, err := Load(env(nil))
	require.NoError(t, err)
	assert.Equal(t, 120*time.Second, c.ConvertTimeout)
	c, err = Load(env(map[string]string{"CONVERT_TIMEOUT": "90s"}))
	require.NoError(t, err)
	assert.Equal(t, 90*time.Second, c.ConvertTimeout)
	for _, v := range []string{"5s", "1h", "soon"} {
		_, err = Load(env(map[string]string{"CONVERT_TIMEOUT": v}))
		require.EqualError(t, err, `CONVERT_TIMEOUT: "`+v+`" must be a duration between 10s and 30m`)
	}
}

func TestCupsPort(t *testing.T) {
	c, err := Load(env(nil))
	require.NoError(t, err)
	assert.Equal(t, 631, c.CupsPort)
	c, err = Load(env(map[string]string{"PORT": "631", "CUPS_PORT": "6310"}))
	require.NoError(t, err)
	assert.Equal(t, 6310, c.CupsPort)
	for _, v := range []string{"0", "70000"} {
		_, err = Load(env(map[string]string{"CUPS_PORT": v}))
		assert.ErrorContains(t, err, "CUPS_PORT: ")
	}
	_, err = Load(env(map[string]string{"PORT": "631"}))
	assert.EqualError(t, err, "CUPS_PORT: must differ from PORT")
}
