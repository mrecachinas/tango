package main

import (
	"testing"

	"github.com/mrecachinas/tango/internal/config"
)

func TestResolveSettingsPrecedence(t *testing.T) {
	const flagURI, envURI, profileURI = "mongodb://flag", "mongodb://env", "mongodb://profile"
	withURI := &config.Config{URI: profileURI, MongoUser: "profile-user", MongoPassword: "profile-pw"}
	withHost := &config.Config{MongoURL: "profile-host", MongoPort: 1}
	for _, tc := range []struct {
		name                string
		flags               map[string]string
		env                 string
		profile             *config.Config
		wantURI, wantServer string
	}{
		{name: "defaults", wantServer: "localhost"},
		{name: "profile URI", profile: withURI, wantURI: profileURI, wantServer: "localhost"},
		{name: "env URI beats profile URI", env: envURI, profile: withURI, wantURI: envURI, wantServer: "localhost"},
		{name: "env URI beats profile host", env: envURI, profile: withHost, wantURI: envURI, wantServer: "profile-host"},
		{name: "--uri beats everything", flags: map[string]string{"uri": flagURI, "mongo-host": "flag-host"}, env: envURI, profile: withURI, wantURI: flagURI, wantServer: "flag-host"},
		{name: "--mongo-host beats env URI", flags: map[string]string{"mongo-host": "flag-host"}, env: envURI, wantServer: "flag-host"},
		{name: "--mongo-host beats profile URI", flags: map[string]string{"mongo-host": "flag-host"}, profile: withURI, wantServer: "flag-host"},
		{name: "--mongo-port keeps profile host", flags: map[string]string{"mongo-port": ""}, env: envURI, profile: withHost, wantServer: "profile-host"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Config{MongoURL: "localhost", MongoPort: 27017, URI: tc.flags["uri"]}
			if h := tc.flags["mongo-host"]; h != "" {
				cfg.MongoURL = h
			}
			changed := func(name string) bool { _, ok := tc.flags[name]; return ok }
			getenv := func(name string) string {
				if name == "TANGO_MONGO_URI" {
					return tc.env
				}
				return ""
			}
			got := resolveSettings(cfg, tc.profile, changed, getenv)
			if got.URI != tc.wantURI || got.MongoURL != tc.wantServer {
				t.Errorf("URI=%q host=%q, want %q %q", got.URI, got.MongoURL, tc.wantURI, tc.wantServer)
			}
		})
	}
	env := func(name string) string { return map[string]string{"TANGO_MONGO_PASSWORD": "env-pw"}[name] }
	got := resolveSettings(config.Config{}, withURI, func(string) bool { return false }, env)
	if got.MongoUser != "profile-user" || got.MongoPassword != "env-pw" {
		t.Errorf("credentials = %q %q", got.MongoUser, got.MongoPassword)
	}
}

func TestStartNamespace(t *testing.T) {
	for _, tc := range [][5]string{
		{"", "shop", "orders", "shop", "orders"},
		{"shop", "shop", "orders", "shop", "orders"},
		{"app", "shop", "orders", "app", ""},
	} {
		if db, coll := startNamespace(tc[0], tc[1], tc[2]); db != tc[3] || coll != tc[4] {
			t.Errorf("startNamespace(%q, %q, %q) = %q, %q", tc[0], tc[1], tc[2], db, coll)
		}
	}
}
