// Package config reads and validates the server's environment configuration.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	ListenAddr   string
	DBPath       string
	AppOrigin    string   // scheme://host[:port], no trailing slash
	CORSOrigins  []string // other origins allowed to call the API with a bearer token; "null" and "file://" mean pages opened from a file
	RPID         string
	RPName       string
	MaxBlobBytes int64
	TrustProxy   bool
	SessionIdle  time.Duration
	SessionMax   time.Duration
}

// Load builds a Config from getenv (os.Getenv in production) and reports every problem at once.
func Load(getenv func(string) string) (Config, error) {
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	str := func(key, def string) string {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			return v
		}
		return def
	}

	c := Config{
		ListenAddr: str("LISTEN_ADDR", "127.0.0.1:8080"),
		DBPath:     str("DB_PATH", "./planserver.db"),
		RPName:     str("RP_NAME", "Programme Plan"),
	}
	if _, _, err := net.SplitHostPort(c.ListenAddr); err != nil {
		bad("LISTEN_ADDR %q is not host:port", c.ListenAddr)
	}

	origin := str("APP_ORIGIN", "")
	switch {
	case origin == "":
		bad("APP_ORIGIN is required, for example https://plan.example.com")
	default:
		u, err := url.Parse(origin)
		switch {
		case err != nil || u.Host == "" || u.Hostname() == "":
			bad("APP_ORIGIN %q is not a URL with a host", origin)
		case u.Scheme != "https" && !(u.Scheme == "http" && isLoopback(u.Hostname())):
			bad("APP_ORIGIN must be https (http is allowed only for localhost)")
		case (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.User != nil:
			bad("APP_ORIGIN must be only scheme://host[:port]")
		default:
			c.AppOrigin = u.Scheme + "://" + u.Host
			c.RPID = str("RP_ID", u.Hostname())
		}
	}

	for _, o := range strings.Split(getenv("CORS_ORIGINS"), ",") {
		if o = strings.TrimSpace(o); o == "" {
			continue
		}
		if o == "null" || o == "file://" { // what browsers send as Origin for a page opened from a file
			c.CORSOrigins = append(c.CORSOrigins, o)
			continue
		}
		u, err := url.Parse(o)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || strings.ContainsAny(u.Host, "*?") || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			bad("CORS_ORIGINS entry %q must be null, file:// or scheme://host[:port] (no wildcards, no path)", o)
			continue
		}
		c.CORSOrigins = append(c.CORSOrigins, u.Scheme+"://"+u.Host)
	}

	c.MaxBlobBytes = 5 << 20
	if v := str("MAX_BLOB_BYTES", ""); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1024 || n > 256<<20 {
			bad("MAX_BLOB_BYTES must be a whole number from 1024 to 268435456")
		} else {
			c.MaxBlobBytes = n
		}
	}
	if v := str("TRUST_PROXY", ""); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			bad("TRUST_PROXY must be true or false")
		}
		c.TrustProxy = b
	}
	dur := func(key, def string) time.Duration {
		d, err := time.ParseDuration(str(key, def))
		if err != nil || d < time.Minute {
			bad("%s must be a duration of at least 1m, such as 168h", key)
			return 0
		}
		return d
	}
	c.SessionIdle = dur("SESSION_IDLE", "168h")
	c.SessionMax = dur("SESSION_MAX", "720h")
	if c.SessionIdle > 0 && c.SessionMax > 0 && c.SessionIdle > c.SessionMax {
		bad("SESSION_IDLE must not be longer than SESSION_MAX")
	}

	if err := errors.Join(errs...); err != nil {
		return Config{}, err
	}
	return c, nil
}

func isLoopback(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
