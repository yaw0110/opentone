package sharecmd

import (
	"bytes"
	"strings"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/setup"
)

func TestShare(t *testing.T) {
	const env = "DEEPSEEK_API_KEY=sk-share-test\n"
	var out, errs bytes.Buffer
	if c := run([]string{"--subscribe", "https://example.com/plugins.json", "-"}, strings.NewReader(env), &out, &errs); c != 0 {
		t.Fatalf("exit %d: %s", c, errs.String())
	}
	lines := strings.Fields(out.String())
	if len(lines) != 2 || lines[1] != "opentone://setup?code="+lines[0] {
		t.Fatalf("out: %q", out.String())
	}
	b, err := setup.OpenCode(lines[0])
	if err != nil || b != (setup.Bundle{Subscribe: "https://example.com/plugins.json", Text: env}) {
		t.Fatalf("%+v %v", b, err)
	}
	if strings.Contains(out.String()+errs.String(), "sk-share") {
		t.Fatal("the key was printed")
	}
}

func TestShareRefuses(t *testing.T) {
	for _, c := range []struct {
		args []string
		in   string
	}{
		{nil, ""}, {[]string{"--subscribe"}, ""}, {[]string{"--subscribe", "http://example.com/p.json"}, ""},
		{[]string{"--what"}, ""}, {[]string{"-"}, "just some words"}, {[]string{"/nonexistent/x.env"}, ""},
	} {
		var out, errs bytes.Buffer
		if run(c.args, strings.NewReader(c.in), &out, &errs) == 0 || out.Len() != 0 || errs.Len() == 0 {
			t.Errorf("%v: out %q err %q", c.args, out.String(), errs.String())
		}
	}
}
