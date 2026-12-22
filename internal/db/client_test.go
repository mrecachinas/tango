package db

import (
	"strings"
	"testing"

	"github.com/mrecachinas/tango/internal/config"
)

func TestClientOptionsAuth(t *testing.T) {
	const pw = `p@s:s/w%rd`
	for _, tc := range []struct {
		name               string
		cfg                config.Config
		user, pass, source string
		label              string
	}{
		{"defaults to admin", config.Config{MongoURL: "h", MongoPort: 1, MongoUser: "u", MongoPassword: pw}, "u", pw, "admin", "h:1"},
		{"default database is the auth source", config.Config{MongoURL: "h", MongoPort: 1, MongoDB: "app", MongoUser: "u", MongoPassword: pw}, "u", pw, "app", "h:1"},
		{"explicit auth source wins", config.Config{MongoURL: "h", MongoPort: 1, MongoDB: "app", AuthSource: "corp", MongoUser: "u", MongoPassword: pw}, "u", pw, "corp", "h:1"},
		{"URI authSource is kept", config.Config{URI: "mongodb://h1,h2/app?authSource=corp", MongoUser: "u", MongoPassword: pw}, "u", pw, "corp", "h1,h2"},
		{"URI database", config.Config{URI: "mongodb://h/app", MongoUser: "u", MongoPassword: pw}, "u", pw, "app", "h"},
		{"-d leaves a URI's auth source alone", config.Config{URI: "mongodb://h", MongoDB: "app", MongoUser: "u", MongoPassword: pw}, "u", pw, "admin", "h"},
		{"flags replace URI credentials", config.Config{URI: "mongodb://x:y@h/?authSource=corp", MongoUser: "u", MongoPassword: pw}, "u", pw, "corp", "h"},
		{"URI credentials are kept", config.Config{URI: "mongodb://x:y@h", AuthSource: "corp"}, "x", "y", "corp", "h"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts, label := ClientOptions(tc.cfg)
			if err := opts.Validate(); err != nil {
				t.Fatal(err)
			}
			a := opts.Auth
			if a == nil || a.Username != tc.user || a.Password != tc.pass || a.AuthSource != tc.source {
				t.Errorf("auth = %+v", a)
			}
			if label != tc.label {
				t.Errorf("label = %q, want %q", label, tc.label)
			}
		})
	}
	if opts, _ := ClientOptions(config.Config{URI: "mongodb://h/app", AuthSource: "corp"}); opts.Auth != nil {
		t.Errorf("auth requested without credentials: %+v", opts.Auth)
	}
	for _, uri := range []string{"localhost:27017", "mongodb://h:port:x/"} {
		opts, _ := ClientOptions(config.Config{URI: uri, MongoUser: "u", MongoPassword: "hunter2"})
		if err := opts.Validate(); err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: err = %v", uri, err)
		}
	}
}
