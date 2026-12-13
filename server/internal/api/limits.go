package api

import (
	"time"

	"github.com/newtovaux/planserver/internal/ratelimit"
)

// Limits holds the failure throttles.
//
// Failed logins are counted three ways, so no single trick gets round them:
//   - Pair: one address trying one account. Strict, and it only locks that address out of that account.
//   - IP: one address trying many accounts (password spraying).
//   - Acct: many addresses trying one account (a botnet). Loose, because it also locks the real owner out
//     for as long as it is blocked.
//
// Keys use a hash of the email whether or not the account exists, so a lockout reveals nothing about accounts.
// Token counts failed bearer tokens per address.
type Limits struct {
	Pair, IP, Acct, Token *ratelimit.Limiter
	Login                 *ratelimit.Limiter // alias of Pair, for resetting after success
}

func NewLimits() Limits {
	pair := ratelimit.New(ratelimit.Policy{Max: 5, Window: 15 * time.Minute, Base: 30 * time.Second, MaxBlock: 15 * time.Minute})
	return Limits{
		Pair:  pair,
		Login: pair,
		IP:    ratelimit.New(ratelimit.Policy{Max: 20, Window: 15 * time.Minute, Base: 30 * time.Second, MaxBlock: 15 * time.Minute}),
		Acct:  ratelimit.New(ratelimit.Policy{Max: 50, Window: time.Hour, Base: time.Minute, MaxBlock: 30 * time.Minute}),
		Token: ratelimit.New(ratelimit.Policy{Max: 20, Window: 5 * time.Minute, Base: 30 * time.Second, MaxBlock: 15 * time.Minute}),
	}
}

// SetClock re-clocks every limiter (for tests).
func (l Limits) SetClock(now func() time.Time) {
	for _, x := range []*ratelimit.Limiter{l.Pair, l.IP, l.Acct, l.Token} {
		x.SetClock(now)
	}
}

type loginKeys struct{ ip, pair, acct string }

// loginBlocked returns the longest wait among the limiters that are blocking this attempt.
func (l Limits) loginBlocked(k loginKeys) (time.Duration, bool) {
	var wait time.Duration
	var blocked bool
	for _, c := range []struct {
		l   *ratelimit.Limiter
		key string
	}{{l.Pair, k.pair}, {l.IP, k.ip}, {l.Acct, k.acct}} {
		if d, b := c.l.Blocked(c.key); b {
			blocked = true
			if d > wait {
				wait = d
			}
		}
	}
	return wait, blocked
}

// loginFailed records a failure on all three and reports whether any of them now blocks.
func (l Limits) loginFailed(k loginKeys) (time.Duration, bool) {
	var wait time.Duration
	var blocked bool
	for _, c := range []struct {
		l   *ratelimit.Limiter
		key string
	}{{l.Pair, k.pair}, {l.IP, k.ip}, {l.Acct, k.acct}} {
		if d, b := c.l.Fail(c.key); b {
			blocked = true
			if d > wait {
				wait = d
			}
		}
	}
	return wait, blocked
}
