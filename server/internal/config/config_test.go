package config

import (
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestLoad(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantErr string
		check   func(*testing.T, Config)
	}{
		{name: "defaults", env: map[string]string{"APP_ORIGIN": "https://plan.example.com"}, check: func(t *testing.T, c Config) {
			if c.ListenAddr != "127.0.0.1:8080" || c.DBPath != "./planserver.db" || c.RPID != "plan.example.com" || c.RPName != "Programme Plan" ||
				c.MaxBlobBytes != 5242880 || c.TrustProxy || c.SessionIdle != 168*time.Hour || c.SessionMax != 720*time.Hour {
				t.Errorf("unexpected defaults: %+v", c)
			}
		}},
		{name: "origin required", env: map[string]string{}, wantErr: "APP_ORIGIN is required"},
		{name: "http refused", env: map[string]string{"APP_ORIGIN": "http://plan.example.com"}, wantErr: "must be https"},
		{name: "http localhost ok", env: map[string]string{"APP_ORIGIN": "http://localhost:8000"}, check: func(t *testing.T, c Config) {
			if c.AppOrigin != "http://localhost:8000" || c.RPID != "localhost" {
				t.Errorf("%+v", c)
			}
		}},
		{name: "origin with path", env: map[string]string{"APP_ORIGIN": "https://a.example.com/app"}, wantErr: "only scheme://host"},
		{name: "trailing slash trimmed", env: map[string]string{"APP_ORIGIN": "https://a.example.com/"}, check: func(t *testing.T, c Config) {
			if c.AppOrigin != "https://a.example.com" {
				t.Error(c.AppOrigin)
			}
		}},
		{name: "rp id override", env: map[string]string{"APP_ORIGIN": "https://a.example.com", "RP_ID": "example.com"}, check: func(t *testing.T, c Config) {
			if c.RPID != "example.com" {
				t.Error(c.RPID)
			}
		}},
		{name: "bad listen", env: map[string]string{"APP_ORIGIN": "https://a.example.com", "LISTEN_ADDR": "nope"}, wantErr: "LISTEN_ADDR"},
		{name: "bad blob size", env: map[string]string{"APP_ORIGIN": "https://a.example.com", "MAX_BLOB_BYTES": "12"}, wantErr: "MAX_BLOB_BYTES"},
		{name: "bad bool", env: map[string]string{"APP_ORIGIN": "https://a.example.com", "TRUST_PROXY": "maybe"}, wantErr: "TRUST_PROXY"},
		{name: "idle longer than max", env: map[string]string{"APP_ORIGIN": "https://a.example.com", "SESSION_IDLE": "100h", "SESSION_MAX": "10h"}, wantErr: "SESSION_IDLE"},
		{name: "all problems reported", env: map[string]string{"LISTEN_ADDR": "x", "SESSION_MAX": "soon"}, wantErr: "SESSION_MAX"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := Load(env(tc.env))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("want error containing %q, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			tc.check(t, c)
		})
	}
}

func TestCORSOrigins(t *testing.T) {
	base := map[string]string{"APP_ORIGIN": "https://plan.example.com"}
	with := func(v string) map[string]string {
		m := map[string]string{"CORS_ORIGINS": v}
		for k, x := range base {
			m[k] = x
		}
		return m
	}
	c, err := Load(env(with(" null, http://localhost:8000/ ,https://Other.example.com ")))
	_ = c
	if err == nil {
		t.Fatal("a trailing slash is a path and should be refused")
	}
	c, err = Load(env(with("null, file://, http://localhost:8000 ,https://other.example.com")))
	if err != nil || strings.Join(c.CORSOrigins, "|") != "null|file://|http://localhost:8000|https://other.example.com" {
		t.Fatalf("%v %v", c.CORSOrigins, err)
	}
	if c, _ := Load(env(base)); len(c.CORSOrigins) != 0 {
		t.Error("CORS is on by default")
	}
	for _, bad := range []string{"*", "https://*.example.com", "ftp://x.example.com", "plan.example.com", "https://x.example.com/path", "https://u:p@x.example.com"} {
		if _, err := Load(env(with(bad))); err == nil || !strings.Contains(err.Error(), "CORS_ORIGINS") {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
}
