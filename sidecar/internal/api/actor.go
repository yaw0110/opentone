package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/yaw0110/opentone/sidecar/internal/store"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

// Who made a change is written on the row (created_by / updated_by / deleted_by):
//
//	the in-app assistant   its session id
//	the user by hand       "user"
//	an external agent      "mcp:<client name>" (just "mcp" when the client did not say)
//	the command line       "cli"
//	import, migration      "system"
//
// Playlist writes that an agent asks for are executed by the window, so the window repeats who
// asked in a header of its own request: X-OpenTone-Session for the assistant, X-OpenTone-Actor
// for everything else it was told about in the command (cmd.by).
const (
	headerSession = "X-OpenTone-Session"
	headerActor   = "X-OpenTone-Actor"
)

var sessionIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// actorOf is the actor of one HTTP request: a valid session header wins, then a valid actor
// header (cli, system, mcp:<name>, the name URL-escaped), otherwise the user.
func actorOf(r *http.Request) string {
	if id := strings.TrimSpace(r.Header.Get(headerSession)); id != "" && sessionIDRe.MatchString(id) {
		return id
	}
	switch v := strings.TrimSpace(r.Header.Get(headerActor)); {
	case v == store.ActorCLI || v == store.ActorSystem || v == "mcp":
		return v
	case strings.HasPrefix(v, "mcp:"):
		name, err := url.PathUnescape(strings.TrimPrefix(v, "mcp:"))
		if err != nil {
			return "mcp"
		}
		if name = cleanClientField(name); name != "" {
			return "mcp:" + name
		}
		return "mcp"
	}
	return store.ActorUser
}

// actorFor is the actor of a tool call: the session for the in-app assistant, mcp:<last client>
// for /mcp, cli for the command line.
func (s *Server) actorFor(c tools.Caller) string {
	switch c.Source {
	case tools.SourceApp:
		if c.SessionID != "" {
			return c.SessionID
		}
		return store.ActorUser
	case tools.SourceMCP:
		if cl := s.lastMCPClient(); cl != nil && cl.Name != "" {
			return "mcp:" + cl.Name
		}
		return "mcp"
	case tools.SourceCLI:
		return store.ActorCLI
	}
	return store.ActorUser
}

// actorForCtx is actorFor for the caller Invoke put in ctx (the user when there is none).
func (s *Server) actorForCtx(c tools.Caller, ok bool) string {
	if !ok {
		return store.ActorUser
	}
	return s.actorFor(c)
}

// actorHeaderValue is what the window sends in X-OpenTone-Actor for an actor that is not a session.
func actorHeaderValue(by string) string {
	if strings.HasPrefix(by, "mcp:") {
		return "mcp:" + url.PathEscape(strings.TrimPrefix(by, "mcp:"))
	}
	return by
}

// putBy writes <key> = who (an actor, see above) and, when who is an assistant session that still
// exists, <key>_title = its title, so the model can read that conversation (list_sessions /
// read_session) to learn how the row came to be. titles caches lookups for one result.
func (s *Server) putBy(row map[string]any, key, by string, titles map[string]string) {
	if by == "" {
		return
	}
	row[key] = by
	if t := s.sessionTitle(by, titles); t != "" {
		row[key+"_title"] = t
	}
}

func (s *Server) sessionTitle(by string, titles map[string]string) string {
	if by == store.ActorUser || by == store.ActorSystem || by == store.ActorCLI || strings.HasPrefix(by, "mcp") || s.db == nil {
		return ""
	}
	if t, ok := titles[by]; ok {
		return t
	}
	title := ""
	if sess, err := s.db.AgentSession(by); err == nil && sess != nil {
		title = sess.Title
	}
	titles[by] = title
	return title
}

// markSongAuthors adds "added_by" to the entries of model["songs"] whose row was written by someone
// other than the playlist's creator. authors is parallel to the listed songs.
func (s *Server) markSongAuthors(model map[string]any, creator string, authors []string, titles map[string]string) {
	list, ok := model["songs"].([]slimSong)
	if !ok {
		return
	}
	out := make([]map[string]any, 0, len(list))
	changed := false
	for i, sg := range list {
		b, _ := json.Marshal(sg)
		var row map[string]any
		_ = json.Unmarshal(b, &row)
		if i < len(authors) && authors[i] != "" && authors[i] != creator {
			s.putBy(row, "added_by", authors[i], titles)
			changed = true
		}
		out = append(out, row)
	}
	if changed {
		model["songs"] = out
	}
}
