package discovery

import (
	"bytes"
	"context"
	"net"
	"os"
	"runtime/pprof"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMergePrefersIPPS(t *testing.T) {
	out := Merge([]Found{
		{Name: "P", Host: "p.local", Port: 631, UUID: "abc", URI: "ipp://p.local:631/ipp/print"},
		{Name: "P", Host: "p.local", Port: 443, UUID: "abc", URI: "ipps://p.local:443/ipp/print", Secure: true},
	})
	require.Len(t, out, 1)
	assert.True(t, out[0].Secure)
	assert.Equal(t, "ipps://p.local:443/ipp/print", out[0].URI)
}

func TestMergeByHostWithoutUUID(t *testing.T) {
	out := Merge([]Found{
		{Name: "B", Host: "1.2.3.4", URI: "ipp://1.2.3.4:631/ipp/print"},
		{Name: "B", Host: "1.2.3.4", URI: "ipps://1.2.3.4:631/ipp/print", Secure: true},
		{Name: "A", Host: "5.6.7.8", URI: "ipp://5.6.7.8:631/ipp/print"},
	})
	require.Len(t, out, 2)
	assert.Equal(t, "A", out[0].Name) // sorted by name
	assert.True(t, out[1].Secure)
}

func TestMergeNormalizesUUID(t *testing.T) {
	out := Merge([]Found{
		{Name: "P", Host: "a", UUID: "urn:uuid:ABC"},
		{Name: "P", Host: "b", UUID: "abc"},
	})
	assert.Len(t, out, 1)
}

func TestURIFromTXT(t *testing.T) {
	f := foundFromEntry("P", "host.local.", []net.IP{net.ParseIP("fe80::1"), net.ParseIP("10.0.0.5")}, 631,
		map[string]string{"rp": "ipp/print", "UUID": "urn:uuid:ABC"}, false)
	assert.Equal(t, "ipp://10.0.0.5:631/ipp/print", f.URI)
	assert.Equal(t, "10.0.0.5", f.Host)
	assert.Equal(t, "urn:uuid:ABC", f.UUID)

	f = foundFromEntry("P", "host.local.", nil, 443, map[string]string{"rp": "/printers/x"}, true)
	assert.Equal(t, "ipps://host.local:443/printers/x", f.URI)

	f = foundFromEntry("P", "h", nil, 0, nil, false)
	assert.Equal(t, "ipp://h:631/ipp/print", f.URI)

	f = foundFromEntry("P", "", []net.IP{net.ParseIP("fe80::1")}, 631, nil, false)
	assert.Equal(t, "ipp://[fe80::1]:631/ipp/print", f.URI)
}

// After Browse, dnssd's reader goroutines must be gone. With a deadline-derived ctx they
// never see context.Canceled and hot-spin on the closed socket. A reader parked on a
// channel send (dnssd bug when a packet lands at shutdown) costs nothing and is tolerated.
func TestBrowseStopsMDNSReaders(t *testing.T) {
	if os.Getenv("PRINTERY_MDNS_TESTS") == "" {
		t.Skip("set PRINTERY_MDNS_TESTS=1 to open real mDNS sockets")
	}
	for name, mk := range map[string]func() (context.Context, context.CancelFunc){
		"background": func() (context.Context, context.CancelFunc) { return context.WithCancel(context.Background()) },
		"parent deadline": func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), 200*time.Millisecond)
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := mk()
			defer cancel()
			if _, err := (DNSSDBrowser{}).Browse(ctx, 300*time.Millisecond); err != nil {
				t.Skipf("mDNS socket unavailable here: %v", err)
			}
			time.Sleep(500 * time.Millisecond)
			var buf bytes.Buffer
			require.NoError(t, pprof.Lookup("goroutine").WriteTo(&buf, 2))
			for _, g := range strings.Split(buf.String(), "\n\n") {
				if strings.Contains(g, "mdnsConn).readInto") {
					require.Contains(t, strings.SplitN(g, "\n", 2)[0], "chan send", "reader still running after Browse:\n%s", g)
				}
			}
		})
	}
}

func TestScanURIFromTXT(t *testing.T) {
	ip := []net.IP{net.ParseIP("10.0.0.5")}
	f := scanFromEntry("MFP", "h.local.", ip, 443, map[string]string{"rs": "/eSCL/", "UUID": "ABC"}, true)
	assert.Equal(t, "https://10.0.0.5:443/eSCL", f.ScanURI)
	assert.Equal(t, "ABC", f.UUID)
	assert.Empty(t, f.URI)
	f = scanFromEntry("MFP", "h.local.", ip, 0, nil, false) // no rs, no port
	assert.Equal(t, "http://10.0.0.5:80/eSCL", f.ScanURI)
}

func TestMergeJoinsScanner(t *testing.T) {
	// same UUID; the https scan record wins, the printer keeps its own name and URI
	out := Merge([]Found{
		{Name: "MFP", Host: "h", UUID: "abc", URI: "ipp://h:631/ipp/print"},
		{Name: "MFP scan", Host: "h", UUID: "urn:uuid:ABC", ScanURI: "http://h:80/eSCL"},
		{Name: "MFP scan", Host: "h", UUID: "abc", ScanURI: "https://h:443/eSCL", Secure: true},
	})
	require.Len(t, out, 1)
	assert.Equal(t, "MFP", out[0].Name)
	assert.Equal(t, "ipp://h:631/ipp/print", out[0].URI)
	assert.Equal(t, "https://h:443/eSCL", out[0].ScanURI)
	assert.False(t, out[0].Secure) // describes the printer record
}

func TestMergeScannerByHost(t *testing.T) {
	scan := Found{Name: "S", Host: "h", UUID: "other", ScanURI: "http://h:80/eSCL"}
	one := Merge([]Found{{Name: "P", Host: "h", UUID: "abc", URI: "ipp://h/a"}, scan})
	require.Len(t, one, 1) // some devices use a second UUID for the scanner
	two := Merge([]Found{{Name: "P", Host: "h", UUID: "a", URI: "ipp://h/a"}, {Name: "Q", Host: "h", UUID: "b", URI: "ipp://h/b"}, scan})
	require.Len(t, two, 3) // a print server: guessing would attach it to the wrong printer
	alone := Merge([]Found{scan})
	require.Equal(t, []Found{scan}, alone)
}
