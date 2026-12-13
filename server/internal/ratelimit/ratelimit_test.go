package ratelimit

import (
	"testing"
	"time"
)

type clk struct{ t time.Time }

func (c *clk) now() time.Time { return c.t }

func newL(p Policy) (*Limiter, *clk) {
	c := &clk{time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}
	l := New(p)
	l.SetClock(c.now)
	return l, c
}

var pol = Policy{Max: 3, Window: time.Minute, Base: 10 * time.Second, MaxBlock: time.Minute}

func TestBlocksAfterMax(t *testing.T) {
	l, _ := newL(pol)
	for i := 0; i < 2; i++ {
		if _, b := l.Fail("k"); b {
			t.Fatalf("blocked after %d failures", i+1)
		}
	}
	d, b := l.Fail("k")
	if !b || d != 10*time.Second {
		t.Fatalf("third failure: %v %v", d, b)
	}
	if d, b := l.Blocked("k"); !b || d != 10*time.Second {
		t.Errorf("Blocked = %v %v", d, b)
	}
	if _, b := l.Blocked("other"); b {
		t.Error("another key is blocked")
	}
}

func TestBlockEndsAndEscalates(t *testing.T) {
	l, c := newL(pol)
	for i := 0; i < 3; i++ {
		l.Fail("k")
	}
	c.t = c.t.Add(11 * time.Second)
	if _, b := l.Blocked("k"); b {
		t.Fatal("still blocked after the block ended")
	}
	if d, _ := l.Fail("k"); d != 20*time.Second {
		t.Errorf("second block = %v, want 20s", d)
	}
	c.t = c.t.Add(21 * time.Second)
	if d, _ := l.Fail("k"); d != 40*time.Second {
		t.Errorf("third block = %v, want 40s", d)
	}
	c.t = c.t.Add(41 * time.Second)
	if d, _ := l.Fail("k"); d != time.Minute {
		t.Errorf("block should cap at MaxBlock, got %v", d)
	}
}

func TestForgetsOldFailures(t *testing.T) {
	l, c := newL(pol)
	l.Fail("k")
	l.Fail("k")
	c.t = c.t.Add(2 * time.Minute)
	if _, b := l.Fail("k"); b {
		t.Error("old failures counted")
	}
	if _, b := l.Fail("k"); b {
		t.Error("blocked at 2 fresh failures")
	}
}

func TestReset(t *testing.T) {
	l, _ := newL(pol)
	for i := 0; i < 3; i++ {
		l.Fail("k")
	}
	l.Reset("k")
	if _, b := l.Blocked("k"); b {
		t.Error("blocked after reset")
	}
}

func TestMemoryIsCapped(t *testing.T) {
	p := pol
	p.MaxKeys = 5
	l, c := newL(p)
	for i := 0; i < 50; i++ {
		c.t = c.t.Add(time.Millisecond)
		l.Fail(string(rune('a' + i)))
	}
	if l.Len() > 5 {
		t.Errorf("tracking %d keys, cap is 5", l.Len())
	}
}
