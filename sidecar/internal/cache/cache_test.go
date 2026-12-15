package cache

import (
	"strconv"
	"testing"
	"time"
)

func TestTTLExpiresAndEvicts(t *testing.T) {
	c := New[int](20*time.Millisecond, 3)
	for i := 0; i < 5; i++ {
		c.Set(strconv.Itoa(i), i)
	}
	if c.Len() != 3 {
		t.Fatalf("len = %d, want 3", c.Len())
	}
	if _, ok := c.Get("0"); ok {
		t.Fatal("oldest entry should be evicted")
	}
	if v, ok := c.Get("4"); !ok || v != 4 {
		t.Fatalf("got %v %v", v, ok)
	}
	c.Get("2") // touch: 2 becomes most recent
	c.Set("5", 5)
	if _, ok := c.Get("3"); ok {
		t.Fatal("least recently used entry should be evicted")
	}
	time.Sleep(30 * time.Millisecond)
	if _, ok := c.Get("5"); ok {
		t.Fatal("entry should expire")
	}
	if c.Len() != 2 {
		t.Fatalf("expired entry not removed on Get: len = %d", c.Len())
	}
}
