package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestInside(t *testing.T) {
	for _, c := range []struct {
		x, y float64
		want bool
	}{
		{100, 180, true},      // page
		{53, 25, false},       // rounded corner
		{200, 28, true},       // corner dot, radius < 30
		{204 - 39, 25, false}, // first gap, 30 to 48
		{204 - 63, 25, true},  // ring, 48 to 78
		{204 - 88, 25, false}, // second gap, 78 to 98
		{40, 128, false}, {210, 128, false},
	} {
		require.Equal(t, c.want, inside(c.x, c.y), "%v,%v", c.x, c.y)
	}
}
