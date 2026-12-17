package plugin

import "testing"

func TestBuiltinsAreParsedFromTheShippedSource(t *testing.T) {
	got := Builtins()
	if len(got) != 1 || got[0].ID != "jamendo-cc" || got[0].Version != "1.1.0" || got[0].Name != "Jamendo（CC 音乐）" {
		t.Fatalf("%+v", got)
	}
	src, ok := BuiltinSource("jamendo-cc")
	if !ok || src == "" || src != jamendoCC {
		t.Fatalf("source %v %q", ok, src)
	}
	if _, ok := BuiltinSource("other"); ok {
		t.Fatal("only the one bundled plugin is carried")
	}
}
