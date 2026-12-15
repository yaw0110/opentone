package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
)

// The external agent credential (D-31). It is the only token written to
// mcp-runtime.json, so the MCP bridge and the command line carry it. It is good
// for /mcp and /api/tools* only, never acts as source app, and is refused while
// the [mcp] switch is off. Switching MCP off replaces it, so a copy taken from
// an old runtime file stops working.

type agentCredKey struct{}

func randomToken() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand does not fail on supported platforms
	}
	return hex.EncodeToString(b)
}

// AgentToken is the current external agent credential.
func (s *Server) AgentToken() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.agentToken
}

func (s *Server) rotateAgentToken() {
	s.mu.Lock()
	s.agentToken = randomToken()
	s.mu.Unlock()
}

func tokenEq(a, b string) bool {
	return a != "" && b != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func (s *Server) isMainToken(tok string) bool { return tokenEq(tok, s.token) }

// isAgentToken only looks at the header: the agent credential never travels in a URL.
func (s *Server) isAgentToken(r *http.Request) bool {
	return tokenEq(r.Header.Get("X-Token"), s.AgentToken())
}

func (s *Server) mcpUsable() bool {
	return !s.embedded && s.cfg != nil && s.cfg.Get().MCP.On()
}

// viaAgentCred reports whether the request came in on the external agent credential.
func viaAgentCred(r *http.Request) bool {
	v, _ := r.Context().Value(agentCredKey{}).(bool)
	return v
}

// toolAuth is auth for the app token, and also lets the external agent
// credential through (marked in the context) while MCP is on.
func (s *Server) toolAuth(next http.HandlerFunc) http.HandlerFunc {
	main := s.auth(next)
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.isAgentToken(r) {
			main(w, r)
			return
		}
		if !s.mcpUsable() {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "mcp_disabled"})
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), agentCredKey{}, true)))
	}
}
