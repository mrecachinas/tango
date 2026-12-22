package documents

import (
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"

	"github.com/charmbracelet/x/ansi"

	"github.com/mrecachinas/tango/internal/state"
	"github.com/mrecachinas/tango/internal/tui/jsontree"
)

var users = state.Namespace{DB: "app", Coll: "users"}

func TestDocTitle(t *testing.T) {
	oid := primitive.NewObjectID()
	for _, tc := range []struct {
		doc  bson.D
		want string
	}{
		{bson.D{{Key: "_id", Value: "abc123"}}, "abc123"},
		{bson.D{{Key: "_id", Value: oid}}, oid.Hex()},
		{bson.D{{Key: "_id", Value: bson.D{{Key: "a", Value: "[red]"}}}}, `{"a": "[red]"}`},
		{bson.D{{Key: "foo", Value: "bar"}}, "Document"},
	} {
		if got := docTitle(tc.doc); got != tc.want {
			t.Errorf("docTitle(%v) = %q, want %q", tc.doc, got, tc.want)
		}
	}
}

func TestTreePreservesBrackets(t *testing.T) {
	tree := jsontree.New()
	tree.SetDoc(bson.D{{Key: "[k]", Value: bson.A{"[red]x"}}})
	tree.SetSize(100, 10)
	text := ansi.Strip(tree.View())
	if !strings.Contains(text, "[k]") || !strings.Contains(text, "[red]x") {
		t.Errorf("brackets were interpreted: %q", text)
	}
}
