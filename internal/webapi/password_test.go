package webapi

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestPersistedPasswordProtectsLocalAPIWithoutPlaintextStorage(t *testing.T) {
	root := fixture(t)
	const password = "test-numeric-123"
	if err := SetPassword(root, password); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(root, "state", "web-password.json"))
	if strings.Contains(string(data), password) {
		t.Fatal("stored plaintext password")
	}
	info, _ := os.Stat(filepath.Join(root, "state", "web-password.json"))
	if info.Mode().Perm() != 0600 {
		t.Fatal("insecure password file")
	}
	server, err := NewServer(root, fstest.MapFS{"index.html": {Data: []byte("ok")}}, Options{Context: context.Background()})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	r := httptest.NewRequest("GET", "http://localhost/api/overview", nil)
	w := httptest.NewRecorder()
	server.Handler().ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal("local API bypassed authentication")
	}
	for _, attempt := range []struct {
		password string
		code     int
	}{{"wrong", 401}, {password, 200}} {
		r = httptest.NewRequest("POST", "http://localhost/api/login", bytes.NewBufferString(`{"token":"`+attempt.password+`"}`))
		r.Header.Set("Origin", "http://localhost")
		w = httptest.NewRecorder()
		server.Handler().ServeHTTP(w, r)
		if w.Code != attempt.code {
			t.Fatalf("password returned %d", w.Code)
		}
	}
}
