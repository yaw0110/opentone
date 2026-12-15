package api

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"testing"

	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

func TestDownloadFailTextHidesRawError(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{fmt.Errorf("open /Users/me/Music/x.part: %w", syscall.ENOSPC), "下载失败：无法写入下载目录，检查目录权限或磁盘空间"},
		{errors.New("download http 403 from https://cdn.example/secret?token=abc"), "下载失败：平台限制访问频率，稍后重试"},
		{errors.New("song not found: id 123"), "下载失败：歌曲已下架或不存在"},
		{errors.New("something odd at /Users/me/x"), "下载失败"},
	}
	for _, tc := range cases {
		got := downloadFailText(tc.err)
		if got != tc.want || strings.Contains(got, "/Users") || strings.Contains(got, "token") {
			t.Fatalf("%v → %q", tc.err, got)
		}
	}
	if downloadErrorText("") != "下载失败" || downloadErrorText("interrupted") != "上次退出时有下载被中断" {
		t.Fatal("code text")
	}
}

func TestUpstreamAndInternalErrorsHideRaw(t *testing.T) {
	for _, err := range []error{
		errUpstream("获取歌词", errors.New("dial tcp 1.2.3.4:443: i/o timeout")),
		errInternal("读取歌单", errors.New("sqlite: /Users/me/db locked")),
	} {
		te := err.(*tools.ToolError)
		if strings.Contains(te.Text(), "dial") || strings.Contains(te.Text(), "/Users") || te.Hint == "" {
			t.Fatalf("leak %+v", te)
		}
	}
	// Texts that existed before the Message/Hint split stay byte-identical over MCP.
	for got, want := range map[string]string{
		errRefExpired().(*tools.ToolError).Text(): "song_ref 已失效，请重新搜索",
		errUIOffline().(*tools.ToolError).Text():  agentUIOffline,
	} {
		if got != want {
			t.Fatalf("%q != %q", got, want)
		}
	}
}
