// Package ratelimit slows down repeated failures (wrong passwords, bad tokens) with an escalating lockout.
//
// It counts failures per key. Once a key has Max failures inside Window it is blocked for Base, and each
// further failure doubles the block up to MaxBlock. Successes can reset a key. State is in memory only, so a
// restart clears it, and its size is capped.
package ratelimit

import (
	"sync"
	"time"
)

// Policy sets how strict one Limiter is.
type Policy struct {
	Max      int           // failures allowed inside Window before blocking
	Window   time.Duration // failures older than this are forgotten
	Base     time.Duration // first block length
	MaxBlock time.Duration // the longest a block can grow to
	MaxKeys  int           // memory cap; the least recently failed key is dropped when full
}

type entry struct {
	fails   int
	last    time.Time
	blocked time.Time
}

// Limiter tracks failures per key. It is safe for concurrent use.
type Limiter struct {
	p   Policy
	now func() time.Time
	mu  sync.Mutex
	m   map[string]*entry
}

func New(p Policy) *Limiter {
	if p.MaxKeys <= 0 {
		p.MaxKeys = 10000
	}
	return &Limiter{p: p, now: time.Now, m: map[string]*entry{}}
}

// SetClock replaces the time source (for tests).
func (l *Limiter) SetClock(now func() time.Time) { l.mu.Lock(); l.now = now; l.mu.Unlock() }

// Blocked reports whether key is locked out and for how much longer.
func (l *Limiter) Blocked(key string) (time.Duration, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.m[key]
	if e == nil {
		return 0, false
	}
	now := l.now()
	if d := e.blocked.Sub(now); d > 0 {
		return d, true
	}
	if now.Sub(e.last) > l.p.Window {
		delete(l.m, key)
	}
	return 0, false
}

// Fail records a failure for key and returns the block now in force, if any.
func (l *Limiter) Fail(key string) (time.Duration, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	e := l.m[key]
	if e != nil && now.Sub(e.last) > l.p.Window && !now.Before(e.blocked) {
		delete(l.m, key)
		e = nil
	}
	if e == nil {
		if len(l.m) >= l.p.MaxKeys {
			l.evict(now)
		}
		e = &entry{}
		l.m[key] = e
	}
	e.fails++
	e.last = now
	if e.fails < l.p.Max {
		return 0, false
	}
	d := l.p.Base
	for i := l.p.Max; i < e.fails && d < l.p.MaxBlock; i++ {
		d *= 2
	}
	if d > l.p.MaxBlock {
		d = l.p.MaxBlock
	}
	e.blocked = now.Add(d)
	return d, true
}

// Reset forgets key, for example after a successful login.
func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	delete(l.m, key)
	l.mu.Unlock()
}

// evict makes room: expired entries first, then the least recently failed one.
func (l *Limiter) evict(now time.Time) {
	var oldest string
	var oldestAt time.Time
	for k, e := range l.m {
		if now.Sub(e.last) > l.p.Window && !now.Before(e.blocked) {
			delete(l.m, k)
			continue
		}
		if oldest == "" || e.last.Before(oldestAt) {
			oldest, oldestAt = k, e.last
		}
	}
	if len(l.m) >= l.p.MaxKeys && oldest != "" {
		delete(l.m, oldest)
	}
}

// Len is the number of tracked keys (for tests).
func (l *Limiter) Len() int { l.mu.Lock(); defer l.mu.Unlock(); return len(l.m) }
