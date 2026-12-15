package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSubcommandIgnoresArgv0(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "config.toml")
	sink, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = sink
	t.Cleanup(func() {
		os.Stderr = old
		_ = sink.Close()
	})
	for _, argv0 := range []string{"opentone", "opentone-sidecar", "/tmp/My Apps/opentone"} {
		code, ok := subcommand([]string{argv0, "tools", "--config", cfg})
		if !ok || code != 3 {
			t.Fatalf("%s ok=%v code=%d", argv0, ok, code)
		}
	}
	if _, ok := subcommand([]string{"opentone"}); ok {
		t.Fatal("bare argv should start the server")
	}
	if _, ok := subcommand([]string{"/tmp/opentone", "--port", "1"}); ok {
		t.Fatal("flags are not subcommands")
	}
}
