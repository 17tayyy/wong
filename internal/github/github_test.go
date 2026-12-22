package github

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIssues(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer t" {
			t.Errorf("authorization = %q", r.Header.Get("Authorization"))
		}
		body, ok := map[string]string{
			"/repos/acme/acme-api/issues/15": `{"state":"closed","state_reason":"completed","closed_at":"2026-10-20T10:00:00Z"}`,
			"/repos/acme/acme-api/issues/16": `{"state":"closed","state_reason":"not_planned","closed_at":"2026-10-21T10:00:00Z"}`,
			"/repos/acme/acme-api/issues/17": `{"state":"open","state_reason":null,"closed_at":null}`,
		}[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
		}
		io.WriteString(w, body)
	}))
	defer srv.Close()
	c := &Client{Token: func(context.Context) string { return "t" }, URL: srv.URL, HTTP: srv.Client()}

	got, err := c.Issues(context.Background(), []string{"acme/acme-api#15", "acme/acme-api#16", "acme/acme-api#17", "acme/acme-api#99"})

	if err == nil || !strings.Contains(err.Error(), "acme/acme-api#99: not found") || len(got) != 3 {
		t.Fatalf("issues = %+v, %v", got, err)
	}
	if i := got["acme/acme-api#15"]; i.Type != "completed" || i.State != "closed as completed" || i.ClosedAt.IsZero() {
		t.Errorf("a completed issue = %+v", i)
	}
	if i := got["acme/acme-api#16"]; i.Type != "canceled" || i.State != "closed as not planned" {
		t.Errorf("an issue that is not planned = %+v", i)
	}
	if i := got["acme/acme-api#17"]; i.Closed() {
		t.Errorf("an open issue = %+v", i)
	}
}
