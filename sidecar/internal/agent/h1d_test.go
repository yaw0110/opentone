package agent

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/agent/provider"
	"github.com/yaw0110/opentone/sidecar/internal/store"
)

func rowsOf(t *testing.T, recs ...record) []store.AgentMessage {
	t.Helper()
	var rows []store.AgentMessage
	for i, r := range recs {
		raw, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, store.AgentMessage{Seq: i + 1, Role: r.Role, Payload: raw})
	}
	return rows
}

func noteRec(text string) record {
	return record{Message: msg("user", text), UI: &recordUI{Hidden: true, Kind: NoteCardAction, Ref: "c1", Data: json.RawMessage(`{"action":"play"}`)}}
}

func callsRec(ids ...string) record {
	m := provider.Message{Role: "assistant"}
	for _, id := range ids {
		m.ToolCalls = append(m.ToolCalls, provider.ToolCall{ID: id, Type: "function", Function: provider.FunctionCall{Name: "search_songs", Arguments: `{}`}})
	}
	return record{Message: m}
}

func resultRec(id string) record {
	return record{Message: provider.Message{Role: "tool", ToolCallID: id, Content: provider.Str(`{}`)}}
}

func shape(msgs []provider.Message) string {
	var parts []string
	for _, m := range msgs {
		switch m.Role {
		case "tool":
			parts = append(parts, "tool:"+m.ToolCallID)
		case "assistant":
			if len(m.ToolCalls) > 0 {
				parts = append(parts, "assistant+calls")
			} else {
				parts = append(parts, "assistant:"+m.Text())
			}
		default:
			parts = append(parts, m.Role+":"+m.Text())
		}
	}
	return strings.Join(parts, " ")
}

// A note written while a tool round is still open (after the assistant's calls, before some results)
// goes behind that round: a user message between a call and its result is a 400 at every provider.
func TestH1dNoteInTheMiddleOfAToolRoundWaitsForTheResults(t *testing.T) {
	got := shape(modelMessages(rowsOf(t,
		record{Message: msg("user", "找歌")},
		callsRec("a", "b"),
		noteRec("N1"),
		resultRec("a"),
		noteRec("N2"),
		resultRec("b"),
		record{Message: msg("assistant", "好")},
	)))
	want := "user:找歌 assistant+calls tool:a tool:b user:N1 user:N2 assistant:好"
	if got != want {
		t.Fatalf("\n got %s\nwant %s", got, want)
	}
}

// A round that never finished (the turn was cancelled or the app quit): its missing results are
// filled in, and the note still comes after them.
func TestH1dNoteAfterAnUnfinishedRound(t *testing.T) {
	cases := []struct {
		name string
		recs []record
		want string
	}{
		{"result missing, next user message", []record{
			{Message: msg("user", "找歌")}, callsRec("a", "b"), resultRec("a"), noteRec("N1"), {Message: msg("user", "算了")},
		}, "user:找歌 assistant+calls tool:a tool:b user:N1 user:算了"},
		{"no result at all, note last", []record{
			{Message: msg("user", "找歌")}, callsRec("a"), noteRec("N1"),
		}, "user:找歌 assistant+calls tool:a user:N1"},
		{"no round open: the note stays where it is", []record{
			{Message: msg("user", "找歌")}, callsRec("a"), resultRec("a"), {Message: msg("assistant", "好")}, noteRec("N1"), {Message: msg("user", "再来")},
		}, "user:找歌 assistant+calls tool:a assistant:好 user:N1 user:再来"},
	}
	for _, tc := range cases {
		if got := shape(modelMessages(rowsOf(t, tc.recs...))); got != tc.want {
			t.Fatalf("%s:\n got %s\nwant %s", tc.name, got, tc.want)
		}
	}
}

// Notes only ever append or move later: what an earlier request held is still the start of the next.
func TestH1dNotesKeepEarlierRequestsAsPrefixes(t *testing.T) {
	recs := []record{
		{Message: msg("user", "找歌")}, callsRec("a", "b"), noteRec("N1"), resultRec("a"), resultRec("b"),
		{Message: msg("assistant", "好")}, noteRec("N2"), {Message: msg("user", "再来")},
	}
	// the requests of a live turn are built when every result of the round is in
	for _, cut := range []int{1, 5, 6, 7, 8} {
		prev := modelMessages(rowsOf(t, recs[:cut]...))
		next := modelMessages(rowsOf(t, recs...))
		if len(prev) > len(next) {
			t.Fatalf("cut %d: shorter", cut)
		}
		for i := range prev {
			a, _ := json.Marshal(prev[i])
			b, _ := json.Marshal(next[i])
			if string(a) != string(b) {
				t.Fatalf("cut %d: message %d changed:\n%s\n%s", cut, i, a, b)
			}
		}
	}
}

func TestH1dNotesAreHiddenFromTheChatAndListed(t *testing.T) {
	rows := rowsOf(t, record{Message: msg("user", "找歌")}, noteRec("用户在歌曲卡片上：播放全部（3 首）"), record{Message: msg("assistant", "好")})
	if ui := toUI(rows); len(ui) != 2 || ui[0].Text != "找歌" || ui[1].Role != "assistant" {
		t.Fatalf("chat %+v", ui)
	}
	notes := toNotes(rows)
	if len(notes) != 1 || notes[0].Seq != 2 || notes[0].Kind != NoteCardAction || notes[0].Ref != "c1" || string(notes[0].Data) != `{"action":"play"}` ||
		notes[0].Text != "用户在歌曲卡片上：播放全部（3 首）" {
		t.Fatalf("notes %+v", notes)
	}
	// a wrap-up hint is hidden too, but it is not a note
	hint := record{Message: msg("user", "（OpenTone 提示）"), UI: &recordUI{Hidden: true}}
	if got := toNotes(rowsOf(t, hint)); len(got) != 0 {
		t.Fatalf("wrap-up hint listed: %+v", got)
	}
}
