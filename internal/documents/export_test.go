package documents

import (
	"bytes"
	"encoding/csv"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestFlattenDoc_SimpleFlat(t *testing.T) {
	keys, got := flattenDoc("", bson.D{{Key: "name", Value: "Alice"}, {Key: "age", Value: 30}})
	if got["name"] != "Alice" || got["age"] != "30" || len(got) != 2 {
		t.Errorf("got %v", got)
	}
	if !reflect.DeepEqual(keys, []string{"name", "age"}) {
		t.Errorf("keys should keep document order, got %v", keys)
	}
}

func TestFlattenDoc_Nested(t *testing.T) {
	_, got := flattenDoc("", bson.D{{Key: "a", Value: bson.D{{Key: "b", Value: bson.D{{Key: "c", Value: int32(1)}}}}}})
	if got["a.b.c"] != "1" || len(got) != 1 {
		t.Errorf("got %v", got)
	}
	_, got = flattenDoc("", bson.D{{Key: "addr", Value: bson.M{"city": "NYC"}}})
	if got["addr.city"] != "NYC" {
		t.Errorf("bson.M nested: got %v", got)
	}
}

func TestFlattenDoc_Arrays(t *testing.T) {
	_, got := flattenDoc("", bson.D{{Key: "tags", Value: bson.A{"a", "b"}}, {Key: "s", Value: []string{"x"}}})
	if got["tags"] != `["a","b"]` {
		t.Errorf("tags = %q", got["tags"])
	}
	if got["s"] != `["x"]` {
		t.Errorf("s = %q", got["s"])
	}
}

func TestFlattenDoc_Types(t *testing.T) {
	oid, _ := primitive.ObjectIDFromHex("65f000000000000000000000")
	_, got := flattenDoc("", bson.D{
		{Key: "_id", Value: oid},
		{Key: "active", Value: true},
		{Key: "score", Value: 3.14},
		{Key: "n", Value: int64(9007199254740993)},
		{Key: "when", Value: primitive.NewDateTimeFromTime(time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC))},
		{Key: "x", Value: nil},
	})
	want := map[string]string{
		"_id": "65f000000000000000000000", "active": "true", "score": "3.14",
		"n": "9007199254740993", "when": "2024-01-02T03:04:05.000Z", "x": "",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
}

func docsIter(docs []bson.D) func() (bson.D, bool, error) {
	i := 0
	return func() (bson.D, bool, error) {
		if i >= len(docs) {
			return nil, false, nil
		}
		i++
		return docs[i-1], true, nil
	}
}

func TestWriteCSV_ColumnsIDFirstThenFirstAppearance(t *testing.T) {
	var buf bytes.Buffer
	n, err := writeCSV(&buf, docsIter([]bson.D{
		{{Key: "b", Value: int32(1)}, {Key: "_id", Value: int32(1)}},
		{{Key: "_id", Value: int32(2)}, {Key: "a", Value: "x,y"}},
	}))
	if err != nil || n != 2 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	rows, err := csv.NewReader(&buf).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"_id", "b", "a"}, {"1", "1", ""}, {"2", "", "x,y"}}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("got %v want %v", rows, want)
	}
}

func TestWriteJSON_CanonicalExtJSON(t *testing.T) {
	var buf bytes.Buffer
	_, err := writeJSON(&buf, docsIter([]bson.D{{{Key: "n", Value: int64(5)}, {Key: "i", Value: int32(1)}}}))
	if err != nil {
		t.Fatal(err)
	}
	var arr bson.A
	if err := bson.UnmarshalExtJSON(buf.Bytes(), true, &arr); err != nil {
		t.Fatalf("output not valid Extended JSON: %v\n%s", err, buf.String())
	}
	d := arr[0].(bson.D)
	if _, ok := d[0].Value.(int64); !ok || !strings.Contains(buf.String(), "$numberLong") {
		t.Errorf("int64 not preserved: %s", buf.String())
	}
}

func TestSanitizeFilename(t *testing.T) {
	cases := map[string]string{"users": "users", "a/b": "a_b", "a\\b": "a_b", "a..b": "a_b", "../../etc": "____etc", "": ""}
	for in, want := range cases {
		if got := sanitizeFilename(in); got != want {
			t.Errorf("sanitizeFilename(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWriteExportKeepsExistingFileOnFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.json")
	link := filepath.Join(dir, "link.json")
	if err := os.WriteFile(path, []byte("previous"), 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	docs := func(n int, end error) nextDoc {
		return func() (bson.D, bool, error) {
			if n == 0 {
				return nil, false, end
			}
			n--
			return bson.D{{Key: "n", Value: int32(n)}}, true, nil
		}
	}
	for _, format := range []string{"json", "csv"} {
		if _, err := writeExport(format, path, docs(3, errors.New("cursor died"))); err == nil {
			t.Fatal("expected an error")
		}
		if b, _ := os.ReadFile(path); string(b) != "previous" {
			t.Errorf("%s: failed export left %q", format, b)
		}
	}
	if n, err := writeExport("json", link, docs(2, nil)); err != nil || n != 2 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	info, err := os.Lstat(link)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Error("export replaced the symlink")
	}
	info, err = os.Stat(path)
	if b, _ := os.ReadFile(path); err != nil || info.Mode().Perm() != 0640 || !strings.HasPrefix(string(b), "[\n{\"n\"") {
		t.Errorf("mode %v, content %q, err %v", info.Mode(), b, err)
	}
	if _, err := writeExport("json", os.DevNull, docs(1, nil)); err != nil {
		t.Errorf("exporting to a device: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Errorf("temp files left behind: %v", entries)
	}
}

func TestFlattenDocKeepsEmptyDocuments(t *testing.T) {
	keys, vals := flattenDoc("", bson.D{{Key: "a", Value: bson.D{}}, {Key: "b", Value: bson.D{{Key: "c", Value: bson.D{}}}}})
	if strings.Join(keys, ",") != "a,b.c" || vals["a"] != "{}" || vals["b.c"] != "{}" {
		t.Errorf("keys=%v vals=%v", keys, vals)
	}
}
