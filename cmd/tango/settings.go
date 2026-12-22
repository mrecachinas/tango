package main

import (
	"github.com/mrecachinas/tango/internal/config"
)

// resolveSettings fills in cfg, which holds the flag values and defaults, from
// the environment and an optional profile. The order is flag > environment >
// profile > default. changed reports whether a flag was given.
func resolveSettings(cfg config.Config, profile *config.Config, changed func(string) bool, getenv func(string) string) config.Config {
	if profile != nil {
		set := func(flagName string, dst *string, v string) {
			if !changed(flagName) && v != "" {
				*dst = v
			}
		}
		set("uri", &cfg.URI, profile.URI)
		set("mongo-host", &cfg.MongoURL, profile.MongoURL)
		set("mongo-db", &cfg.MongoDB, profile.MongoDB)
		set("mongo-user", &cfg.MongoUser, profile.MongoUser)
		set("mongo-password", &cfg.MongoPassword, profile.MongoPassword)
		set("auth-source", &cfg.AuthSource, profile.AuthSource)
		cfg.Theme = profile.Theme
		if !changed("mongo-port") && profile.MongoPort != 0 {
			cfg.MongoPort = profile.MongoPort
		}
		if !changed("refresh-rate") && profile.RefreshRate != 0 {
			cfg.RefreshRate = profile.RefreshRate
		}
	}
	if v := getenv("TANGO_MONGO_URI"); v != "" && !changed("uri") {
		cfg.URI = v
	}
	if v := getenv("TANGO_MONGO_PASSWORD"); v != "" && !changed("mongo-password") {
		cfg.MongoPassword = v
	}
	// A URI and host/port both name the server, so an explicit host or port
	// must beat a URI that came from the environment or a profile.
	if !changed("uri") && (changed("mongo-host") || changed("mongo-port")) {
		cfg.URI = ""
	}
	return cfg
}

// startNamespace picks what to open first: the last session's collection,
// unless a different default database was asked for.
func startNamespace(defaultDB, lastDB, lastColl string) (db, coll string) {
	if defaultDB != "" && defaultDB != lastDB {
		return defaultDB, ""
	}
	return lastDB, lastColl
}
