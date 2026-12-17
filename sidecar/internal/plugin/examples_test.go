package plugin

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The examples in docs/plugin-examples must keep loading and working (they are what plugin authors
// copy). jamendo-cc.js is not there any more: it moved into this package (examples/) so the bundled
// plugin and the readable example are one file; readExample still serves hello.js.
func readExample(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "plugin-examples", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestExampleHello(t *testing.T) {
	env := newEnv()
	p := mustLoad(t, readExample(t, "hello.js"), env.Env)
	a := NewProvider(p)
	songs, more, err := a.Search(context.Background(), "", 1, 2)
	if err != nil || len(songs) != 2 || !more {
		t.Fatalf("search %v %v %v", songs, more, err)
	}
	env.sets["hello-example.onlyFree"] = "true"
	songs, _, _ = a.Search(context.Background(), "", 1, 10)
	if len(songs) != 2 {
		t.Fatalf("onlyFree: %d", len(songs))
	}
	vip := songWithID("h3")
	if _, err := a.URL(&vip); CodeOf(err) != CodeVIPRequired {
		t.Fatalf("vip: %v", err)
	}
	if v, _, _ := env.KV.Get("plugin:hello-example:searches"); v != "2" {
		t.Fatalf("store %q", v)
	}
}

// The default client_id is part of the setting declaration: unset uses it, a user's own wins, and
// clearing the setting goes back to it (PutSettings deletes on ""). 429 and Jamendo's client_id
// error tell the user to fill their own id.
func TestExampleJamendo(t *testing.T) {
	var queries []string
	fail := ""
	client := upstreamTLS(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		q := r.URL.Query()
		if fail == "429" {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if fail == "auth" {
			json.NewEncoder(w).Encode(map[string]any{"headers": map[string]any{"status": "failed", "code": 5, "error_message": "bad client"}, "results": []any{}})
			return
		}
		if id := q.Get("client_id"); (id != "38d7ab83" && id != "my-id") || r.URL.Path != "/v3.0/tracks/" {
			json.NewEncoder(w).Encode(map[string]any{"headers": map[string]any{"status": "failed", "code": 5, "error_message": "bad client"}, "results": []any{}})
			return
		}
		res := []map[string]any{{"id": "1886257", "name": "Moonlight", "duration": 213, "artist_name": "Someone", "album_name": "CC", "album_id": "42",
			"image": "https://usercontent.jamendo.com/?type=album&id=42", "audio": "https://prod-1.storage.jamendo.com/?trackid=1886257&format=mp31",
			"shareurl": "https://www.jamendo.com/track/1886257", "lyrics": "la la"}}
		json.NewEncoder(w).Encode(map[string]any{"headers": map[string]any{"status": "success", "code": 0}, "results": res})
	}))
	allowLoopback(t)
	env := newEnv()
	env.Client = client
	p := mustLoad(t, jamendoCC, env.Env)
	if !HostAllowed(p.Hosts, "api.jamendo.com") || !CapsOf(p.Exports).Toplist {
		t.Fatalf("decls %+v %+v", p.Hosts, p.Exports)
	}
	if len(p.Settings) != 1 || p.Settings[0].Key != "clientId" || p.Settings[0].Default != "38d7ab83" {
		t.Fatalf("setting declaration %+v", p.Settings)
	}
	a := NewProvider(p)

	// no setting: the bundled public id
	songs, _, err := a.Search(context.Background(), "moon", 1, 10)
	if err != nil || len(songs) != 1 || songs[0].Name != "Moonlight" || songs[0].Extra["audio"] == "" || songs[0].Duration != 213 {
		t.Fatalf("search with the default %+v %v", songs, err)
	}
	if !strings.Contains(queries[len(queries)-1], "client_id=38d7ab83") {
		t.Fatalf("default id not used: %v", queries)
	}

	// a user's own id wins
	env.sets["jamendo-cc.clientId"] = "my-id"
	if _, _, err := a.Search(context.Background(), "moon", 1, 10); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(queries[len(queries)-1], "client_id=my-id") {
		t.Fatalf("own id not used: %v", queries)
	}

	// clearing it goes back to the default
	delete(env.sets, "jamendo-cc.clientId")
	if _, _, err := a.Search(context.Background(), "moon", 1, 10); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(queries[len(queries)-1], "client_id=38d7ab83") {
		t.Fatalf("default id not restored: %v", queries)
	}

	// 429 and a refused client_id both say what to do, in the words the user sees
	for _, mode := range []string{"429", "auth"} {
		fail = mode
		_, _, err := a.Search(context.Background(), "moon", 1, 10)
		if CodeOf(err) != CodeRateLimited {
			t.Fatalf("%s: %v", mode, err)
		}
		for _, want := range []string{"公用 client_id", "设置 → 音源 → Jamendo → 设置", "developer.jamendo.com"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("%s: %q lacks %q", mode, err.Error(), want)
			}
		}
	}
	fail = ""

	ur, err := a.URL(&songs[0])
	if err != nil || !strings.Contains(ur.URL, "trackid=1886257") {
		t.Fatalf("url %+v %v", ur, err)
	}
	if l, err := a.Lyrics(&songs[0]); err != nil || l != "la la" {
		t.Fatalf("lyrics %q %v", l, err)
	}
	if tl, err := a.Toplists(); err != nil || len(tl) != 3 {
		t.Fatalf("toplists %v %v", tl, err)
	}
	if s, err := a.ToplistSongs("popularity_week"); err != nil || len(s) != 1 {
		t.Fatalf("toplist songs %v %v", s, err)
	}
	if !strings.Contains(strings.Join(queries, "&"), "search=moon") {
		t.Fatalf("queries %v", queries)
	}
}
