package provider

import (
	"encoding/json"
	"testing"
)

func mustUsage(t *testing.T, raw string) Usage {
	t.Helper()
	var u Usage
	if err := json.Unmarshal([]byte(raw), &u); err != nil {
		t.Fatal(err)
	}
	return u
}

func TestUsageNormalizeOpenAI(t *testing.T) {
	u := mustUsage(t, `{"prompt_tokens":100,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":80,"cache_write_tokens":10}}`)
	if u.Cached != 80 || u.CacheWrite != 10 || !u.CacheReported {
		t.Fatalf("%+v", u)
	}
}

func TestUsageNormalizeDeepSeek(t *testing.T) {
	u := mustUsage(t, `{"prompt_tokens":50,"completion_tokens":1,"prompt_cache_hit_tokens":40}`)
	if u.Cached != 40 || !u.CacheReported || u.CacheWrite != 0 {
		t.Fatalf("%+v", u)
	}
}

func TestUsageNormalizeZeroCachedReported(t *testing.T) {
	u := mustUsage(t, `{"prompt_tokens":10,"prompt_tokens_details":{"cached_tokens":0}}`)
	if !u.CacheReported || u.Cached != 0 {
		t.Fatalf("%+v", u)
	}
}

func TestUsageNormalizeNone(t *testing.T) {
	u := mustUsage(t, `{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}`)
	if u.CacheReported {
		t.Fatalf("%+v", u)
	}
}

func TestUsageAdd(t *testing.T) {
	var a, b Usage
	a.Add(&Usage{PromptTokens: 1, Cached: 2, CacheReported: true})
	b.Add(&Usage{PromptTokens: 3, CacheWrite: 1, CacheReported: false})
	a.Add(&b)
	if a.PromptTokens != 4 || a.Cached != 2 || a.CacheWrite != 1 || !a.CacheReported {
		t.Fatalf("%+v", a)
	}
}

// Usage stored in agent_messages is read back with the same type: the cache fields must survive.
func TestUsageRoundTripKeepsCache(t *testing.T) {
	in := Usage{PromptTokens: 100, CompletionTokens: 5, TotalTokens: 105, Cached: 64, CacheWrite: 3, CacheReported: true}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out Usage
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if out != in {
		t.Fatalf("round trip: %+v -> %s -> %+v", in, raw, out)
	}
}
