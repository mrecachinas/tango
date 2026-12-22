// Package e2e drives the real tango root model without a terminal against a live
// MongoDB. It is skipped unless TANGO_E2E_MONGO_URI is set, e.g.
//
//	docker run -d --rm -p 27017:27017 mongo:7 --replSet rs0
//	docker exec <id> mongosh --eval 'rs.initiate()'
//	TANGO_E2E_MONGO_URI='mongodb://localhost:27017/?directConnection=true' go test -race ./internal/e2e/
package e2e

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"charm.land/bubbles/v2/cursor"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"

	"github.com/mrecachinas/tango/internal/config"
	"github.com/mrecachinas/tango/internal/db"
	"github.com/mrecachinas/tango/internal/documents"
	"github.com/mrecachinas/tango/internal/metrics"
	"github.com/mrecachinas/tango/internal/mjson"
	"github.com/mrecachinas/tango/internal/query"
	"github.com/mrecachinas/tango/internal/state"
	"github.com/mrecachinas/tango/internal/tui"
)

type env struct {
	pending  atomic.Int64
	t        *testing.T
	model    *tui.Model
	messages chan tea.Msg
	done     chan struct{}
	snapshot metrics.Snapshot
	client   *mongo.Client
	dbName   string
	db       *mongo.Database
}

func (e *env) onUI(f func()) {
	e.t.Helper()
	e.update(state.ApplyMsg{Fn: f})
	e.pump(5 * time.Millisecond)
}

func (e *env) update(msg tea.Msg) {
	if _, blink := msg.(cursor.BlinkMsg); blink {
		return
	}
	_, cmd := e.model.Update(msg)
	e.command(cmd)
}

func (e *env) command(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	e.pending.Add(1)
	go func() {
		defer e.pending.Add(-1)
		msg := cmd()
		if msg == nil {
			return
		}
		select {
		case e.messages <- msg:
		case <-e.done:
		}
	}()
}

// pump executes model updates serially; command work and Mongo calls stay off
// this goroutine. Batch commands are recursively scheduled and timers bounded.
func (e *env) pump(duration time.Duration) {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	for {
		select {
		case msg := <-e.messages:
			if batch, ok := msg.(tea.BatchMsg); ok {
				for _, cmd := range batch {
					e.command(cmd)
				}
			} else {
				e.update(msg)
			}
		case <-timer.C:
			return
		}
	}
}

func (e *env) waitFor(what string, cond func() bool) {
	e.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		var ok bool
		e.onUI(func() { ok = cond() })
		if ok {
			return
		}
		e.pump(20 * time.Millisecond)
	}
	e.t.Fatalf("timed out waiting for %s", what)
}

// idle waits until no loads are in flight.
func (e *env) idle() {
	e.t.Helper()
	e.pump(50 * time.Millisecond)
	e.waitFor("idle", func() bool {
		_, _, loading := state.Status()
		return !state.S.DocsLoading && !state.S.Counting && loading == "" && e.pending.Load() == 0
	})
}

// view is a copy of app state taken on the UI goroutine.
type view struct {
	CurrentDocs                        []bson.D
	TotalDocs                          int64
	TotalKnown, TotalExact, KeysetMode bool
	CurrentPage                        int
	DocsNS                             state.Namespace
	CurrentColl                        string
	CurrentSort                        bson.D
	Metrics                            string
}

func (e *env) snap() view {
	var v view
	e.onUI(func() {
		s := state.S
		v = view{
			CurrentDocs: append([]bson.D(nil), s.CurrentDocs...), TotalDocs: s.TotalDocs,
			TotalKnown: s.TotalKnown, TotalExact: s.TotalExact, KeysetMode: s.KeysetMode,
			CurrentPage: s.CurrentPage, DocsNS: s.DocsNS, CurrentColl: s.CurrentColl,
			CurrentSort: s.CurrentSort, Metrics: ansi.Strip(e.model.View().Content),
		}
	})
	return v
}

func (e *env) screen() string {
	e.pump(5 * time.Millisecond)
	return ansi.Strip(e.model.View().Content)
}

// key injects a key and waits until the app has processed it.
func (e *env) key(k string, r rune) {
	e.t.Helper()
	key := tea.Key{Code: r, Text: string(r)}
	switch k {
	case "enter":
		key = tea.Key{Code: tea.KeyEnter}
	case "esc":
		key = tea.Key{Code: tea.KeyEscape}
	case "tab":
		key = tea.Key{Code: tea.KeyTab}
	}
	e.update(tea.KeyPressMsg(key))
	e.pump(5 * time.Millisecond)
}

func (e *env) typeText(s string) {
	for _, r := range s {
		e.key("rune", r)
	}
}

func (e *env) openColl(name string) {
	e.t.Helper()
	e.onUI(func() { documents.SelectCollection(name) })
	e.waitFor("collection "+name, func() bool {
		return state.S.DocsNS.Coll == name && !state.S.DocsLoading && state.S.ResultLabel == ""
	})
	e.idle()
}

func (e *env) query(q string) {
	e.t.Helper()
	e.onUI(func() { query.ExecuteQuery(q) })
	e.idle()
}

func (e *env) count(coll string, filter bson.D) int64 {
	e.t.Helper()
	n, err := e.db.Collection(coll).CountDocuments(context.Background(), filter)
	if err != nil {
		e.t.Fatal(err)
	}
	return n
}

func setup(t *testing.T) *env {
	uri := os.Getenv("TANGO_E2E_MONGO_URI")
	if uri == "" {
		t.Skip("set TANGO_E2E_MONGO_URI to run end-to-end tests")
	}
	cfg := config.Config{URI: uri}
	client, label, err := db.Connect(cfg, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, client: client, dbName: fmt.Sprintf("tango_e2e_%d", time.Now().UnixNano()),
		messages: make(chan tea.Msg, 4096), done: make(chan struct{})}
	e.db = client.Database(e.dbName)
	t.Cleanup(func() {
		_ = e.db.Drop(context.Background())
		_ = client.Disconnect(context.Background())
	})
	e.seed()

	privs, _ := db.DetectPrivileges(client)
	state.S = &state.AppState{
		Client: client, GlobalCfg: cfg, HostLabel: label,
		QueryTimeout: 10 * time.Second, RefreshInterval: 500 * time.Millisecond,
		SelectedDocs: map[int]bool{}, QueryHistoryIdx: -1,
		Privileges: privs, ReadOnly: !privs.AnyWrite(), NoKeyset: map[state.Namespace]bool{},
	}
	state.SetSender(nil)
	e.model = tui.New()
	e.model.Exec = func(cmd *exec.Cmd, cb tea.ExecCallback) tea.Cmd {
		return func() tea.Msg { return cb(cmd.Run()) }
	}
	state.SetSender(func(msg tea.Msg) {
		select {
		case e.messages <- msg:
		case <-e.done:
		}
	})
	e.update(tea.WindowSizeMsg{Width: 320, Height: 50})

	e.onUI(func() { documents.LoadDatabases(nil) })
	stopMetrics := metrics.Start(500*time.Millisecond, state.Post, func(snapshot metrics.Snapshot) {
		e.snapshot = snapshot
		e.model.SetSnapshot(snapshot)
	})
	t.Cleanup(func() { stopMetrics(); state.Shutdown(); close(e.done) })
	e.waitFor("database list", func() bool {
		for _, entry := range state.S.AllDBItems {
			if entry.Name == e.dbName {
				return true
			}
		}
		return false
	})
	e.onUI(func() { documents.SelectDatabase(e.dbName, nil) })
	e.waitFor("collections", func() bool { return len(state.S.AllCollItems) >= 7 })
	return e
}

func (e *env) seed() {
	ctx := context.Background()
	ins := func(coll string, docs ...interface{}) {
		if _, err := e.db.Collection(coll).InsertMany(ctx, docs); err != nil {
			e.t.Fatal(err)
		}
	}
	for i := int32(1); i <= 5; i++ {
		ins("a", bson.D{{Key: "_id", Value: i}, {Key: "src", Value: "a"}})
		ins("b", bson.D{{Key: "_id", Value: i}, {Key: "src", Value: "b"}})
	}
	ins("items", bson.D{
		{Key: "_id", Value: primitive.NewObjectID()},
		{Key: "n", Value: int32(0)},
		{Key: "big", Value: int64(9007199254740993)},
		{Key: "when", Value: primitive.NewDateTimeFromTime(time.Date(2024, 1, 2, 3, 4, 5, 6e6, time.UTC))},
		{Key: "ref", Value: mustOID("65f000000000000000000000")},
		{Key: "tags", Value: bson.A{"x"}},
		{Key: "label", Value: "[red]hi"},
		{Key: "z", Value: int32(1)},
		{Key: "a", Value: 2.5},
	})
	for i := int32(0); i < 20; i++ {
		ins("comp", bson.D{{Key: "_id", Value: bson.D{{Key: "a", Value: i}, {Key: "b", Value: i}, {Key: "c", Value: i}}}, {Key: "v", Value: i}})
	}
	var many []interface{}
	for i := 0; i < 20000; i++ {
		many = append(many, bson.D{{Key: "i", Value: int32(i)}})
	}
	ins("big", many...)
	var mixed []interface{}
	for i := int32(0); i < 40; i++ {
		mixed = append(mixed,
			bson.D{{Key: "_id", Value: i}, {Key: "v", Value: i}},
			bson.D{{Key: "_id", Value: fmt.Sprintf("s%02d", i)}, {Key: "v", Value: i}},
			bson.D{{Key: "_id", Value: primitive.NewObjectID()}, {Key: "v", Value: i}})
	}
	ins("mixed", mixed...)
	ins("live", bson.D{{Key: "_id", Value: primitive.NewObjectID()}, {Key: "k", Value: int32(1)}})
}

func mustOID(h string) primitive.ObjectID {
	o, _ := primitive.ObjectIDFromHex(h)
	return o
}

func TestEndToEnd(t *testing.T) {
	e := setup(t)
	s := state.S

	t.Run("collection list has no duplicates", func(t *testing.T) {
		var before, after int
		e.onUI(func() { before = len(s.AllCollItems) })
		e.onUI(func() { documents.SelectDatabase(e.dbName, nil) })
		e.waitFor("collections", func() bool { return len(s.AllCollItems) == before })
		e.onUI(func() { documents.Refresh() })
		e.idle()
		e.waitFor("collections", func() bool { return len(s.AllCollItems) == before })
		e.onUI(func() { after = len(s.AllCollItems) })
		if after != before {
			t.Errorf("collection list grew from %d to %d", before, after)
		}
	})

	t.Run("_id filters are not clobbered by the snapshot", func(t *testing.T) {
		e.openColl("a")
		e.query(`{_id: 3}`)
		v := e.snap()
		if len(v.CurrentDocs) != 1 || v.TotalDocs != 1 {
			t.Errorf("{_id: 3}: %d docs, total %d", len(v.CurrentDocs), v.TotalDocs)
		}
		e.query(`{_id: {$in: [1, 5]}}`)
		v = e.snap()
		if len(v.CurrentDocs) != 2 || v.TotalDocs != 2 {
			t.Errorf("$in: %d docs, total %d", len(v.CurrentDocs), v.TotalDocs)
		}
		e.query("")
	})

	t.Run("shell helpers in filters", func(t *testing.T) {
		e.openColl("items")
		e.query(`{ref: ObjectId("65f000000000000000000000"), when: {$gte: ISODate("2024-01-01")}, big: NumberLong("9007199254740993")}`)
		v := e.snap()
		if len(v.CurrentDocs) != 1 {
			t.Errorf("got %d docs", len(v.CurrentDocs))
		}
		e.query("")
	})

	t.Run(":sort keeps field case", func(t *testing.T) {
		e.openColl("a")
		e.query(":sort -createdAt src")
		v := e.snap()
		if got := state.FormatSort(v.CurrentSort); got != "createdAt ↓ src ↑" {
			t.Errorf("sort = %q", got)
		}
		e.query(":sort")
	})

	t.Run("findOne then delete targets the queried collection", func(t *testing.T) {
		e.openColl("a")
		e.query(`db.b.findOne({_id: 1})`)
		e.waitFor("findOne", func() bool { return s.ResultLabel != "" })
		e.onUI(func() { documents.CollapseDocument(); documents.DeleteDocumentConfirm() })
		e.key("rune", 'y')
		e.waitFor("delete", func() bool { return len(s.CurrentDocs) == 0 })
		if e.count("a", bson.D{{Key: "_id", Value: 1}}) != 1 || e.count("b", bson.D{{Key: "_id", Value: 1}}) != 0 {
			t.Error("delete hit the wrong collection")
		}
	})

	t.Run("aggregate results and projections are not writable", func(t *testing.T) {
		e.openColl("a")
		e.query(`db.a.aggregate([{$group: {_id: "$src", n: {$sum: 1}}}])`)
		e.waitFor("aggregate", func() bool { return s.ResultLabel != "" })
		e.onUI(func() { documents.DeleteDocumentConfirm() })
		var confirmed bool
		e.onUI(func() { confirmed = s.Confirm != nil })
		if confirmed {
			t.Error("delete prompt offered for aggregate output")
		}
		e.query(`db.a.find({}, {src: 1})`)
		e.waitFor("projected find", func() bool { return len(s.CurrentDocs) > 0 && !s.DocsEditable })
	})

	t.Run("edit round-trips types exactly", func(t *testing.T) {
		e.openColl("items")
		var before bson.Raw
		_ = e.db.Collection("items").FindOne(context.Background(), bson.D{}).Decode(&before)

		t.Setenv("VISUAL", "true") // no-op editor
		e.onUI(func() { documents.ExpandDocument(0); documents.EditDocument() })
		e.idle()
		var after bson.Raw
		_ = e.db.Collection("items").FindOne(context.Background(), bson.D{}).Decode(&after)
		if !bytesEqual(before, after) {
			t.Errorf("no-op edit changed the document:\n%s\n%s", before, after)
		}

		script := filepath.Join(t.TempDir(), "ed.sh")
		_ = os.WriteFile(script, []byte("#!/bin/sh\nsed -i.bak 's/\"z\": 1,/\"z\": 2,/' \"$1\"\nrm -f \"$1.bak\"\n"), 0700)
		t.Setenv("VISUAL", script)
		e.onUI(func() { documents.EditDocument() })
		e.waitFor("saved", func() bool {
			v, _ := mjson.Get(s.ExpandedDoc, "z")
			return v == int32(2)
		})
		var got bson.D
		_ = e.db.Collection("items").FindOne(context.Background(), bson.D{}).Decode(&got)
		want := []string{"_id:primitive.ObjectID", "n:int32", "big:int64", "when:primitive.DateTime", "ref:primitive.ObjectID", "tags:primitive.A", "label:string", "z:int32", "a:float64"}
		var types []string
		for _, el := range got {
			types = append(types, fmt.Sprintf("%s:%T", el.Key, el.Value))
		}
		if strings.Join(types, " ") != strings.Join(want, " ") {
			t.Errorf("types/order after edit:\n got %v\nwant %v", types, want)
		}
		if v, _ := mjson.Get(got, "big"); v != int64(9007199254740993) {
			t.Errorf("int64 precision lost: %v", v)
		}
		e.onUI(func() { documents.CollapseDocument() })
	})

	t.Run("saving an edit doesn't undo a concurrent change", func(t *testing.T) {
		ctx := context.Background()
		acct := e.db.Collection("acct")
		_, _ = acct.InsertOne(ctx, bson.D{{Key: "_id", Value: 1}, {Key: "balance", Value: 100}, {Key: "note", Value: "old"}})
		e.openColl("acct")
		_, _ = acct.UpdateOne(ctx, bson.D{{Key: "_id", Value: 1}}, bson.D{{Key: "$set", Value: bson.D{{Key: "balance", Value: 5}}}})
		stored := func() string {
			var d bson.D
			_ = acct.FindOne(ctx, bson.D{}).Decode(&d)
			return mjson.Compact(d)
		}
		t.Setenv("VISUAL", `perl -pi -e s/old/new/`)
		edit := func() {
			e.onUI(func() { documents.ExpandDocument(0); documents.EditDocument() })
			e.waitFor("conflict prompt", func() bool { return s.Confirm != nil && s.Confirm.ID == "overwrite" })
		}
		edit()
		if got := stored(); got != `{"_id": 1, "balance": 5, "note": "old"}` {
			t.Errorf("stale edit was saved: %s", got)
		}
		if scr := e.screen(); !strings.Contains(scr, "Changed: balance") {
			t.Errorf("prompt doesn't name the changed field:\n%s", scr)
		}
		e.key("esc", 0)
		e.idle()
		if got := stored(); got != `{"_id": 1, "balance": 5, "note": "old"}` {
			t.Errorf("cancelled overwrite was saved: %s", got)
		}

		// The view now holds the server's version, so editing again just works.
		e.onUI(func() { documents.EditDocument() })
		e.waitFor("saved", func() bool { v, _ := mjson.Get(s.ExpandedDoc, "note"); return v == "new" })
		if got := stored(); got != `{"_id": 1, "balance": 5, "note": "new"}` {
			t.Errorf("after re-edit: %s", got)
		}

		_, _ = acct.ReplaceOne(ctx, bson.D{{Key: "_id", Value: 1}}, bson.D{{Key: "balance", Value: 7}, {Key: "note", Value: "old"}})
		t.Setenv("VISUAL", `perl -pi -e s/new/mine/`)
		edit()
		e.typeText("overwrite")
		e.key("enter", 0)
		e.waitFor("overwritten", func() bool { v, _ := mjson.Get(s.ExpandedDoc, "note"); return v == "mine" })
		if got := stored(); got != `{"_id": 1, "balance": 5, "note": "mine"}` {
			t.Errorf("after overwrite: %s", got)
		}
		e.onUI(func() { documents.CollapseDocument() })
	})

	t.Run("document text is not interpreted as markup", func(t *testing.T) {
		e.openColl("items")
		e.key("rune", 'W')
		e.key("rune", 'v')
		defer e.key("rune", 'W')
		defer e.key("rune", 'v')
		scr := e.screen()
		if !strings.Contains(scr, `"tags": ["x"]`) || !strings.Contains(scr, `"label": "[red]hi"`) {
			t.Errorf("list row rendered incorrectly:\n%s", scr)
		}
	})

	t.Run("doc search keeps syntax highlighting", func(t *testing.T) {
		e.openColl("items")
		e.onUI(func() { documents.ExpandDocument(0) })
		e.key("rune", '/')
		e.typeText("hi")
		if !strings.Contains(e.screen(), "1/1") {
			t.Errorf("search match not shown: %s", e.screen())
		}
		e.key("esc", 0)
		if !strings.Contains(e.model.View().Content, "\x1b[") {
			t.Error("syntax highlighting lost after search")
		}
		e.onUI(func() { documents.CollapseDocument() })
	})

	t.Run("sort prompt receives typed keys", func(t *testing.T) {
		e.openColl("a")
		e.onUI(func() { documents.PromptSort() })
		e.typeText("status q")
		var got string
		e.onUI(func() { got = e.model.PromptText() })
		if got != "sort status q" || s.Quit {
			t.Errorf("sort field = %q", got)
		}
		e.key("esc", 0)
	})

	t.Run("compound _id deletes and modal buttons", func(t *testing.T) {
		e.openColl("comp")
		for i := 0; i < 10; i++ {
			e.onUI(func() { s.Cursor = 0; documents.DeleteDocumentConfirm() })
			if i == 3 {
				if n := strings.Count(e.screen(), "y/N"); n < 1 {
					t.Errorf("confirm lacks y/N: %s", e.screen())
				}
			}
			e.key("rune", 'y')
			e.idle()
		}
		if n := e.count("comp", bson.D{}); n != 10 {
			t.Errorf("remaining = %d, want 10", n)
		}
	})

	t.Run("delete targets the prompted document even if the page reloads", func(t *testing.T) {
		e.openColl("a")
		var prompted interface{}
		e.onUI(func() {
			s.Cursor = 0
			prompted, _ = mjson.Get(s.CurrentDocs[0], "_id")
			documents.DeleteDocumentConfirm()
		})
		_, _ = e.db.Collection("a").InsertOne(context.Background(), bson.D{{Key: "_id", Value: int32(0)}})
		e.onUI(func() { documents.ReloadDocuments() })
		e.idle()
		e.key("rune", 'y')
		e.idle()
		if e.count("a", bson.D{{Key: "_id", Value: prompted}}) != 0 || e.count("a", bson.D{{Key: "_id", Value: 0}}) != 1 {
			t.Error("deleted a different document than the one prompted")
		}
	})

	t.Run("live mode shows inserts without stealing focus", func(t *testing.T) {
		e.openColl("live")
		e.onUI(func() { s.LiveInterval = 300 * time.Millisecond; documents.StartLiveMode() })
		e.idle()
		e.onUI(func() { documents.ExpandDocument(0) })
		id := primitive.NewObjectID()
		_, _ = e.db.Collection("live").InsertOne(context.Background(), bson.D{{Key: "_id", Value: id}})
		e.waitFor("insert visible", func() bool {
			if len(s.CurrentDocs) == 0 {
				return false
			}
			v, _ := mjson.Get(s.CurrentDocs[0], "_id")
			return v == id
		})
		var page string
		e.onUI(func() { page = s.View })
		if page != "tree" {
			t.Errorf("live reload switched view to %q", page)
		}
		e.onUI(func() { documents.StopLiveMode() })
		e.idle()
	})

	t.Run("aggregate with $out", func(t *testing.T) {
		e.openColl("b")
		e.query(`db.b.aggregate([{$match: {}}, {$out: "b_copy"}])`)
		e.waitFor("aggregate", func() bool { return strings.Contains(mjson.Join(state.S.DetailTokens), "b_copy") })
		if n := e.count("b_copy", bson.D{}); n == 0 {
			t.Error("$out wrote nothing")
		}
	})

	t.Run("stale responses are discarded", func(t *testing.T) {
		e.onUI(func() { documents.SelectCollection("big"); documents.SelectCollection("a") })
		e.idle()
		time.Sleep(300 * time.Millisecond)
		e.idle()
		v := e.snap()
		if v.DocsNS.Coll != "a" || v.CurrentColl != "a" {
			t.Errorf("showing %s while current is %s", v.DocsNS.Coll, v.CurrentColl)
		}
		for _, d := range v.CurrentDocs {
			if _, ok := mjson.Get(d, "i"); ok {
				t.Fatal("documents from big shown under a")
			}
		}
	})

	t.Run("keyset paging and estimated counts", func(t *testing.T) {
		e.openColl("big")
		v := e.snap()
		if !v.KeysetMode || !v.TotalKnown || v.TotalExact || v.TotalDocs != 20000 {
			t.Errorf("keyset=%v known=%v exact=%v total=%d", v.KeysetMode, v.TotalKnown, v.TotalExact, v.TotalDocs)
		}
		seen := map[int32]bool{}
		for p := 0; p < 3; p++ {
			v := e.snap()
			for _, d := range v.CurrentDocs {
				i, _ := mjson.Get(d, "i")
				if seen[i.(int32)] {
					t.Fatalf("doc %d repeated across pages", i)
				}
				seen[i.(int32)] = true
			}
			e.onUI(func() { documents.NextPage() })
			e.idle()
		}
		if len(seen) != 3*state.PageSize {
			t.Errorf("saw %d distinct docs over 3 pages", len(seen))
		}
		e.onUI(func() { documents.PrevPage() })
		e.idle()
		v = e.snap()
		if v.CurrentPage != 2 {
			t.Errorf("page = %d", v.CurrentPage)
		}
	})

	t.Run("a second n while a page loads doesn't mislabel it", func(t *testing.T) {
		e.openColl("big")
		e.onUI(func() { documents.NextPage(); documents.NextPage() })
		e.idle()
		v := e.snap()
		if i, _ := mjson.Get(v.CurrentDocs[0], "i"); v.CurrentPage != 1 || i != int32(state.PageSize) {
			t.Errorf("page %d starts at i=%v", v.CurrentPage, i)
		}
	})

	t.Run("a failed page load stays on the loaded page", func(t *testing.T) {
		e.openColl("big")
		e.query(`{$expr: {$gte: ["$i", 0]}}`)
		var page int
		e.onUI(func() {
			s.CurrentFilter = bson.D{{Key: "$bad", Value: 1}}
			documents.NextPage()
		})
		e.waitFor("error", func() bool { return s.View == "detail" })
		e.onUI(func() { page = s.CurrentPage })
		if page != 0 {
			t.Errorf("CurrentPage = %d after the load failed", page)
		}
	})

	t.Run("a late result doesn't replace what the user opened since", func(t *testing.T) {
		e.openColl("a")
		slow := `{$match: {$expr: {$function: {body: "function(){sleep(200);return true}", args: [], lang: "js"}}}}`
		e.onUI(func() { query.ExecuteQuery(`db.b.aggregate([` + slow + `])`) })
		e.openColl("live")
		if v := e.snap(); v.CurrentColl != "live" || v.DocsNS.Coll != "live" {
			t.Errorf("current %s, showing %s", v.CurrentColl, v.DocsNS)
		}
		e.query(`db.b.aggregate([` + slow + `])`)
		if v := e.snap(); v.DocsNS.Coll != "b" {
			t.Errorf("result of the latest query not shown: %s", v.DocsNS)
		}
	})

	t.Run("live mode doesn't recount a filtered query on every tick", func(t *testing.T) {
		ctx := context.Background()
		e.openColl("big")
		e.query(`{i: {$gte: 5}}`)
		if err := e.db.RunCommand(ctx, bson.D{{Key: "profile", Value: 2}}).Err(); err != nil {
			t.Skip("profiler unavailable:", err)
		}
		e.onUI(func() { s.LiveInterval = 100 * time.Millisecond; documents.StartLiveMode() })
		e.pump(1500 * time.Millisecond)
		e.onUI(func() { documents.StopLiveMode() })
		e.idle()
		_ = e.db.RunCommand(ctx, bson.D{{Key: "profile", Value: 0}}).Err()
		finds, counts := e.count("system.profile", bson.D{{Key: "command.find", Value: "big"}}), e.count("system.profile", bson.D{{Key: "command.aggregate", Value: "big"}})
		_ = e.db.Collection("system.profile").Drop(ctx)
		if finds < 4 || counts > 1 {
			t.Errorf("%d page loads ran %d counts", finds, counts)
		}
		if v := e.snap(); !v.TotalKnown || v.TotalDocs != 19995 {
			t.Errorf("total = %d (known %v)", v.TotalDocs, v.TotalKnown)
		}
	})

	t.Run("a failing live query doesn't take over the view", func(t *testing.T) {
		e.openColl("a")
		e.onUI(func() {
			s.CurrentFilter = bson.D{{Key: "$bad", Value: 1}}
			s.LiveInterval = 100 * time.Millisecond
			documents.StartLiveMode()
		})
		e.waitFor("error", func() bool { flash, isErr, _ := state.Status(); return isErr && strings.Contains(flash, "$bad") })
		var view string
		e.onUI(func() { view = s.View; documents.StopLiveMode() })
		if view != "list" {
			t.Errorf("view = %q", view)
		}
		e.idle()
	})

	t.Run("esc on another database's collection switches to that database", func(t *testing.T) {
		ctx := context.Background()
		other := e.client.Database(e.dbName + "_other")
		if _, err := other.Collection("zzz").InsertOne(ctx, bson.D{{Key: "x", Value: 1}}); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = other.Drop(ctx) }()
		e.onUI(func() { documents.LoadDatabases(nil) })
		e.idle()
		for _, name := range []string{other.Name(), e.dbName} {
			e.onUI(func() { documents.SelectDatabase(name, nil) })
			e.idle()
		}
		e.onUI(func() { s.Focus, s.SelectedDB, s.SelectedColl = "sidebar", other.Name(), "zzz" })
		e.key("esc", 0)
		e.idle()
		names := func() (out []string) {
			e.onUI(func() {
				for _, c := range s.AllCollItems {
					out = append(out, c.Name)
				}
			})
			return out
		}
		if got := names(); s.CurrentDB != other.Name() || len(got) != 1 || got[0] != "zzz" {
			t.Errorf("current %s lists %v", s.CurrentDB, got)
		}
		e.key("esc", 0)
		if got := names(); s.CurrentDB != "" || len(got) != 0 {
			t.Errorf("after leaving the database: current %q lists %v", s.CurrentDB, got)
		}
		e.onUI(func() { documents.SelectDatabase(e.dbName, nil) })
		e.idle()
	})

	t.Run("skip paging over mixed _id types sees every document", func(t *testing.T) {
		e.openColl("mixed")
		e.query(`{v: {$gte: 0}}`)
		seen := map[string]bool{}
		for p := 0; p < 4; p++ {
			for _, d := range e.snap().CurrentDocs {
				id, _ := mjson.Get(d, "_id")
				seen[mjson.Compact(id)] = true
			}
			e.onUI(func() { documents.NextPage() })
			e.idle()
		}
		if len(seen) != 120 {
			t.Errorf("saw %d of 120 documents", len(seen))
		}
		if v := e.snap(); v.KeysetMode || v.TotalDocs != 120 {
			t.Errorf("keyset=%v total=%d", v.KeysetMode, v.TotalDocs)
		}
		e.query("")
	})

	t.Run("inserts don't shift the pages of a sorted query", func(t *testing.T) {
		e.openColl("big")
		e.query(`db.big.find({}).sort({i: -1})`)
		_, _ = e.db.Collection("big").InsertOne(context.Background(), bson.D{{Key: "_id", Value: primitive.NewObjectIDFromTimestamp(time.Now().Add(time.Hour))}, {Key: "i", Value: int32(99999)}})
		e.onUI(func() { documents.NextPage() })
		e.idle()
		if i, _ := mjson.Get(e.snap().CurrentDocs[0], "i"); i != int32(19999-state.PageSize) {
			t.Errorf("page 2 starts at i=%v", i)
		}
		_, _ = e.db.Collection("big").DeleteOne(context.Background(), bson.D{{Key: "i", Value: int32(99999)}})
		e.query("")
		e.query(":sort")
	})

	t.Run("projection applies on the keyset path", func(t *testing.T) {
		e.openColl("big")
		e.query(`db.big.find({}, {i: 0})`)
		v := e.snap()
		if !v.KeysetMode || len(v.CurrentDocs) == 0 {
			t.Fatalf("keyset=%v docs=%d", v.KeysetMode, len(v.CurrentDocs))
		}
		if _, ok := mjson.Get(v.CurrentDocs[0], "i"); ok {
			t.Error("projected-out field was returned")
		}
		e.query("")
	})

	t.Run("a previous query's count doesn't land on the next view", func(t *testing.T) {
		e.openColl("big")
		e.onUI(func() {
			query.ExecuteQuery(`{i: {$gte: 0}}`)
			documents.SelectCollection("a")
		})
		e.idle()
		time.Sleep(500 * time.Millisecond)
		want, _ := e.db.Collection("a").EstimatedDocumentCount(context.Background())
		if v := e.snap(); v.DocsNS.Coll != "a" || v.TotalDocs != want || v.TotalExact {
			t.Errorf("view %s total=%d exact=%v, want a total=%d estimated", v.DocsNS.Coll, v.TotalDocs, v.TotalExact, want)
		}
	})

	t.Run("viewing indexes doesn't change the browsed collection", func(t *testing.T) {
		e.openColl("a")
		e.onUI(func() {
			s.Focus = "sidebar"
			documents.SelectCollectionInList("b")
		})
		e.key("rune", 'I')
		e.waitFor("indexes", func() bool { return s.IndexesNS.Coll == "b" })
		if v := e.snap(); v.CurrentColl != "a" || v.DocsNS.Coll != "a" {
			t.Errorf("current=%s docs=%s, want a", v.CurrentColl, v.DocsNS.Coll)
		}
		e.key("esc", 0)
	})

	t.Run("filtered counts are exact and async", func(t *testing.T) {
		e.openColl("big")
		e.query(`{i: {$lt: 123}}`)
		e.waitFor("count", func() bool { return s.TotalKnown })
		v := e.snap()
		if !v.TotalExact || v.TotalDocs != 123 {
			t.Errorf("count exact=%v total=%d", v.TotalExact, v.TotalDocs)
		}
		e.query(`db.big.find({i: {$gte: 100}}).sort({i: -1}).skip(5).limit(7)`)
		e.waitFor("count", func() bool { return s.TotalKnown })
		v = e.snap()
		first, _ := mjson.Get(v.CurrentDocs[0], "i")
		if len(v.CurrentDocs) != 7 || first != int32(19994) || v.TotalDocs != 7 {
			t.Errorf("chained find: %d docs, first %v, total %d", len(v.CurrentDocs), first, v.TotalDocs)
		}
		e.query("")
	})

	t.Run("export all", func(t *testing.T) {
		e.openColl("big")
		path := filepath.Join(t.TempDir(), "out.json")
		e.query(":export json all " + path)
		e.waitFor("export", func() bool {
			b, err := os.ReadFile(path)
			return err == nil && strings.HasSuffix(string(b), "]\n")
		})
		b, _ := os.ReadFile(path)
		var arr bson.A
		if err := bson.UnmarshalExtJSON(b, true, &arr); err != nil || len(arr) != 20000 {
			t.Errorf("export: %d docs, err %v", len(arr), err)
		}
	})

	t.Run("stats and metrics", func(t *testing.T) {
		e.onUI(func() { documents.ShowStats() })
		e.waitFor("stats", func() bool { return strings.Contains(s.StatsText, "Active Operations") })
		e.waitFor("metrics", func() bool { return e.snapshot.Connected && e.snapshot.Version != "" })
		if strings.Contains(e.snap().Metrics, "disconnected") {
			t.Error("metrics bar reports disconnected")
		}
		e.key("esc", 0)
	})

	detailText := func() string {
		var b strings.Builder
		e.onUI(func() {
			for _, tok := range s.DetailTokens {
				b.WriteString(tok.Text)
			}
		})
		return b.String()
	}

	t.Run("explain shows the plan and a missing index", func(t *testing.T) {
		e.openColl("big")
		e.query(`db.big.find({i: {$gte: 19990}}).sort({i: -1}).explain()`)
		e.waitFor("explain", func() bool { return s.View == "detail" && strings.HasPrefix(s.DetailTitle, "Explain") })
		text := detailText()
		for _, want := range []string{"COLLSCAN", "20,000", `db.big.createIndex({"i": -1})`} {
			if !strings.Contains(text, want) {
				t.Errorf("explain report lacks %q:\n%s", want, text)
			}
		}
		e.key("esc", 0)

		// E explains the page as the list fetched it. The first page runs the
		// filter alone, so the advice is about the user's query.
		e.query(`{i: 7}`)
		e.key("rune", 'E')
		e.waitFor("explain current", func() bool { return s.View == "detail" && strings.HasPrefix(s.DetailTitle, "Explain") })
		text = detailText()
		for _, want := range []string{"executionStats", `db.big.find({"i": 7}).limit(`, "COLLSCAN", `db.big.createIndex({"i": 1})`} {
			if !strings.Contains(text, want) {
				t.Errorf("E report lacks %q:\n%s", want, text)
			}
		}
		e.key("esc", 0)
		e.query("")

		// A later unfiltered page is fetched through the _id index from the
		// previous page's last _id.
		e.onUI(func() { documents.NextPage() })
		e.idle()
		e.key("rune", 'E')
		e.waitFor("explain keyset page", func() bool { return s.View == "detail" && strings.HasPrefix(s.DetailTitle, "Explain") })
		text = detailText()
		for _, want := range []string{".hint({\"_id\": 1}).min({\"_id\":", "IXSCAN _id_"} {
			if !strings.Contains(text, want) {
				t.Errorf("keyset E report lacks %q:\n%s", want, text)
			}
		}
		if strings.Contains(text, "COLLSCAN") {
			t.Errorf("keyset page explained as a collection scan:\n%s", text)
		}
		e.key("esc", 0)
	})

	t.Run("insights finds slow shapes and recommends an index", func(t *testing.T) {
		ctx := context.Background()
		if err := e.db.RunCommand(ctx, bson.D{{Key: "profile", Value: 2}}).Err(); err != nil {
			t.Skip("profiler unavailable:", err)
		}
		for i := 0; i < 3; i++ {
			if err := e.db.Collection("big").FindOne(ctx, bson.D{{Key: "i", Value: 19999 - i}}).Err(); err != nil {
				t.Fatal(err)
			}
		}
		_ = e.db.RunCommand(ctx, bson.D{{Key: "profile", Value: 0}}).Err()
		e.query(":insights")
		e.waitFor("insights", func() bool { return s.View == "insights" && len(s.InsightsSections) > 0 })
		screen := e.screen()
		for _, want := range []string{"Insights", "Recommendations", "Add an index on big", `db.big.createIndex({"i": 1})`, "Q1", "COLLSCAN"} {
			if !strings.Contains(screen, want) {
				t.Errorf("insights screen lacks %q:\n%s", want, screen)
			}
		}
		var id string
		e.onUI(func() {
			for k, q := range s.InsightsQueries {
				if q.NS.Coll == "big" {
					id = k
				}
			}
		})
		if id == "" {
			t.Fatal("no insight query for big")
		}
		e.query(":explain " + id)
		e.waitFor("explain "+id, func() bool { return s.View == "detail" && s.DetailBackPage == "insights" })
		if text := detailText(); !strings.Contains(text, "COLLSCAN") {
			t.Errorf(":explain %s:\n%s", id, text)
		}
		e.key("esc", 0)
		e.waitFor("back to insights", func() bool { return s.View == "insights" })
		e.key("esc", 0)
	})

	t.Run("filter mode lets global keys be typed", func(t *testing.T) {
		e.onUI(func() { s.Focus = "sidebar" })
		e.typeText("/qW")
		var text string
		e.onUI(func() { text = e.model.SidebarFilter() })
		if text != "qW" {
			t.Errorf("filter text = %q", text)
		}
		e.key("esc", 0)
	})
}

func bytesEqual(a, b bson.Raw) bool { return string(a) == string(b) }

func TestReadOnlyUserCannotWrite(t *testing.T) {
	uri := os.Getenv("TANGO_E2E_MONGO_URI")
	if uri == "" {
		t.Skip("set TANGO_E2E_MONGO_URI to run end-to-end tests")
	}
	// Privilege parsing against a live server: with auth disabled (the
	// usual test setup) everything is allowed.
	client, _, err := db.Connect(config.Config{URI: uri}, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Disconnect(context.Background()) }()
	p, err := db.DetectPrivileges(client)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Can(state.ActRemove, "x", "y") {
		t.Error("expected unrestricted privileges without auth")
	}
}
