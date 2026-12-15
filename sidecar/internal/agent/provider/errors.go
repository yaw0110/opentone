package provider

import (
	"errors"
	"fmt"
	"strings"
)

// Stable error codes for model failures. The message is Chinese for the user;
// the raw upstream text only goes to the log (without the key).
const (
	CodeAuth         = "model_auth"          // 401/403
	CodeNotFound     = "model_not_found"     // 404
	CodeRateLimited  = "model_rate_limited"  // 429 that is not about money
	CodeQuota        = "model_quota"         // 402, or a 4xx/stream error about balance or quota
	CodeServer       = "model_server"        // 5xx or an error object in the stream
	CodeUnreachable  = "model_unreachable"   // timeout, refused, DNS
	CodeBadRequest   = "model_bad_request"   // other 4xx (often: model lacks tool calling)
	CodeContextLimit = "model_context_limit" // prompt exceeds model context
	CodeBadResponse  = "model_bad_response"  // not an OpenAI stream, or it broke off
	CodeNotConfig    = "model_not_configured"
)

// Error is a classified model failure.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint"`
	Status  int    `json:"-"`
	// Transient: the same request may well succeed shortly (5xx, a plain 429, a dropped
	// connection). The runtime retries only these, and only before any text reached the user.
	Transient bool `json:"-"`
}

// Retryable reports whether the request is worth sending again (D-40). Money, keys, a wrong
// address or model and bad requests are not: retrying only makes the user wait.
func Retryable(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Transient
}

// quotaWords mark an upstream error about balance or quota. They are matched before anything
// is retried: such an error does not go away in seconds.
var quotaWords = []string{
	"insufficient_quota", "insufficient quota", "insufficient balance", "insufficient_balance",
	"exceeded your current quota", "quota exceeded", "quota_exceeded", "billing", "payment required",
	"余额", "欠费", "额度不足", "额度已用完", "额度用完",
}

func aboutQuota(body string) bool {
	s := strings.ToLower(body)
	for _, w := range quotaWords {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

func errQuota(status int) *Error {
	return &Error{Code: CodeQuota, Message: "模型服务余额不足或额度已用完", Hint: "请检查模型服务的账户余额", Status: status}
}

func (e *Error) Error() string {
	if e.Hint == "" {
		return e.Message
	}
	return e.Message + "，" + e.Hint
}

// ContextLengthExceeded reports whether an HTTP error body looks like context overflow.
func ContextLengthExceeded(status int, body string) bool {
	if status != 400 {
		return false
	}
	s := strings.ToLower(body)
	if strings.Contains(s, "context length") || strings.Contains(s, "maximum context") ||
		strings.Contains(s, "too long") || strings.Contains(s, "上下文") {
		return true
	}
	return false
}

// ErrFor classifies an HTTP error response.
func ErrFor(status int, body string) *Error { return errFor(status, body) }

func errFor(status int, body string) *Error {
	if ContextLengthExceeded(status, body) {
		return &Error{
			Code: CodeContextLimit, Message: "对话上下文已超过模型上限", Hint: "将尝试压缩后重试；仍失败请缩短对话或调大上下文窗口", Status: status,
		}
	}
	if status == 402 || (status >= 400 && status < 500 && aboutQuota(body)) {
		return errQuota(status)
	}
	switch {
	case status == 401 || status == 403:
		return &Error{Code: CodeAuth, Message: "Key 无效或无权限", Hint: "请在模型设置里检查 Key", Status: status}
	case status == 404:
		return &Error{Code: CodeNotFound, Message: "接口地址或模型名不对", Hint: "请在模型设置里检查接口地址和模型名", Status: status}
	case status == 429:
		return &Error{Code: CodeRateLimited, Message: "模型服务请求太频繁", Hint: "请稍后重试", Status: status, Transient: true}
	case status >= 500:
		return &Error{Code: CodeServer, Message: "模型服务出错", Hint: "请稍后重试", Status: status, Transient: true}
	default:
		return &Error{Code: CodeBadRequest, Message: fmt.Sprintf("模型服务拒绝了请求（%d）", status), Hint: "请检查模型名，或换一个支持工具调用的模型", Status: status}
	}
}

// errInStream classifies an error object that arrived inside the stream.
func errInStream(raw string) *Error {
	if aboutQuota(raw) {
		return errQuota(0)
	}
	return &Error{Code: CodeServer, Message: "模型服务出错", Hint: "请稍后重试", Transient: true}
}

func errUnreachable() *Error {
	return &Error{Code: CodeUnreachable, Message: "连不上模型服务", Hint: "请检查接口地址和网络", Transient: true}
}

func errBroken() *Error {
	return &Error{Code: CodeBadResponse, Message: "模型服务的回复中途断开", Hint: "请重试", Transient: true}
}

func errBadStream() *Error {
	return &Error{Code: CodeBadResponse, Message: "模型服务的回复无法解析", Hint: "请确认接口是 OpenAI 兼容的"}
}

// ErrNotConfigured is returned before any request when the settings are incomplete.
func ErrNotConfigured() *Error {
	return &Error{Code: CodeNotConfig, Message: "还没有设置模型", Hint: "请先在模型设置里填写接口地址和模型名"}
}
