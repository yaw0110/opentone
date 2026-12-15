package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// formatTools is the human list: name, risk, one-line description.
func formatTools(list []toolInfo) string {
	if len(list) == 0 {
		return "（没有可用工具）\n"
	}
	rows := make([][]string, len(list))
	for i, t := range list {
		rows[i] = []string{t.Name, t.Risk, oneLine(t.Description)}
	}
	return formatTable([]string{"名称", "风险", "说明"}, rows)
}

// formatHelp is `tool <name> --help`, generated from the tool schema.
func formatHelp(t toolInfo) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s  %s\n%s\n", t.Name, t.Risk, oneLine(t.Description))
	props, _ := mapOf(t.Schema["properties"])
	if len(props) == 0 {
		b.WriteString("\n（无参数）\n")
		return b.String()
	}
	req := requiredSet(t.Schema)
	names := make([]string, 0, len(props))
	for name := range props {
		names = append(names, name)
	}
	sort.Strings(names)
	rows := make([][]string, len(names))
	for i, name := range names {
		prop, _ := mapOf(props[name])
		typ, _ := prop["type"].(string)
		need := "可选"
		if req[name] {
			need = "必填"
		}
		desc, _ := prop["description"].(string)
		rows[i] = []string{name, typ, need, enumText(prop), oneLine(desc)}
	}
	b.WriteByte('\n')
	b.WriteString(formatTable([]string{"名称", "类型", "必填", "枚举", "说明"}, rows))
	return b.String()
}

func requiredSet(schema map[string]any) map[string]bool {
	set := map[string]bool{}
	if schema == nil {
		return set
	}
	switch v := schema["required"].(type) {
	case []any:
		for _, x := range v {
			if s, ok := x.(string); ok {
				set[s] = true
			}
		}
	case []string:
		for _, s := range v {
			set[s] = true
		}
	}
	return set
}

func enumText(prop map[string]any) string {
	if prop == nil {
		return ""
	}
	var list []string
	switch v := prop["enum"].(type) {
	case []any:
		for _, x := range v {
			list = append(list, fmt.Sprint(x))
		}
	case []string:
		list = append(list, v...)
	}
	return strings.Join(list, "、")
}

// formatResult renders song and playlist payloads as aligned tables.
// Anything else is indented JSON.
func formatResult(v any) string {
	m, ok := mapOf(v)
	if !ok {
		return indentJSON(v)
	}
	if rows, ok := asArr(m["results"]); ok && isFind(rows) {
		return renderFind(rows)
	}
	if songs, ok := asArr(m["songs"]); ok {
		grouped, flat := false, len(songs) == 0
		if len(songs) > 0 {
			if g, ok := mapOf(songs[0]); ok {
				if _, has := g["versions"]; has {
					grouped = true
				} else if _, has := g["song_ref"]; has {
					flat = true
				}
			}
		}
		if grouped {
			return renderGroups(m, songs)
		}
		if flat {
			rows := songRows(songs)
			return renderSongs(m, rows, len(rows))
		}
	}
	if pls, ok := asArr(m["playlists"]); ok {
		return renderLists(pls, "（没有歌单）\n")
	}
	if als, ok := asArr(m["albums"]); ok {
		return renderLists(als, "（没有专辑）\n")
	}
	if plays, ok := asArr(m["plays"]); ok {
		return renderPlays(plays)
	}
	if _, has := m["song"]; has {
		return renderNow(m)
	}
	if _, has := m["queue"]; has {
		return renderNow(m)
	}
	return indentJSON(v)
}

func renderGroups(m map[string]any, songs []any) string {
	var rows [][]string
	for _, raw := range songs {
		g, ok := mapOf(raw)
		if !ok {
			continue
		}
		name, _ := g["name"].(string)
		artist, _ := g["artist"].(string)
		album, _ := g["album"].(string)
		dur, _ := asInt(g["duration"])
		vers, _ := asArr(g["versions"])
		for _, v := range vers {
			vm, ok := mapOf(v)
			if !ok {
				continue
			}
			rows = append(rows, songCells(name, artist, album, dur, vm))
		}
	}
	return joinParts("", songTable(rows), trailer(m, len(rows)))
}

func renderSongs(m map[string]any, rows [][]string, shown int) string {
	title, _ := m["name"].(string)
	return joinParts(strings.TrimSpace(title), songTable(rows), trailer(m, shown))
}

func songRows(songs []any) [][]string {
	rows := make([][]string, 0, len(songs))
	for _, raw := range songs {
		sm, ok := mapOf(raw)
		if !ok {
			continue
		}
		rows = append(rows, songCells("", "", "", 0, sm))
	}
	return rows
}

func renderPlays(plays []any) string {
	rows := make([][]string, 0, len(plays))
	for _, raw := range plays {
		pm, ok := mapOf(raw)
		if !ok {
			continue
		}
		song, ok := mapOf(pm["song"])
		if !ok {
			continue
		}
		rows = append(rows, songCells("", "", "", 0, song))
	}
	return songTable(rows)
}

func renderNow(m map[string]any) string {
	var rows [][]string
	if song, ok := mapOf(m["song"]); ok {
		rows = append(rows, songCells("", "", "", 0, song))
	}
	if q, ok := asArr(m["queue"]); ok {
		for _, item := range q {
			if sm, ok := mapOf(item); ok {
				rows = append(rows, songCells("", "", "", 0, sm))
			}
		}
	}
	var title string
	if playing, ok := m["playing"].(bool); ok {
		if playing {
			title = "正在播放"
		} else {
			title = "已暂停"
		}
		if sec, ok := asInt(m["position_sec"]); ok && sec > 0 {
			title += fmt.Sprintf("  %d:%02d", sec/60, sec%60)
		}
	}
	if n, ok := asInt(m["queue_total"]); ok && n > 0 {
		extra := fmt.Sprintf("队列 %d 首", n)
		if title != "" {
			title += "  " + extra
		} else {
			title = extra
		}
	}
	return joinParts(title, songTable(rows), "")
}

var songHeaders = []string{"歌名", "歌手", "专辑", "时长", "song_ref"}

func songCells(name, artist, album string, dur int, m map[string]any) []string {
	if s, _ := m["name"].(string); s != "" {
		name = s
	}
	if s, _ := m["artist"].(string); s != "" {
		artist = s
	}
	if s, ok := m["album"].(string); ok {
		album = s
	}
	if _, ok := m["duration"]; ok {
		if n, ok := asInt(m["duration"]); ok {
			dur = n
		}
	}
	ref, _ := m["song_ref"].(string)
	return []string{name, artist, album, fmtDuration(dur), ref}
}

func songTable(rows [][]string) string {
	if len(rows) == 0 {
		return "（没有歌曲）\n"
	}
	return formatTable(songHeaders, rows)
}

func renderLists(items []any, empty string) string {
	if len(items) == 0 {
		return empty
	}
	type col struct{ key, title string }
	cols := []col{{"id", "id"}, {"name", "名称"}, {"count", "数量"}}
	if anyText(items, "creator") {
		cols = append(cols, col{"creator", "创建者"})
	}
	if anyText(items, "platform") {
		cols = append(cols, col{"platform", "平台"})
	}
	headers := make([]string, len(cols))
	rows := make([][]string, 0, len(items))
	for i, c := range cols {
		headers[i] = c.title
	}
	for _, raw := range items {
		m, ok := mapOf(raw)
		if !ok {
			continue
		}
		row := make([]string, len(cols))
		for i, c := range cols {
			row[i] = cell(m[c.key])
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return empty
	}
	return formatTable(headers, rows)
}

func anyText(items []any, key string) bool {
	for _, raw := range items {
		m, ok := mapOf(raw)
		if !ok {
			continue
		}
		if strings.TrimSpace(cell(m[key])) != "" {
			return true
		}
	}
	return false
}

func trailer(m map[string]any, shown int) string {
	if note, _ := m["note"].(string); note != "" {
		return note
	}
	if n, ok := asInt(m["total"]); ok && n > shown {
		return fmt.Sprintf("共 %d", n)
	}
	return ""
}

func joinParts(title, table, trail string) string {
	var b strings.Builder
	if title != "" {
		b.WriteString(title)
		b.WriteByte('\n')
	}
	b.WriteString(table)
	if trail != "" {
		b.WriteString(trail)
		if !strings.HasSuffix(trail, "\n") {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func formatTable(headers []string, rows [][]string) string {
	width := make([]int, len(headers))
	for i, h := range headers {
		width[i] = displayWidth(h)
	}
	for _, row := range rows {
		for i := 0; i < len(width) && i < len(row); i++ {
			if w := displayWidth(row[i]); w > width[i] {
				width[i] = w
			}
		}
	}
	var b strings.Builder
	writeRow(&b, headers, width)
	for _, row := range rows {
		cells := make([]string, len(headers))
		for i := range cells {
			if i < len(row) {
				cells[i] = row[i]
			}
		}
		writeRow(&b, cells, width)
	}
	return b.String()
}

func writeRow(b *strings.Builder, cells []string, width []int) {
	for i, c := range cells {
		if i > 0 {
			b.WriteString("  ")
		}
		if i == len(cells)-1 {
			b.WriteString(c)
			continue
		}
		b.WriteString(pad(c, width[i]))
	}
	b.WriteByte('\n')
}

func pad(s string, width int) string {
	if w := displayWidth(s); w < width {
		return s + strings.Repeat(" ", width-w)
	}
	return s
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, "\n", " ")), " ")
}

func fmtDuration(sec int) string {
	if sec <= 0 {
		return ""
	}
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}

func indentJSON(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return fmt.Sprint(v) + "\n"
	}
	return buf.String()
}

func mapOf(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	return m, ok
}

func asArr(v any) ([]any, bool) {
	a, ok := v.([]any)
	return a, ok
}

func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		if n == math.Trunc(n) && !math.IsInf(n, 0) {
			return int(n), true
		}
	case int:
		return n, true
	case int64:
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	}
	return 0, false
}

func cell(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		if x == math.Trunc(x) && !math.IsInf(x, 0) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case bool:
		if x {
			return "是"
		}
		return "否"
	case nil:
		return ""
	default:
		return fmt.Sprint(x)
	}
}

// displayWidth is a rough East Asian Width: wide and fullwidth runes count as 2.
// Ambiguous characters count as 1.
// ponytail: 粗估，歧义宽度算 1；要精确再换 golang.org/x/text/width。
func displayWidth(s string) int {
	w := 0
	for _, r := range s {
		w += runeWidth(r)
	}
	return w
}

func runeWidth(r rune) int {
	if r < 0x20 || r == 0x7f {
		return 0
	}
	if r < 0x1100 {
		return 1
	}
	if isWide(r) {
		return 2
	}
	return 1
}

func isWide(r rune) bool {
	return (r >= 0x1100 && r <= 0x115F) ||
		(r >= 0x2329 && r <= 0x232A) ||
		(r >= 0x2E80 && r <= 0xA4CF && r != 0x303F) ||
		(r >= 0xAC00 && r <= 0xD7A3) ||
		(r >= 0xF900 && r <= 0xFAFF) ||
		(r >= 0xFE10 && r <= 0xFE19) ||
		(r >= 0xFE30 && r <= 0xFE6F) ||
		(r >= 0xFF00 && r <= 0xFF60) ||
		(r >= 0xFFE0 && r <= 0xFFE6) ||
		(r >= 0x1F300 && r <= 0x1F64F) ||
		(r >= 0x1F900 && r <= 0x1F9FF) ||
		(r >= 0x20000 && r <= 0x3FFFD)
}

// isFind: find_songs results are rows with a query.
func isFind(rows []any) bool {
	if len(rows) == 0 {
		return false
	}
	r, ok := mapOf(rows[0])
	if !ok {
		return false
	}
	_, has := r["query"]
	return has
}

// renderFind is find_songs: what was asked for → the song found (alternatives are in --json).
func renderFind(rows []any) string {
	out := make([][]string, 0, len(rows))
	for _, raw := range rows {
		r, ok := mapOf(raw)
		if !ok {
			continue
		}
		q, _ := r["query"].(string)
		song, ok := mapOf(r["song"])
		if !ok {
			reason, _ := r["reason"].(string)
			if reason == "" {
				reason = "没找到"
			}
			out = append(out, []string{q, "（" + reason + "）", "", "", "", ""})
			continue
		}
		cells := songCells("", "", "", 0, song)
		if r["unsure"] == true {
			cells[0] += "（待核对）"
		}
		out = append(out, append([]string{q}, cells...))
	}
	if len(out) == 0 {
		return "（没有歌曲）\n"
	}
	return formatTable(append([]string{"要找的"}, songHeaders...), out)
}
