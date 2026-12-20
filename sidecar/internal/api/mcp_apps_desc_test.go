package api

import (
	"strings"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

// W2b: the capability fork reaches the descriptions, not just _meta. A real WorkBuddy run (UI
// session) read present_songs' window wording — "窗口没打开时失败" — answered the user in plain
// text and never drew a card. tools/list now tells a UI session where the card is really drawn,
// and leaves every other session's wording exactly as before.

// descOf reads one tool's description out of a tools/list result. present_songs has no registry row
// of its own (presentTools leaves Description empty), so its row is the only place it lives.
func descOf(t *testing.T, list []any, name string) string {
	t.Helper()
	for _, raw := range list {
		tool, _ := raw.(map[string]any)
		if tool["name"] != name {
			continue
		}
		desc, _ := tool["description"].(string)
		if strings.TrimSpace(desc) == "" {
			t.Fatalf("%s has no description for this client; row keys %v", name, keysOf(tool))
		}
		return desc
	}
	t.Fatalf("%s missing from tools/list", name)
	return ""
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestMCPAppsPresentSongsDescriptionForks(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	enableDownloadMCP(t, srv, true)

	mcpInitAs(t, srv, false)
	plain := mcpRPC(t, srv, "tools/list", nil)["result"].(map[string]any)["tools"].([]any)
	mcpInitAs(t, srv, true)
	ui := mcpRPCUI(t, srv, true, "tools/list", nil)["result"].(map[string]any)["tools"].([]any)

	windowDesc := descOf(t, plain, "present_songs")
	uiDesc := descOf(t, ui, "present_songs")
	if windowDesc == uiDesc {
		t.Fatalf("both sessions got the same description: %q", uiDesc)
	}

	// The UI client: the card is drawn in this conversation, no OpenTone window involved — and it
	// must not carry the sentence that talked a model out of calling it.
	for _, want := range []string{
		"当前对话", "不需要 OpenTone 窗口开着", "回答正文只写挑选理由", "不要再把歌名逐行写出来",
		"一次回答可以调用多次", "用户点击才执行",
	} {
		if !strings.Contains(uiDesc, want) {
			t.Fatalf("UI description lacks %q: %q", want, uiDesc)
		}
	}
	for _, banned := range []string{"窗口没打开时失败", "投到 OpenTone 窗口"} {
		if strings.Contains(uiDesc, banned) {
			t.Fatalf("UI description still says %q: %q", banned, uiDesc)
		}
	}

	// Every other client keeps the window wording.
	if windowDesc != presentSongsDescription(false) {
		t.Fatalf("non-UI description changed: %q", windowDesc)
	}
	for _, want := range []string{
		"投到 OpenTone 窗口", "窗口没打开时失败", "回答正文只写挑选理由", "不要再把歌名逐行写出来",
		"一次回答可以调用多次", "用户点击才执行",
	} {
		if !strings.Contains(windowDesc, want) {
			t.Fatalf("window description lacks %q: %q", want, windowDesc)
		}
	}
	if strings.Contains(windowDesc, "当前对话") {
		t.Fatalf("window description mentions the conversation: %q", windowDesc)
	}

	// The capability travels in the request header, not in initialize: a request without it gets
	// the window description even after the UI session initialized.
	out := mcpRPCHeader(t, srv, "0", "tools/list", nil)["result"].(map[string]any)["tools"].([]any)
	if got := descOf(t, out, "present_songs"); got != windowDesc {
		t.Fatalf("header \"0\" got the UI description: %q", got)
	}
}

// The card's other catalog tools must not send a UI session to the OpenTone window either. play,
// create_playlist and add_to_playlist say nothing about the window today, and the registry's
// wording is the non-UI truth, so their rows are equal for both kinds of client; download_songs
// does talk about a window confirmation, so its UI row says where that confirmation happens.
func TestMCPUIDescriptions(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	enableDownloadMCP(t, srv, true)

	plain := mcpRPC(t, srv, "tools/list", nil)["result"].(map[string]any)["tools"].([]any)
	uiList := mcpRPCUI(t, srv, true, "tools/list", nil)["result"].(map[string]any)["tools"].([]any)

	for name := range uiCatalogTools {
		if name == "present_songs" {
			continue // present_songs is not a registry row; its fork is the test above
		}
		stored, _ := srv.toolReg.LookupFor(tools.SourceMCP, name)
		windowDesc := descOf(t, plain, name)
		uiDesc := descOf(t, uiList, name)
		if uiCardListTools[name] && !strings.Contains(uiDesc, uiCardListNote) {
			t.Fatalf("%s: UI description lacks the card sentence: %q", name, uiDesc)
		}
		if windowDesc != stored.Description {
			t.Fatalf("%s: non-UI description changed: %q", name, windowDesc)
		}
		// Only the confirmation sentence is rewritten; "OpenTone 的换源和试用提示" in play is the
		// player's own behaviour and stays.
		if strings.Contains(uiDesc, "窗口") {
			t.Fatalf("%s: UI description still points at the OpenTone window: %q", name, uiDesc)
		}
		if strings.Contains(stored.Description, windowConfirmation) && !strings.Contains(uiDesc, windowConfirmUI) {
			t.Fatalf("%s: UI description lacks the confirmation: %q", name, uiDesc)
		}
		if strings.Contains(windowDesc, windowConfirmUI) {
			t.Fatalf("%s: window description got the UI wording: %q", name, windowDesc)
		}
	}

	// The three tools with nothing to fork keep the same text on both sides.
	for _, name := range []string{"play", "create_playlist", "add_to_playlist"} {
		if a, b := descOf(t, plain, name), descOf(t, uiList, name); a != b {
			t.Fatalf("%s differs between clients:\n window %q\n ui     %q", name, a, b)
		}
		if strings.Contains(descOf(t, uiList, name), "窗口") {
			t.Fatalf("%s sends a UI client to the window: %q", name, descOf(t, uiList, name))
		}
	}

	// Outside the card's catalog nothing forks: every row is the registry's description.
	for _, raw := range uiList {
		tool, _ := raw.(map[string]any)
		name := tool["name"].(string)
		if _, isCatalog := uiCatalogTools[name]; isCatalog {
			continue
		}
		stored, _ := srv.toolReg.LookupFor(tools.SourceMCP, name)
		if got, _ := tool["description"].(string); got != stored.Description {
			t.Fatalf("%s (not in the catalog) changed for a UI client: %q", name, got)
		}
	}
}

// The teeth of the fork: every catalog tool that mentions the window confirmation carries it as the
// exact windowConfirmation phrase, so a reworded description cannot silently fall out of sync and
// send a card host to a window it does not have.
func TestMCPUIDescriptionsStayInSync(t *testing.T) {
	srv := toolServer(t, t.TempDir())
	enableDownloadMCP(t, srv, true)
	if len(mcpUIDescriptions) != len(uiCatalogTools) {
		t.Fatalf("UI descriptions = %d tools, catalog = %d", len(mcpUIDescriptions), len(uiCatalogTools))
	}
	for name := range uiCatalogTools {
		uiDesc, ok := mcpUIDescriptions[name]
		if !ok || uiDesc == "" {
			t.Fatalf("%s has no UI description", name)
		}
		// present_songs' UI text names the window only to say it is not needed; the catalog tools
		// must not mention it at all.
		if name != "present_songs" && strings.Contains(uiDesc, "窗口") {
			t.Fatalf("%s: UI description points at the window: %q", name, uiDesc)
		}
		if name == "present_songs" {
			continue
		}
		stored, _ := srv.toolReg.LookupFor(tools.SourceMCP, name)
		// A window confirmation in the stored text must have been rewritten for the UI client —
		// which only happens when it is written with windowConfirmation.
		if strings.Contains(stored.Description, "窗口里") && !strings.Contains(stored.Description, windowConfirmation) {
			t.Fatalf("%s talks about the OpenTone window without windowConfirmation: %q", name, stored.Description)
		}
	}
}
