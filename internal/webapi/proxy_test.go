package webapi

import (
	"bytes"
	"context"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func TestPublicDomainBehindLoopbackProxy(t *testing.T) {
	s, err := NewServer(fixture(t), fstest.MapFS{"index.html": {Data: []byte("ok")}}, Options{Context: context.Background(), Token: "test-passphrase", AllowedHosts: []string{"backup.example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, tc := range []struct {
		host string
		code int
	}{{"backup.example.com", 401}, {"evil.example", 403}} {
		r := httptest.NewRequest("GET", "https://"+tc.host+"/api/overview", nil)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Fatalf("host %s: status %d", tc.host, w.Code)
		}
	}
	r := httptest.NewRequest("POST", "http://backup.example.com/api/login", bytes.NewBufferString(`{"token":"test-passphrase"}`))
	r.Header.Set("Origin", "https://backup.example.com")
	r.Header.Set("X-Forwarded-Proto", "https")
	r.RemoteAddr = "127.0.0.1:12345"
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != 200 || len(w.Result().Cookies()) != 1 || !w.Result().Cookies()[0].Secure {
		t.Fatalf("secure login failed: %d", w.Code)
	}
	r.RemoteAddr = "203.0.113.10:12345"
	if trustedProxyHTTPS(r) {
		t.Fatal("trusted forwarded header from non-loopback client")
	}
}
