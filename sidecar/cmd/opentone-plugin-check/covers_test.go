package main

import (
	"errors"
	"testing"
)

func TestJudgeCovers(t *testing.T) {
	rows := func(with, without int) []string {
		out := make([]string, with+without)
		for i := range with {
			out[i] = "https://x/a.jpg"
		}
		return out
	}
	size := func(n int) func(string) (int, error) { return func(string) (int, error) { return n, nil } }
	broken := func(string) (int, error) { return 0, errors.New("404") }
	for _, c := range []struct {
		name   string
		covers []string
		get    func(string) (int, error)
		want   bool
	}{
		{"all good", rows(30, 0), size(50 << 10), true},
		{"a few missing", rows(27, 3), size(50 << 10), true},
		{"kuwo before the fix", rows(4, 26), size(17 << 10), false},
		{"none", rows(0, 4), size(1), false},
		{"netease before the fix", rows(30, 0), size(701 << 10), false},
		{"do not load", rows(30, 0), broken, false},
	} {
		if ok, detail := judgeCovers(c.covers, c.get); ok != c.want {
			t.Errorf("%s: got %v (%s)", c.name, ok, detail)
		}
	}
}
