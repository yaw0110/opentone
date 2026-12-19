package plugin

import (
	_ "embed"
	"sort"
	"sync"
)

// Builtin is one 音源 plugged into the app itself (R10): carried in the binary, installed and enabled
// by the first start (once), and still an ordinary plugin the user can switch off or uninstall.
type Builtin struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
}

// jamendoCC is the one bundled plugin. It is the example plugin itself (examples/jamendo-cc.js):
// there is no second copy, so what plugin authors read is what ships.
//
//go:embed examples/jamendo-cc.js
var jamendoCC string

var builtinSources = map[string]string{"jamendo-cc": jamendoCC}

var (
	builtinsOnce sync.Once
	builtins     []Builtin
)

// Builtins lists what this build carries, by id: the settings page and the guide show a
// 「装上 / 更新 Jamendo」 item from this, never a version written into the frontend.
func Builtins() []Builtin {
	builtinsOnce.Do(func() {
		for id, src := range builtinSources {
			h, err := ParseHeader(src)
			if err != nil {
				continue
			}
			builtins = append(builtins, Builtin{ID: id, Name: h.Name, Version: h.Version})
		}
		sort.Slice(builtins, func(i, j int) bool { return builtins[i].ID < builtins[j].ID })
	})
	return append([]Builtin(nil), builtins...)
}

// BuiltinSource is the plugin's source, for the import that stages it like any other plugin.
func BuiltinSource(id string) (string, bool) {
	src, ok := builtinSources[id]
	return src, ok
}
