package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCorsOriginAllowed(t *testing.T) {
	allowed := []string{
		"tauri://localhost",
		"http://tauri.localhost",
		"https://tauri.localhost",
		"http://localhost:1420",
		"http://127.0.0.1:1420",
		"https://localhost",
		"http://localhost",
		"capacitor://localhost",
		"ionic://localhost",
	}
	for _, o := range allowed {
		if !corsOriginAllowed(o) {
			t.Errorf("want allowed %q", o)
		}
	}
	denied := []string{
		"",
		"https://evil.com",
		"http://localhost.evil.com",
		"https://notlocalhost",
	}
	for _, o := range denied {
		if corsOriginAllowed(o) {
			t.Errorf("want denied %q", o)
		}
	}
}

func TestWithCORSReflectsOrigin(t *testing.T) {
	h := withCORS(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Origin", "http://localhost:1420")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Header().Get("Access-Control-Allow-Origin") != "http://localhost:1420" {
		t.Fatalf("origin header %q", rr.Header().Get("Access-Control-Allow-Origin"))
	}
}
