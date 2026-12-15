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

func readExample(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "plugin-examples", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The examples in docs/plugin-examples must keep loading and working (they are what plugin authors copy).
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

func TestExampleJamendo(t *testing.T) {
	var queries []string
	client := upstreamTLS(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		q := r.URL.Query()
		if q.Get("client_id") != "my-id" || r.URL.Path != "/v3.0/tracks/" {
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
	p := mustLoad(t, readExample(t, "jamendo-cc.js"), env.Env)
	if !HostAllowed(p.Hosts, "api.jamendo.com") || !CapsOf(p.Exports).Toplist {
		t.Fatalf("decls %+v %+v", p.Hosts, p.Exports)
	}
	a := NewProvider(p)
	if _, _, err := a.Search(context.Background(), "moon", 1, 10); CodeOf(err) != CodeUnsupported {
		t.Fatalf("without client_id: %v", err)
	}
	env.sets["jamendo-cc.clientId"] = "my-id"
	songs, _, err := a.Search(context.Background(), "moon", 1, 10)
	if err != nil || len(songs) != 1 || songs[0].Name != "Moonlight" || songs[0].Extra["audio"] == "" || songs[0].Duration != 213 {
		t.Fatalf("search %+v %v", songs, err)
	}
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
