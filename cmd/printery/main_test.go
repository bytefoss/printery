package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bytefoss/printery/internal/auth"
	"github.com/bytefoss/printery/internal/config"
	"github.com/bytefoss/printery/internal/db"
)

func TestHealthcheckTLS(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	srv := httptest.NewTLSServer(ok)
	defer srv.Close()
	require.Equal(t, 0, healthcheckURL(srv.URL+"/healthz", true))
	require.Equal(t, 1, healthcheckURL(srv.URL+"/healthz", false), "plain client can't verify the self-signed test cert")
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "down", 503) }))
	defer plain.Close()
	require.Equal(t, 1, healthcheckURL(plain.URL+"/healthz", false))
}

func TestTrustedNetworkUser(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
	defer d.Close()
	s := &auth.Store{DB: d}
	ctx := context.Background()
	lan := []netip.Prefix{netip.MustParsePrefix("192.168.1.0/24")}

	name, err := trustedNetworkUser(ctx, config.Config{}, s)
	require.NoError(t, err)
	require.Empty(t, name, "no trusted networks = no bypass")

	name, err = trustedNetworkUser(ctx, config.Config{TrustedNetworks: lan, TrustedNetworksUser: "kids"}, s)
	require.NoError(t, err, "a missing account only warns: setup may not have run yet")
	require.Equal(t, "kids", name)

	_, err = s.CreateFirstAdmin(ctx, "admin", "password1")
	require.NoError(t, err)
	_, err = trustedNetworkUser(ctx, config.Config{TrustedNetworks: lan, TrustedNetworksUser: "admin"}, s)
	require.ErrorContains(t, err, "is an admin")

	name, err = trustedNetworkUser(ctx, config.Config{TrustedNetworks: lan}, s)
	require.NoError(t, err)
	require.Equal(t, auth.GuestUsername, name)
}
