package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewerVersion(t *testing.T) {
	for _, c := range []struct {
		latest, current string
		want            bool
	}{
		{"0.2.2", "0.2.1", true},
		{"0.2.2", "0.2.2", false},
		{"0.2.1", "0.2.2", false},
		{"0.10.0", "0.9.9", true},
		{"0.2.0", "0.2.0-dev", true},
		{"0.2.0-dev", "0.2.0", false},
		{"v1.0.0", "0.9.0", true},
		{"junk", "0.2.0", false},
		{"0.2.0", "junk", false},
	} {
		if got := newerVersion(c.latest, c.current); got != c.want {
			t.Errorf("newerVersion(%q, %q) = %v, want %v", c.latest, c.current, got, c.want)
		}
	}
}

func TestCheckUpdate(t *testing.T) {
	status, body := http.StatusOK, `{"tag_name":"v0.3.0"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	defer srv.Close()

	got, err := checkUpdate(context.Background(), srv.Client(), srv.URL, "0.2.2")
	if err != nil || !got.Available || got.Latest != "0.3.0" || got.Current != "0.2.2" {
		t.Fatalf("got %+v, %v", got, err)
	}
	if got, err = checkUpdate(context.Background(), srv.Client(), srv.URL, "0.3.0"); err != nil || got.Available {
		t.Fatalf("same version: got %+v, %v", got, err)
	}
	status = http.StatusNotFound
	if _, err = checkUpdate(context.Background(), srv.Client(), srv.URL, "0.2.2"); err == nil {
		t.Fatal("404 must be an error")
	}
	status, body = http.StatusOK, `{"tag_name":"nightly"}`
	if _, err = checkUpdate(context.Background(), srv.Client(), srv.URL, "0.2.2"); err == nil {
		t.Fatal("bad tag must be an error")
	}
}
