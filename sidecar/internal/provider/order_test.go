package provider

import "testing"

// pluginFake is a Fake that also looks like a 音源插件, with the origin its plugin was installed with.
type pluginFake struct {
	*Fake
	origin string
}

func (p *pluginFake) PluginVersion() string { return "1.0.0" }
func (p *pluginFake) PluginID() string      { return p.IDVal }
func (p *pluginFake) PluginOrigin() string  { return p.origin }

// The default priority is the local library, then the sources as registered, then the plugins that
// ship with the build: Jamendo registered first must still come last.
func TestInfosDefaultOrder(t *testing.T) {
	r := NewRegistry(
		&Fake{IDVal: "local", NameVal: "本地音乐"},
		&pluginFake{Fake: &Fake{IDVal: "jamendo-cc", NameVal: "Jamendo"}, origin: "builtin"},
		&pluginFake{Fake: &Fake{IDVal: "alpha", NameVal: "甲"}, origin: "file"},
		&pluginFake{Fake: &Fake{IDVal: "feedx", NameVal: "订阅"}, origin: "feed"},
	)
	infos := r.Infos()
	got := make([]string, 0, len(infos))
	for _, info := range infos {
		got = append(got, info.ID)
	}
	want := []string{"local", "alpha", "feedx", "jamendo-cc"}
	if len(got) != len(want) {
		t.Fatalf("order %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order %v, want %v", got, want)
		}
	}
	if infos[0].Origin != "" || infos[0].Plugin {
		t.Fatalf("the local library is no plugin and has no origin: %+v", infos[0])
	}
	if last := infos[len(infos)-1]; !last.Plugin || last.Origin != "builtin" {
		t.Fatalf("the bundled plugin says where it came from: %+v", last)
	}
}
