package api

import (
	"log"

	"github.com/yaw0110/opentone/sidecar/internal/download"
	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

// errTool is a tool error without a more specific code.
func errTool(msg string) error { return tools.New(tools.CodeInternal, msg, "") }

func errArgs(msg string) error { return tools.New(tools.CodeInvalidArgs, msg, "") }

func errRefExpired() error {
	return tools.New(tools.CodeRefExpired, "song_ref 已失效", "请重新搜索")
}

// errUpstream hides a platform failure behind a fixed sentence; the raw text goes to the log.
func errUpstream(what string, err error) error {
	log.Printf("tool %s: %v", what, err)
	return tools.New(tools.CodeUpstream, what+"失败", "平台暂时无法访问，请稍后重试")
}

// errInternal is our own failure (database, encoding). The raw text goes to the log.
func errInternal(what string, err error) error {
	log.Printf("tool %s: %v", what, err)
	return tools.New(tools.CodeInternal, what+"失败", "请稍后重试")
}

// downloadCodeText mirrors app/src/utils/downloadStatus.ts so agents and the
// window say the same thing for the same errorCode.
var downloadCodeText = map[string]string{
	download.CodeVIPRequired:   "该平台需要会员，无法下载。可以在『换版本』里选其它平台的版本",
	download.CodeNotFound:      "歌曲已下架或不存在",
	download.CodeNetwork:       "网络连接失败，稍后重试",
	download.CodeRateLimited:   "平台限制访问频率，稍后重试",
	download.CodeTranscode:     "转码失败",
	download.CodeFFmpegMissing: "未找到 ffmpeg，无法转码，请先安装 ffmpeg",
	download.CodeDisk:          "无法写入下载目录，检查目录权限或磁盘空间",
	download.CodeInterrupted:   "上次退出时有下载被中断",
}

// downloadErrorText is the Chinese for a download errorCode; unknown codes get a plain "下载失败".
func downloadErrorText(code string) string {
	if t, ok := downloadCodeText[code]; ok {
		return t
	}
	return "下载失败"
}

// downloadFailText classifies err like the download queue does and never returns its raw text.
func downloadFailText(err error) string {
	code := download.ClassifyError(err)
	log.Printf("tool download: %s: %v", code, err)
	if t, ok := downloadCodeText[code]; ok {
		return "下载失败：" + t
	}
	return "下载失败"
}
