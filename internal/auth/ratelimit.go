package auth

import (
	"sync"
	"time"
)

const (
	freeFailures = 5
	maxLockout   = 15 * time.Minute
	forgetAfter  = time.Hour // a quiet key drops its failure count after this
)

type entry struct {
	fails    int
	inflight int // attempts between Begin and Fail/Reset/Release
	lastFail time.Time
	until    time.Time
}

// Limiter implements the login backoff: the first 5 failures per key are free, each
// further one doubles a lockout that starts at 1s and is capped at 15min.
type Limiter struct {
	mu        sync.Mutex
	m         map[string]*entry
	lastSweep time.Time
}

func NewLimiter() *Limiter { return &Limiter{m: map[string]*entry{}} }

// sweep drops entries that are idle, unlocked and quiet. Caller holds mu.
func (l *Limiter) sweep(now time.Time) {
	if now.Sub(l.lastSweep) < time.Minute {
		return
	}
	l.lastSweep = now
	for k, e := range l.m {
		if e.inflight == 0 && !e.until.After(now) && now.Sub(e.lastFail) >= forgetAfter {
			delete(l.m, k)
		}
	}
}

// Check returns how long the key is still locked out (0 = allowed).
func (l *Limiter) Check(key string, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweep(now)
	if e := l.m[key]; e != nil && e.until.After(now) {
		return e.until.Sub(now)
	}
	return 0
}

// Begin atomically checks the lockout and reserves an attempt slot, so concurrent
// requests cannot all pass before the first failure is recorded. It returns 0 when
// the attempt may proceed (the caller must then call Fail, Reset or Release), else
// how long to wait. Below the free-failure threshold only the remaining free
// attempts may run at once; at or past it, one at a time.
func (l *Limiter) Begin(key string, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweep(now)
	e := l.m[key]
	if e == nil {
		e = &entry{}
		l.m[key] = e
	}
	if e.until.After(now) {
		return e.until.Sub(now)
	}
	if e.inflight >= max(1, freeFailures-e.fails) {
		return time.Second
	}
	e.inflight++
	return 0
}

// Release frees a slot taken by Begin without recording an outcome.
func (l *Limiter) Release(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e := l.m[key]; e != nil && e.inflight > 0 {
		e.inflight--
	}
}

func (l *Limiter) Fail(key string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweep(now)
	e := l.m[key]
	if e == nil {
		e = &entry{}
		l.m[key] = e
	}
	if e.inflight > 0 {
		e.inflight--
	}
	e.fails++
	e.lastFail = now
	if e.fails > freeFailures {
		d := maxLockout
		if n := e.fails - freeFailures - 1; n < 20 {
			d = min(time.Second<<n, maxLockout)
		}
		e.until = now.Add(d)
	}
}

func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.m, key)
}
