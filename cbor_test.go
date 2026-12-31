package gometawipe

import (
	"encoding/hex"
	"reflect"
	"strings"
	"testing"
)

func TestDecodeCBOR(t *testing.T) {
	long := strings.Repeat("a", 300)
	for _, tc := range []struct {
		name, in string
		want     any
	}{
		{"text", "\x64text", "text"},
		{"long text", "\x79\x01\x2c" + long, long},
		{"chunked text", "\x7f\x62te\x62xt\xff", "text"},
		{"array", "\x82\x61a\x61b", []any{"a", "b"}},
		{"indefinite array", "\x9f\x61a\x9f\xff\xff", []any{"a", []any(nil)}},
		{"map", "\xa1\x61a\x61b", map[string]any{"a": "b"}},
		{"integer key", "\xa2\x61a\x61b\x01\x61c", map[string]any{"a": "b", "1": "c"}},
		{"bytes key", "\xa2\x61a\x61b\x41a\x61c", opaque{}},
		{"indefinite map", "\xbf\x61a\x61b\xff", map[string]any{"a": "b"}},
		{"tag", "\xc0\x61a", "a"},
		{"tagged key", "\xa1\xc0\x61a\x61b", opaque{}},
		{"null", "\xf6", nil},
		{"undefined", "\xf7", nil},
		{"integer", "\x1b\x00\x00\x00\x00\x00\x00\x00\x01", uint64(1)},
		{"negative", "\x20", int64(-1)},
		{"bytes", "\x42ab", []byte("ab")},
		{"chunked bytes", "\x5f\x41a\x41b\xff", []byte("ab")},
		{"half float", "\xf9\x3c\x00", 1.0},
		{"double", "\xfb\x3f\xf1\x99\x99\x99\x99\x99\x9a", 1.1},
		{"true", "\xf5", true},
		{"simple", "\xf8\xff", opaque{}},
		{"duplicate key", "\xa2\x61a\x61b\x61a\x61c", opaque{}},
		{"invalid UTF-8", "\x61\xff", opaque{}},
	} {
		got, err := decodeCBOR([]byte(tc.in))
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %#v, %v", tc.name, got, err)
		}
		for i := range tc.in {
			if _, err := decodeCBOR([]byte(tc.in[:i])); err == nil {
				t.Errorf("%s: accepted truncation at %d", tc.name, i)
			}
		}
	}
}

func TestDecodeCBORRejects(t *testing.T) {
	for name, in := range map[string]string{
		"trailing data":         "\x01\x01",
		"lone break":            "\xff",
		"break as map value":    "\xbf\x61a\xff",
		"reserved length":       "\x1c",
		"indefinite integer":    "\x1f",
		"indefinite tag":        "\xdf\x01",
		"reserved simple value": "\xf8\x18",
		"mixed chunks":          "\x7f\x41a\xff",
		"nested chunks":         "\x7f\x7f\xff\xff",
		"huge text":             "\x7b\xff\xff\xff\xff\xff\xff\xff\xff",
		"huge array":            "\x9b\xff\xff\xff\xff\xff\xff\xff\xff",
		"huge map":              "\xbb\xff\xff\xff\xff\xff\xff\xff\xff",
		"array over limit":      "\x99\x04\x01" + strings.Repeat("\x01", 1025),
		"open array over limit": "\x9f" + strings.Repeat("\x01", 1025) + "\xff",
		"map over limit":        "\xb9\x04\x01" + strings.Repeat("\x01\x01", 1025),
		"deep arrays":           strings.Repeat("\x81", 1<<20),
		"deep tags":             strings.Repeat("\xc1", 1<<20),
	} {
		if got, err := decodeCBOR([]byte(in)); err == nil {
			t.Errorf("%s: accepted %s as %#v", name, hex.EncodeToString([]byte(in[:min(len(in), 12)])), got)
		}
	}
}

func TestActions(t *testing.T) {
	created := Action{Action: "c2pa.created"}
	for _, tc := range []struct {
		name, in string
		want     []Action
	}{
		{"all fields", "\xa1gactions\x81\xa4factionlc2pa.createdkdescriptionaDqdigitalSourceTypeaTmsoftwareAgentaS", []Action{{"c2pa.created", "D", "T", "S"}}},
		{"agent map", "\xa1gactions\x81\xa2factionlc2pa.createdmsoftwareAgent\xa1dnameaS", []Action{{Action: "c2pa.created", SoftwareAgent: "S"}}},
		{"unusable agent", "\xa1gactions\x81\xa2factionlc2pa.createdmsoftwareAgent\x01", []Action{created}},
		{"unnamed and null", "\xa1gactions\x83\xa0\xf6\xa1factionlc2pa.created", []Action{created}},
		{"ignored duplicate", "\xa1gactions\x81\xa2factionlc2pa.createdax\xa2aa\x01aa\x01", []Action{created}},
		{"wrong case", "\xa1gactions\x81\xa1fActionlc2pa.created", nil},
		{"one bad item", "\xa1gactions\x82\xa1factionlc2pa.created\xa1faction\x01", nil},
		{"duplicate action", "\xa1gactions\x81\xa2factionaafactionab", nil},
		{"not a map", "\x01", nil},
	} {
		var r Report
		v, err := decodeCBOR([]byte(tc.in))
		if err != nil {
			t.Fatal(err)
		}
		r.actions(v)
		if !reflect.DeepEqual(r.Actions, tc.want) {
			t.Errorf("%s: got %+v", tc.name, r.Actions)
		}
	}
}
