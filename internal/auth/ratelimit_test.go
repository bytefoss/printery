package auth

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLimiterBackoff(t *testing.T) {
	l := NewLimiter()
	now := time.Unix(1_700_000_000, 0)
	for i := 0; i < 5; i++ {
		l.Fail("k", now)
		require.Zero(t, l.Check("k", now), "failure %d is free", i+1)
	}
	want := time.Second
	for i := 0; i < 20; i++ {
		l.Fail("k", now)
		if want > 15*time.Minute {
			want = 15 * time.Minute
		}
		require.Equal(t, want, l.Check("k", now))
		want *= 2
	}
	require.Equal(t, 15*time.Minute, l.Check("k", now))
	require.Equal(t, 15*time.Minute-time.Second, l.Check("k", now.Add(time.Second)))
	require.Zero(t, l.Check("k", now.Add(15*time.Minute)))
	l.Reset("k")
	require.Zero(t, l.Check("k", now))
	l.Fail("k", now)
	require.Zero(t, l.Check("k", now), "reset clears the failure count")
}

func TestLimiterSweepsStaleEntries(t *testing.T) {
	l := NewLimiter()
	now := time.Unix(1_700_000_000, 0)
	for i := 0; i < 100; i++ {
		l.Fail(string(rune('a'+i%26))+string(rune('a'+i/26)), now)
	}
	l.Check("x", now.Add(48*time.Hour))
	l.mu.Lock()
	defer l.mu.Unlock()
	require.Empty(t, l.m)
}

func TestLimiterBeginAdmitsOneAtThreshold(t *testing.T) {
	l := NewLimiter()
	now := time.Unix(1_700_000_000, 0)
	for i := 0; i < 5; i++ {
		l.Fail("k", now)
	}
	var wg sync.WaitGroup
	var admitted atomic.Int32
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if l.Begin("k", now) == 0 {
				admitted.Add(1)
			}
		}()
	}
	wg.Wait()
	require.EqualValues(t, 1, admitted.Load())
	l.Release("k")
	require.Zero(t, l.Begin("k", now), "slot is free again after Release")
}
