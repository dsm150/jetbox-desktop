package cabinetapi

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSupportOK(t *testing.T) {
	c, s := server(t, http.StatusOK, `{"ok":true,"promise":"Ответим в течение часа","support_email":"help@jet-net.net"}`)
	c.Lang = "ru"
	got, err := c.Support(context.Background(), token, SupportRequest{Message: "нет интернета", Diagnostics: "d", Version: "1.0.8 (18)"})
	if err != nil || got.Promise != "Ответим в течение часа" || got.SupportEmail != "help@jet-net.net" {
		t.Fatalf("Support = %+v, %v", got, err)
	}
	r, b := s.reqs[0], s.body[0]
	if r.URL.Path != "/api/app/v1/support" || r.Header.Get("Authorization") != "Bearer "+token {
		t.Errorf("path %q auth %q", r.URL.Path, r.Header.Get("Authorization"))
	}
	want := map[string]string{"message": "нет интернета", "diagnostics": "d", "platform": "windows", "version": "1.0.8 (18)", "lang": "ru"}
	for k, v := range want {
		if b[k] != v {
			t.Errorf("%s = %v, want %q", k, b[k], v)
		}
	}
}

func TestSupportClipsFields(t *testing.T) {
	c, s := server(t, http.StatusOK, `{"ok":true,"promise":""}`)
	long := strings.Repeat("я", MaxSupportMessage+10)
	if _, err := c.Support(context.Background(), token, SupportRequest{Message: long, Diagnostics: strings.Repeat("ж", MaxSupportDiagnostics+1)}); err != nil {
		t.Fatal(err)
	}
	if n := utf8.RuneCountInString(s.body[0]["message"].(string)); n != MaxSupportMessage {
		t.Errorf("message runes = %d", n)
	}
	if n := utf8.RuneCountInString(s.body[0]["diagnostics"].(string)); n != MaxSupportDiagnostics {
		t.Errorf("diagnostics runes = %d", n)
	}
}

func TestSupportErrors(t *testing.T) {
	cases := []struct {
		status int
		body   string
		kind   Kind
		retry  int
	}{
		{401, `{"error":"bad_token","support_email":"help@jet-net.net"}`, KindUnauthorized, 0},
		{413, `{"error":"too_long"}`, KindTooLong, 0},
		{429, `{"error":"rate_limited","retry_after":42,"support_email":"help@jet-net.net"}`, KindTooMany, 42},
		{429, `{"error":"rate_limited"}`, KindTooMany, 0},
		{502, `{}`, KindUnavailable, 0},
		{500, `oops`, KindUnexpected, 0},
		{200, `{"ok":false}`, KindUnexpected, 0},
	}
	for _, tc := range cases {
		c, _ := server(t, tc.status, tc.body)
		_, err := c.Support(context.Background(), token, SupportRequest{Message: "m"})
		noSecrets(t, err)
		if KindOf(err) != tc.kind {
			t.Errorf("%d %s: kind %v, want %v", tc.status, tc.body, KindOf(err), tc.kind)
			continue
		}
		e, _ := err.(*Error)
		if e.RetryAfter != tc.retry {
			t.Errorf("%d: RetryAfter %d, want %d", tc.status, e.RetryAfter, tc.retry)
		}
		if want := strings.Contains(tc.body, "support_email"); want != (e.Support == "help@jet-net.net") {
			t.Errorf("%d %s: Support %q", tc.status, tc.body, e.Support)
		}
	}
}

func TestClip(t *testing.T) {
	for _, c := range []struct {
		s    string
		n    int
		want string
	}{{"абв", 2, "аб"}, {"абв", 3, "абв"}, {"abc", 0, ""}, {"", 5, ""}} {
		if got := Clip(c.s, c.n); got != c.want {
			t.Errorf("Clip(%q,%d) = %q", c.s, c.n, got)
		}
	}
}
