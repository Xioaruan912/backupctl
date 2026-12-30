package webapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"
)

func TestHTTPRejectsUntrustedHostAndMissingCSRF(t *testing.T) {
	server, err := NewServer(fixture(t), fstest.MapFS{"index.html": {Data: []byte("ok")}}, Options{Context: context.Background()})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	request := httptest.NewRequest("GET", "http://evil.example/api/overview", nil)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != 403 {
		t.Fatalf("foreign host %d", response.Code)
	}
	request = httptest.NewRequest("POST", "http://localhost/api/config", bytes.NewBufferString(`{}`))
	request.Header.Set("Origin", "http://localhost")
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != 403 {
		t.Fatalf("missing csrf %d", response.Code)
	}
	request = httptest.NewRequest("GET", "http://localhost/api/overview", nil)
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	var data Map
	json.Unmarshal(response.Body.Bytes(), &data)
	if data["csrf"] == "" {
		t.Fatal("missing credential")
	}
}

func TestServerCancellationStopsInFlightConfiguration(t *testing.T) {
	root := fixture(t)
	binary := filepath.Join(t.TempDir(), "rclone")
	os.WriteFile(binary, []byte("#!/bin/bash\nexec sleep 30\n"), 0700)
	t.Setenv("RCLONE_BINARY", binary)
	t.Setenv("RCLONE_CONFIG", filepath.Join(root, "cloud.conf"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server, err := NewServer(root, fstest.MapFS{"index.html": {Data: []byte("ok")}}, Options{Context: ctx})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	request := httptest.NewRequest("POST", "http://localhost/api/rclone/config/start", bytes.NewBufferString(`{"name":"newcloud"}`))
	request.Header.Set("Origin", "http://localhost")
	request.Header.Set("X-CSRF-Token", server.csrf)
	done := make(chan struct{})
	go func() { server.Handler().ServeHTTP(httptest.NewRecorder(), request); close(done) }()
	time.Sleep(30 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("server cancellation left configuration running")
	}
}
func TestRemoteWebRequiresLoginAndSetsHttpOnlySession(t *testing.T) {
	server, err := NewServer(fixture(t), fstest.MapFS{"index.html": {Data: []byte("ok")}}, Options{Context: context.Background(), AllowRemote: true, Token: "long-test-token-123456789"})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	request := httptest.NewRequest("GET", "http://server.example/api/overview", nil)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != 401 {
		t.Fatal(response.Code)
	}
	request = httptest.NewRequest("POST", "http://server.example/api/login", bytes.NewBufferString(`{"token":"long-test-token-123456789"}`))
	request.Header.Set("Origin", "http://server.example")
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	cookies := response.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatal("unsafe session")
	}
	request = httptest.NewRequest("GET", "http://server.example/api/overview", nil)
	request.AddCookie(cookies[0])
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	body, _ := io.ReadAll(response.Result().Body)
	if response.Code != 200 {
		t.Fatalf("session rejected %s", body)
	}
}
