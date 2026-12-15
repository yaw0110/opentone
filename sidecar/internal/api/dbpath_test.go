package api_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/provider"
)

func TestExplicitDataDirKeepsDatabase(t *testing.T) {
	_, _, data := newServer(t, provider.NewRegistry(&provider.Fake{IDVal: "qq", NameVal: "QQ"}))
	if _, err := os.Stat(filepath.Join(data, "opentone.db")); err != nil {
		t.Fatal(err)
	}
}
