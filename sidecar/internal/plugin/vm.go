package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/dop251/goja"
)

// vm is one goja runtime with the plugin loaded. Only one goroutine uses it at a time.
type vm struct {
	p        *Plugin
	rt       *goja.Runtime
	exports  *goja.Object
	stringf  goja.Callable // JSON.stringify
	parsef   goja.Callable // JSON.parse
	cur      *callState    // set while a call runs; nil while the top level loads
	errorCtr goja.Value
}

// jsError is a thrown value or rejection reason, read on the VM thread.
type jsError struct {
	code string
	msg  string
}

func (e *jsError) Error() string { return e.msg }

func (p *Plugin) newVM() (v *vm, err error) {
	rt := goja.New()
	rt.SetMaxCallStackSize(maxCallStackSize)
	v = &vm{p: p, rt: rt}
	jsonObj := rt.Get("JSON").ToObject(rt)
	v.stringf, _ = goja.AssertFunction(jsonObj.Get("stringify"))
	v.parsef, _ = goja.AssertFunction(jsonObj.Get("parse"))
	v.errorCtr = rt.Get("Error")
	if err := v.installHost(); err != nil {
		return nil, newErr(p.ID, CodeLoad, "host: %v", err)
	}
	module := rt.NewObject()
	exports := rt.NewObject()
	_ = module.Set("exports", exports)
	_ = rt.Set("module", module)
	_ = rt.Set("exports", exports)

	t := time.AfterFunc(LoadTimeout, func() { rt.Interrupt(errInterrupted) })
	defer t.Stop()
	defer func() {
		if r := recover(); r != nil {
			v, err = nil, perr("加载时崩溃：%v", r)
		}
	}()
	if _, err := rt.RunProgram(p.prog); err != nil {
		var ie *goja.InterruptedError
		if errors.As(err, &ie) {
			return nil, perr("顶层代码 %v 内没有跑完", LoadTimeout)
		}
		return nil, perr("加载失败：%v", trimJSErr(err))
	}
	ex, ok := module.Get("exports").(*goja.Object)
	if !ok || ex == nil {
		return nil, perr("module.exports 不是对象")
	}
	v.exports = ex
	return v, nil
}

func trimJSErr(err error) string {
	s := err.Error()
	if len(s) > 500 {
		s = s[:500] + "…"
	}
	return s
}

// run calls fn and drives the event loop until its promise settles or the call's context ends.
// It runs on its own goroutine; the caller watches the deadline separately.
func (v *vm) run(cs *callState, fn string, args []any) (out string, err error) {
	defer func() {
		if r := recover(); r != nil {
			if ie, ok := r.(*goja.InterruptedError); ok {
				out, err = "", ie
				return
			}
			out, err = "", fmt.Errorf("panic: %v", r)
		}
	}()
	f, ok := goja.AssertFunction(v.exports.Get(fn))
	if !ok {
		return "", newErr(v.p.ID, CodeUnsupported, "%s is not a function", fn)
	}
	jsArgs := make([]goja.Value, len(args))
	for i, a := range args {
		jv, err := v.fromGo(a)
		if err != nil {
			return "", err
		}
		jsArgs[i] = jv
	}
	v.cur = cs
	defer func() { v.cur = nil }()
	res, err := f(goja.Undefined(), jsArgs...)
	if err != nil {
		return "", v.thrown(err)
	}
	if obj, ok := res.(*goja.Object); ok {
		if prom, ok := obj.Export().(*goja.Promise); ok {
			for prom.State() == goja.PromiseStatePending {
				select {
				case f := <-cs.ch:
					f()
				case <-cs.ctx.Done():
					return "", &goja.InterruptedError{}
				}
			}
			if prom.State() == goja.PromiseStateRejected {
				return "", v.reason(prom.Result())
			}
			res = prom.Result()
		}
	}
	if res == nil || goja.IsUndefined(res) || goja.IsNull(res) {
		return "null", nil
	}
	s, err := v.stringify(res)
	if err != nil {
		return "", newErr(v.p.ID, CodeBadResult, "result is not JSON: %v", err)
	}
	if len(s) > maxResultBytes {
		return "", newErr(v.p.ID, CodeBadResult, "result larger than %d bytes", maxResultBytes)
	}
	return s, nil
}

func (v *vm) thrown(err error) error {
	var ie *goja.InterruptedError
	if errors.As(err, &ie) {
		return ie
	}
	var ex *goja.Exception
	if errors.As(err, &ex) {
		return v.reason(ex.Value())
	}
	return err
}

// reason reads a rejection value: an Error (maybe with otCode from ot.error) or anything else.
func (v *vm) reason(val goja.Value) error {
	if val == nil || goja.IsUndefined(val) {
		return &jsError{msg: "rejected with undefined"}
	}
	if obj, ok := val.(*goja.Object); ok {
		code := ""
		if c := obj.Get("otCode"); c != nil && !goja.IsUndefined(c) {
			code = c.String()
		}
		msg := val.String()
		if m := obj.Get("message"); m != nil && !goja.IsUndefined(m) && code != "" {
			msg = m.String()
		}
		if st := obj.Get("stack"); st != nil && !goja.IsUndefined(st) && code == "" {
			if s := st.String(); s != "" {
				msg = s
			}
		}
		return &jsError{code: code, msg: msg}
	}
	return &jsError{msg: val.String()}
}

func (v *vm) stringify(val goja.Value) (string, error) {
	r, err := v.stringf(goja.Undefined(), val)
	if err != nil {
		return "", v.thrown(err)
	}
	if goja.IsUndefined(r) {
		return "null", nil
	}
	return r.String(), nil
}

// fromGo turns a JSON-able Go value into a plain JS value (no Go wrappers reach the script).
func (v *vm) fromGo(a any) (goja.Value, error) {
	switch x := a.(type) {
	case nil:
		return goja.Null(), nil
	case string:
		return v.rt.ToValue(x), nil
	case int, int64, float64, bool:
		return v.rt.ToValue(x), nil
	}
	b, err := json.Marshal(a)
	if err != nil {
		return nil, err
	}
	return v.parsef(goja.Undefined(), v.rt.ToValue(string(b)))
}

// throw raises a JS TypeError with msg from inside a host function.
func (v *vm) throw(format string, a ...any) {
	panic(v.rt.NewTypeError(fmt.Sprintf(format, a...)))
}

// newError makes `new Error(msg)` with otCode set (ot.error).
func (v *vm) newError(code, msg string) *goja.Object {
	obj, err := v.rt.New(v.errorCtr, v.rt.ToValue(msg))
	if err != nil {
		panic(err)
	}
	_ = obj.Set("otCode", code)
	return obj
}
