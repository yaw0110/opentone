package download

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"github.com/yaw0110/opentone/sidecar/internal/provider"
)

const (
	CodeVIPRequired   = "vip_required"
	CodeNotFound      = "not_found"
	CodeNetwork       = "network"
	CodeRateLimited   = "rate_limited"
	CodeTranscode     = "transcode"
	CodeFFmpegMissing = "ffmpeg_missing"
	CodeDisk          = "disk"
	CodeInterrupted   = "interrupted"
	CodeUnknown       = "unknown"
)

var errInterrupted = errors.New("interrupted")

// download http 403 / status 429 / status: 500
var httpStatusRE = regexp.MustCompile(`(?i)\b(?:download http|status)\s*[:=]?\s*(\d{3})\b`)

// ClassifyError maps a download or export failure to a stable code.
// Typed errors win; provider error text is only a fallback.
func ClassifyError(err error) string {
	if err == nil {
		return CodeUnknown
	}
	if errors.Is(err, errInterrupted) {
		return CodeInterrupted
	}
	var coded provider.CodedError
	if errors.As(err, &coded) {
		switch c := coded.ErrorCode(); c {
		case CodeNotFound, CodeVIPRequired, CodeRateLimited, CodeNetwork:
			return c
		case "plugin_timeout":
			return CodeNetwork
		}
	}
	if errors.Is(err, exec.ErrNotFound) {
		return CodeFFmpegMissing
	}
	if isDisk(err) {
		return CodeDisk
	}
	if isNetwork(err) {
		return CodeNetwork
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return CodeTranscode
	}
	return classifyErrorText(err.Error())
}

func isDisk(err error) bool {
	return errors.Is(err, syscall.ENOSPC) ||
		errors.Is(err, syscall.EDQUOT) ||
		errors.Is(err, syscall.EROFS) ||
		errors.Is(err, syscall.EACCES) ||
		errors.Is(err, syscall.EPERM) ||
		errors.Is(err, syscall.EIO) ||
		errors.Is(err, syscall.ENOTDIR) ||
		errors.Is(err, os.ErrPermission)
}

func isNetwork(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) ||
		errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.ETIMEDOUT) || errors.Is(err, syscall.ENETUNREACH) ||
		errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ECONNABORTED) ||
		errors.Is(err, syscall.EPIPE) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne)
}

func classifyErrorText(msg string) string {
	s := strings.ToLower(strings.TrimSpace(msg))
	switch {
	case s == "interrupted":
		return CodeInterrupted
	case strings.Contains(s, "ffmpeg not found"), strings.Contains(s, "executable file not found"),
		strings.Contains(s, "ffmpeg") && strings.Contains(s, "no such file"):
		return CodeFFmpegMissing
	case strings.Contains(s, "ffmpeg:"), strings.Contains(s, "convert:"):
		return CodeTranscode
	}
	if code, ok := classifyHTTP(msg); ok {
		return code
	}
	switch {
	case containsAny(s,
		"vip required", "might be vip", "vip download", "paid song",
		"copyright restricted", "download url not found", "no valid download url",
		"no accessible download quality", "unavailable for this song or account"):
		return CodeVIPRequired
	case containsAny(s,
		"song not found", "song detail not found", "song info not found", "song id not found",
		"track not found", "was not found", "does not exist", "下架"):
		return CodeNotFound
	case containsAny(s,
		"deadline exceeded", "timeout", "connection refused", "connection reset",
		"no such host", "network is unreachable", "tls handshake", "server misbehaving",
		"connection aborted", "broken pipe", "unexpected eof"):
		return CodeNetwork
	case containsAny(s,
		"permission denied", "operation not permitted", "no space left", "disk quota",
		"read-only file system", "not a directory", "input/output error",
		"no such file or directory"):
		return CodeDisk
	default:
		return CodeUnknown
	}
}

func classifyHTTP(msg string) (string, bool) {
	matches := httpStatusRE.FindAllStringSubmatch(msg, -1)
	if len(matches) == 0 {
		return "", false
	}
	saw404 := false
	saw5xx := false
	for _, m := range matches {
		n, _ := strconv.Atoi(m[1])
		switch n {
		case 403, 412, 429:
			return CodeRateLimited, true
		case 404:
			saw404 = true
		default:
			if n >= 500 && n <= 599 {
				saw5xx = true
			}
		}
	}
	switch {
	case saw5xx:
		return CodeNetwork, true
	case saw404:
		return CodeNotFound, true
	default:
		return "", false
	}
}

func containsAny(s string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}
