package provider

import "testing"

func TestContextLengthExceeded(t *testing.T) {
	if !ContextLengthExceeded(400, `{"error":{"message":"maximum context length exceeded"}}`) {
		t.Fatal("english")
	}
	if !ContextLengthExceeded(400, "上下文过长") {
		t.Fatal("chinese")
	}
	if ContextLengthExceeded(500, "maximum context") {
		t.Fatal("not 400")
	}
}

// D-40: money and configuration errors are not retried; passing failures are.
func TestD40ErrorClasses(t *testing.T) {
	cases := []struct {
		status    int
		body      string
		code      string
		retryable bool
	}{
		{402, `{"error":{"message":"Insufficient Balance"}}`, CodeQuota, false},
		{429, `{"error":{"code":"insufficient_quota","message":"You exceeded your current quota"}}`, CodeQuota, false},
		{403, `{"error":"账户余额不足"}`, CodeQuota, false},
		{429, `{"error":{"message":"Rate limit reached for requests"}}`, CodeRateLimited, true},
		{503, `upstream overloaded`, CodeServer, true},
		{401, `bad key`, CodeAuth, false},
		{404, ``, CodeNotFound, false},
		{400, `tools not supported`, CodeBadRequest, false},
		{400, `maximum context length exceeded`, CodeContextLimit, false},
	}
	for _, c := range cases {
		e := ErrFor(c.status, c.body)
		if e.Code != c.code || Retryable(e) != c.retryable {
			t.Errorf("%d %q: %s retryable=%v", c.status, c.body, e.Code, Retryable(e))
		}
	}
	if !Retryable(errUnreachable()) || !Retryable(errBroken()) || Retryable(errBadStream()) || Retryable(ErrNotConfigured()) {
		t.Fatal("transport classes")
	}
	if e := errInStream(`{"message":"insufficient_quota"}`); e.Code != CodeQuota || Retryable(e) {
		t.Fatalf("%+v", e)
	}
	if e := errInStream(`{"message":"overloaded"}`); e.Code != CodeServer || !Retryable(e) {
		t.Fatalf("%+v", e)
	}
}
