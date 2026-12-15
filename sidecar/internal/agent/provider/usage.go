package provider

import "encoding/json"

// Usage is what the provider reported, if anything. Cached/CacheWrite are
// normalized from vendor-specific fields; CacheReported distinguishes「报了 0」
// from「没报」.
type Usage struct {
	PromptTokens     int  `json:"prompt_tokens"`
	CompletionTokens int  `json:"completion_tokens"`
	TotalTokens      int  `json:"total_tokens"`
	Cached           int  `json:"cached,omitempty"`
	CacheWrite       int  `json:"cache_write,omitempty"`
	CacheReported    bool `json:"cacheReported"`
}

func (u *Usage) Add(o *Usage) {
	if o == nil {
		return
	}
	u.PromptTokens += o.PromptTokens
	u.CompletionTokens += o.CompletionTokens
	u.TotalTokens += o.TotalTokens
	u.Cached += o.Cached
	u.CacheWrite += o.CacheWrite
	u.CacheReported = u.CacheReported || o.CacheReported
}

// UnmarshalJSON accepts OpenAI prompt_tokens_details, DeepSeek prompt_cache_hit_tokens, etc.
func (u *Usage) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	type nums struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	}
	var n nums
	if err := json.Unmarshal(data, &n); err != nil {
		return err
	}
	u.PromptTokens = n.PromptTokens
	u.CompletionTokens = n.CompletionTokens
	u.TotalTokens = n.TotalTokens

	gotCached := false
	if v, ok := raw["prompt_tokens_details"]; ok {
		var det struct {
			Cached     *int `json:"cached_tokens"`
			CacheWrite *int `json:"cache_write_tokens"`
		}
		if json.Unmarshal(v, &det) == nil {
			if det.Cached != nil {
				u.CacheReported = true
				u.Cached = *det.Cached
				gotCached = true
			}
			if det.CacheWrite != nil {
				u.CacheReported = true
				u.CacheWrite = *det.CacheWrite
			}
		}
	}
	if v, ok := raw["prompt_cache_hit_tokens"]; ok {
		u.CacheReported = true
		if !gotCached {
			_ = json.Unmarshal(v, &u.Cached)
			gotCached = true
		}
	}
	// Our own stored form (agent_messages payloads): cached / cache_write / cacheReported.
	if v, ok := raw["cacheReported"]; ok {
		var b bool
		if json.Unmarshal(v, &b) == nil && b {
			u.CacheReported = true
		}
	}
	if v, ok := raw["cached"]; ok && !gotCached {
		_ = json.Unmarshal(v, &u.Cached)
	}
	if v, ok := raw["cache_write"]; ok && u.CacheWrite == 0 {
		_ = json.Unmarshal(v, &u.CacheWrite)
	}
	return nil
}

func usageFromChunk(data []byte) *Usage {
	var u Usage
	if json.Unmarshal(data, &u) != nil {
		return nil
	}
	// Reject empty object without token fields.
	if u.PromptTokens == 0 && u.CompletionTokens == 0 && u.TotalTokens == 0 && !u.CacheReported {
		var raw map[string]json.RawMessage
		if json.Unmarshal(data, &raw) != nil || len(raw) == 0 {
			return nil
		}
		// Has extension fields only — still attempt normalization above.
		if !u.CacheReported {
			return nil
		}
	}
	if u.TotalTokens == 0 && (u.PromptTokens != 0 || u.CompletionTokens != 0) {
		u.TotalTokens = u.PromptTokens + u.CompletionTokens
	}
	out := u
	return &out
}
