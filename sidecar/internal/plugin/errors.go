package plugin

import (
	"errors"
	"fmt"
)

// Error codes. The first five are what a plugin may throw with ot.error(code, msg);
// the rest are raised by the host.
const (
	CodeNotFound    = "not_found"
	CodeVIPRequired = "vip_required"
	CodeRateLimited = "rate_limited"
	CodeNetwork     = "network"
	CodeUnsupported = "unsupported"

	CodeTimeout   = "plugin_timeout"
	CodeBusy      = "plugin_busy"
	CodePaused    = "plugin_paused"
	CodeBadResult = "plugin_bad_result"
	CodeScript    = "plugin_error"
	CodeLoad      = "plugin_load"
	CodeCanceled  = "canceled"
)

var pluginCodes = map[string]bool{CodeNotFound: true, CodeVIPRequired: true, CodeRateLimited: true,
	CodeNetwork: true, CodeUnsupported: true}

var codeText = map[string]string{
	CodeNotFound:    "没有找到",
	CodeVIPRequired: "需要会员",
	CodeRateLimited: "请求太频繁，稍后再试",
	CodeNetwork:     "网络请求失败",
	CodeUnsupported: "这个音源不支持该操作",
	CodeTimeout:     "音源插件超时",
	CodeBusy:        "音源插件忙（有调用卡住了），稍后再试",
	CodePaused:      "音源插件连续失败，暂停一会儿",
	CodeBadResult:   "音源插件返回的数据不合格",
	CodeScript:      "音源插件出错",
	CodeLoad:        "音源插件加载失败",
	CodeCanceled:    "已取消",
}

// BuiltinJamendo is the one plugin carried in the binary. Its rate-limit text is OpenTone's own
// (the public client_id ran out), so it is shown as written; every other plugin's message stays in
// the log, as the spec promises.
const BuiltinJamendo = "jamendo-cc"

// jamendoQuotaText is what a rate-limited bundled Jamendo source shows (TASK-O1 R10).
const jamendoQuotaText = "公用 client_id 的额度用完或已失效。去「设置 → 音源 → Jamendo → 设置」填自己的，在 developer.jamendo.com 免费申请自己的 client_id 填在那里"

// Error is a failed plugin call. Error() is the user-facing Chinese text; Detail (the plugin's
// own message or the host's diagnosis) only goes to the log and to plugin authors.
type Error struct {
	Plugin string
	Code   string
	Detail string
}

func (e *Error) Error() string {
	// the bundled Jamendo source's shared client_id ran out: say what to do. The text is the host's own,
	// never the plugin's Detail, so a third-party plugin installed under the same id cannot put its
	// words in front of the user.
	if e.Code == CodeRateLimited && e.Plugin == BuiltinJamendo {
		return jamendoQuotaText
	}
	t := codeText[e.Code]
	if t == "" {
		t = codeText[CodeScript]
	}
	return t
}

// ErrorCode implements provider.CodedError.
func (e *Error) ErrorCode() string { return e.Code }

// Log is the line written to the sidecar log.
func (e *Error) Log() string {
	return fmt.Sprintf("plugin %s: %s: %s", e.Plugin, e.Code, e.Detail)
}

// CodeOf returns the plugin error code of err, or "".
func CodeOf(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func newErr(plugin, code, format string, a ...any) *Error {
	return &Error{Plugin: plugin, Code: code, Detail: fmt.Sprintf(format, a...)}
}
