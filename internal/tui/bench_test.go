package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"

	"github.com/mrecachinas/tango/internal/documents"
	"github.com/mrecachinas/tango/internal/state"
)

func benchModel(b *testing.B, docs []bson.D) *Model {
	b.Helper()
	old := state.S
	b.Cleanup(func() { state.S = old })
	ns := state.Namespace{DB: "d", Coll: "c"}
	state.S = &state.AppState{CurrentDB: ns.DB, CurrentColl: ns.Coll, Focus: "content", CurrentDocs: docs, DocsNS: ns}
	m := New()
	m.Update(tea.WindowSizeMsg{Width: 200, Height: 50})
	return m
}

func textDocs(n, fields, size int) []bson.D {
	text := strings.Repeat("lorem ipsum ", size/12+1)[:size]
	docs := make([]bson.D, n)
	for i := range docs {
		docs[i] = bson.D{{Key: "_id", Value: primitive.NewObjectID()}}
		for f := range fields {
			docs[i] = append(docs[i], bson.E{Key: fmt.Sprintf("f%d", f), Value: text})
		}
	}
	return docs
}

// BenchmarkFrame renders one frame of a full document page. Cost must not
// depend on how long the text fields are.
func BenchmarkFrame(b *testing.B) {
	for _, mode := range []string{"table", "json"} {
		for _, size := range []int{12, 1_000, 10_000, 100_000} {
			b.Run(fmt.Sprintf("%s/text=%d", mode, size), func(b *testing.B) {
				m := benchModel(b, textDocs(50, 6, size))
				if mode == "json" {
					m.table.ToggleMode()
				}
				for b.Loop() {
					m.sync()
					_ = m.View()
				}
			})
		}
	}
}

func BenchmarkLoadPage(b *testing.B) {
	load := func(name string, docs []bson.D) {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			m := benchModel(b, nil)
			for b.Loop() {
				m.table.SetDocs(docs)
			}
		})
	}
	load("docs=50", textDocs(50, 20, 24))
	load("docs=10000", textDocs(10_000, 20, 24))
	// Maps keyed by id: every document brings its own field names.
	dynamic := make([]bson.D, 2_000)
	for i := range dynamic {
		dynamic[i] = bson.D{{Key: "_id", Value: i}}
		for f := range 5 {
			dynamic[i] = append(dynamic[i], bson.E{Key: fmt.Sprintf("k%d_%d", i, f), Value: 1})
		}
	}
	load("distinctKeys=10000", dynamic)
}

func BenchmarkOpenDocument(b *testing.B) {
	for _, kb := range []int{100, 1_000, 4_000} {
		doc := bson.D{{Key: "_id", Value: 1}}
		for i := range kb {
			doc = append(doc, bson.E{Key: fmt.Sprintf("k%d", i), Value: strings.Repeat("a", 1000)})
		}
		for _, view := range []string{"tree", "detail"} {
			b.Run(fmt.Sprintf("%s/kb=%d", view, kb), func(b *testing.B) {
				b.ReportAllocs()
				m := benchModel(b, []bson.D{doc})
				for b.Loop() {
					documents.ExpandDocument(0)
					state.S.View = view
					m.sync()
					_ = m.View()
					m.json.SetTokens(nil)
				}
			})
		}
	}
}

// BenchmarkSidebarRefresh applies one sidebar revision after the user has
// opened many databases.
func BenchmarkSidebarRefresh(b *testing.B) {
	for _, dbs := range []int{5, 30} {
		b.Run(fmt.Sprintf("databases=%d", dbs), func(b *testing.B) {
			m := benchModel(b, nil)
			s := state.S
			s.Collections, s.CollectionsLoading = map[string][]state.ListEntry{}, map[string]bool{}
			for d := range dbs {
				name := fmt.Sprintf("db%d", d)
				s.AllDBItems = append(s.AllDBItems, state.ListEntry{Name: name})
				s.CollectionsLoading[name] = false
				for c := range 300 {
					s.Collections[name] = append(s.Collections[name], state.ListEntry{Name: fmt.Sprintf("coll%d", c)})
				}
				m.sidebar.Expand(name)
			}
			for b.Loop() {
				s.SidebarRevision++
				m.sync()
				_ = m.View()
			}
		})
	}
}
