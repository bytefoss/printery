package ipp

import (
	"context"
	"fmt"
	"strings"
)

// ProbeHost finds a working IPP URI for a bare host, trying ipps, ipp, then ipp on port 631.
// A host that is already an ipp:// or ipps:// URI is tried as-is.
func ProbeHost(ctx context.Context, host string, query func(context.Context, string) (Capabilities, error)) (string, Capabilities, error) {
	candidates := []string{"ipps://" + host + "/ipp/print", "ipp://" + host + "/ipp/print", "ipp://" + host + ":631/ipp/print"}
	if strings.HasPrefix(host, "ipp://") || strings.HasPrefix(host, "ipps://") {
		candidates = []string{host}
	}
	var last error
	for _, uri := range candidates {
		caps, err := query(ctx, uri)
		if err == nil {
			return uri, caps, nil
		}
		last = err
	}
	return "", Capabilities{}, fmt.Errorf("%w: %s: %v", ErrUnreachable, host, last)
}
