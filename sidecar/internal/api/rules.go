package api

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/yaw0110/opentone/sidecar/internal/rules"
	"github.com/yaw0110/opentone/sidecar/internal/store"
	"github.com/yaw0110/opentone/sidecar/internal/util"
)

// engine loads stored rules plus the keyword and song blacklists, which are
// evaluated as builtin rules. A read error contributes nothing, same as the
// old blacklist loader.
func (s *Server) engine() rules.Engine {
	var list []rules.Rule
	if rows, err := s.db.ListFilterRules(); err == nil {
		for _, row := range rows {
			var conds []rules.Condition
			if json.Unmarshal(row.Conditions, &conds) != nil {
				continue
			}
			list = append(list, rules.Rule{
				ID: row.ID, Name: row.Name, Enabled: row.Enabled,
				Match: row.Match, Action: row.Action, Conditions: conds,
			})
		}
	}
	if bl, err := s.db.Blacklist(); err == nil {
		for _, k := range bl.Keywords {
			list = append(list, rules.KeywordRule(k))
		}
		for _, song := range bl.Songs {
			list = append(list, rules.SongRule(song.Source, song.ID, song.Name))
		}
	}
	return rules.New(list)
}

func (s *Server) hides(song util.Song, asked string) bool {
	return s.engine().Evaluate(ruleSong(song), rules.Context{Query: asked}) == rules.Hide
}

func ruleSong(s util.Song) rules.Song {
	plat := s.Platform
	if plat == "" {
		plat = s.Source
	}
	return rules.Song{
		Key: ruleKey(s), Title: s.Name, Artist: s.Artist, Album: s.Album,
		Duration: s.Duration, Platform: plat, VIP: s.Vip || s.IsVIP,
	}
}

func ruleKey(s util.Song) string {
	src := s.Source
	if src == "" {
		src = s.Platform
	}
	return src + ":" + s.ID
}

// applySearchRules drops hidden songs and reports the keys of demoted ones.
// The input slice is not modified: it may be a cached search page.
func applySearchRules(songs []util.Song, eng rules.Engine, q string) ([]util.Song, []string) {
	out := make([]util.Song, 0, len(songs))
	var hits []string
	ctx := rules.Context{Query: q}
	for _, song := range songs {
		switch eng.Evaluate(ruleSong(song), ctx) {
		case rules.Hide:
			continue
		case rules.Demote:
			hits = append(hits, ruleKey(song))
			out = append(out, song)
		default:
			out = append(out, song)
		}
	}
	return out, hits
}

func (s *Server) handleRulesGet(w http.ResponseWriter, r *http.Request) {
	s.writeRules(w)
}

func (s *Server) handleRulesPost(w http.ResponseWriter, r *http.Request) {
	rule, ok := s.readRule(w, r)
	if !ok {
		return
	}
	id, err := newRuleID()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	rule.ID = id
	if err := s.storeRule(rule, false); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.writeRules(w)
}

func (s *Server) handleRulePut(w http.ResponseWriter, r *http.Request) {
	rule, ok := s.readRule(w, r)
	if !ok {
		return
	}
	rule.ID = r.PathValue("id")
	if rule.ID == "" {
		writeRuleErr(w, &rules.Invalid{Reason: "缺少规则 id"})
		return
	}
	if err := s.storeRule(rule, true); err != nil {
		writeRuleErr(w, err)
		return
	}
	s.writeRules(w)
}

func (s *Server) handleRuleDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.db.DeleteFilterRule(r.PathValue("id")); err != nil {
		writeRuleErr(w, err)
		return
	}
	s.writeRules(w)
}

func (s *Server) readRule(w http.ResponseWriter, r *http.Request) (rules.Rule, bool) {
	body, ok := readBody(w, r)
	if !ok {
		return rules.Rule{}, false
	}
	var rule rules.Rule
	if json.Unmarshal(body, &rule) != nil {
		writeRuleErr(w, &rules.Invalid{Reason: "规则格式不对"})
		return rules.Rule{}, false
	}
	if err := rules.Validate(&rule); err != nil {
		writeRuleErr(w, err)
		return rules.Rule{}, false
	}
	return rule, true
}

func (s *Server) storeRule(rule rules.Rule, update bool) error {
	raw, err := json.Marshal(rule.Conditions)
	if err != nil {
		return err
	}
	row := store.FilterRule{
		ID: rule.ID, Name: rule.Name, Enabled: rule.Enabled,
		Match: rule.Match, Action: rule.Action, Conditions: raw,
	}
	if update {
		return s.db.UpdateFilterRule(row)
	}
	return s.db.InsertFilterRule(row)
}

func (s *Server) writeRules(w http.ResponseWriter) {
	rows, err := s.db.ListFilterRules()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": rows})
}

func writeRuleErr(w http.ResponseWriter, err error) {
	var inv *rules.Invalid
	if errors.As(err, &inv) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"reason": inv.Reason})
		return
	}
	if errors.Is(err, store.ErrRuleMissing) {
		writeJSON(w, http.StatusNotFound, map[string]string{"reason": "规则不存在"})
		return
	}
	http.Error(w, err.Error(), http.StatusInternalServerError)
}

func newRuleID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
