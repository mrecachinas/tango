package db

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"go.mongodb.org/mongo-driver/mongo/readpref"

	"github.com/mrecachinas/tango/internal/config"
	"github.com/mrecachinas/tango/internal/state"
)

// ClientOptions builds driver options from cfg. A URI, when set, takes
// precedence over host/port/db; an explicit user/password replaces the URI's.
func ClientOptions(cfg config.Config) (*options.ClientOptions, string) {
	uri, label := cfg.URI, redactedHosts(cfg.URI)
	if uri == "" {
		label = net.JoinHostPort(cfg.MongoURL, strconv.Itoa(cfg.MongoPort))
		uri = "mongodb://" + label
		if cfg.MongoDB != "" {
			uri += "/" + url.PathEscape(cfg.MongoDB)
		}
	}
	if cfg.MongoUser != "" {
		uri = withCredentials(uri, cfg.MongoUser, cfg.MongoPassword)
	}
	opts := options.Client().SetAppName("tango").ApplyURI(uri)
	if cfg.AuthSource != "" && opts.Auth != nil {
		opts.Auth.AuthSource = cfg.AuthSource
	}
	return opts, label
}

// withCredentials puts user and password into uri before the driver parses
// it, so the driver picks the auth source by its usual rules: the authSource
// option (from the URI or the SRV record), then the URI's database, then admin.
func withCredentials(uri, user, password string) string {
	scheme, rest, ok := strings.Cut(uri, "://")
	if !ok {
		return uri // not a connection string; the driver reports why
	}
	info := url.User(user)
	if password != "" {
		info = url.UserPassword(user, password)
	}
	hosts, tail := rest, ""
	if i := strings.IndexAny(rest, "/?"); i >= 0 {
		hosts, tail = rest[:i], rest[i:]
	}
	hosts = hosts[strings.LastIndex(hosts, "@")+1:]
	return scheme + "://" + info.String() + "@" + hosts + tail
}

// redactedHosts returns the host part of a connection string without credentials.
func redactedHosts(uri string) string {
	rest := uri
	if i := strings.Index(rest, "://"); i >= 0 {
		rest = rest[i+3:]
	}
	if i := strings.IndexAny(rest, "/?"); i >= 0 {
		rest = rest[:i]
	}
	if i := strings.LastIndex(rest, "@"); i >= 0 {
		rest = rest[i+1:]
	}
	return rest
}

// Connect connects and verifies the server is reachable within timeout.
func Connect(cfg config.Config, timeout time.Duration) (*mongo.Client, string, error) {
	opts, label := ClientOptions(cfg)
	opts.SetServerSelectionTimeout(timeout)
	if err := opts.Validate(); err != nil {
		return nil, label, fmt.Errorf("invalid connection settings: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	client, err := mongo.Connect(ctx, opts)
	if err != nil {
		return nil, label, err
	}
	if err := client.Ping(ctx, readpref.Nearest()); err != nil {
		_ = client.Disconnect(context.Background())
		return nil, label, fmt.Errorf("cannot reach %s: %w", label, err)
	}
	return client, label, nil
}

// DetectPrivileges reads the connected user's privileges. On failure it
// fails closed (no write privileges) and returns the error.
func DetectPrivileges(client *mongo.Client) (*state.Privileges, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var status bson.M
	err := client.Database("admin").RunCommand(ctx, bson.D{
		{Key: "connectionStatus", Value: 1},
		{Key: "showPrivileges", Value: true},
	}).Decode(&status)
	if err != nil {
		return &state.Privileges{}, err
	}
	return state.ParsePrivileges(status), nil
}
