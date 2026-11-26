package cabinetapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// Только выдуманные значения.
const (
	email = "ivan@example.com"
	code  = "123456"
	token = "jbd_TEST-made-up-token"
	conn  = "https://box.jet-net.net/connect#k=0EF79C2F-1A34-4B21-9C0D-1BF529332998&m=https%3A%2F%2Fnetbird.jet-net.net"
)

type seen struct {
	mu   sync.Mutex
	reqs []*http.Request
	body []map[string]any
}

func (s *seen) add(r *http.Request) {
	var b map[string]any
	raw, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(raw, &b)
	s.mu.Lock()
	s.reqs, s.body = append(s.reqs, r), append(s.body, b)
	s.mu.Unlock()
}

func server(t *testing.T, status int, body string) (*Client, *seen) {
	t.Helper()
	s := &seen{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.add(r)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return &Client{BaseURL: srv.URL + "/api/app/v1/", UserAgent: "JetBox-Windows/1.0.7", Platform: "windows",
		DeviceName: "JetBox-Windows", HTTP: NewHTTPClient()}, s
}

// Ошибки не несут ни почты, ни кода, ни токена.
func noSecrets(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		return
	}
	for _, s := range []string{email, code, token, "0EF79C2F"} {
		if strings.Contains(err.Error(), s) || strings.Contains(fmt.Sprintf("%+v %#v", err, err), s) {
			t.Fatalf("секрет в ошибке: %v", err)
		}
	}
}

func TestRequestCode(t *testing.T) {
	c, s := server(t, 202, `{"ok":true}`)
	if err := c.RequestCode(context.Background(), email); err != nil {
		t.Fatal(err)
	}
	r, b := s.reqs[0], s.body[0]
	if r.Method != "POST" || r.URL.Path != "/api/app/v1/login/request" || r.Header.Get("User-Agent") != "JetBox-Windows/1.0.7" ||
		r.Header.Get("Authorization") != "" || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("%s %s %v", r.Method, r.URL.Path, r.Header)
	}
	if b["email"] != email || b["lang"] != "ru" || b["platform"] != "windows" || len(b) != 3 {
		t.Fatalf("тело %v", b)
	}
	if strings.Contains(r.Header.Get("User-Agent"), "@") {
		t.Fatal("почта в User-Agent")
	}
}

func TestRequestCodeErrors(t *testing.T) {
	for status, want := range map[int]Kind{422: KindBadRequest, 429: KindTooMany, 502: KindUnavailable, 500: KindUnexpected} {
		c, _ := server(t, status, `{"error":"x"}`)
		err := c.RequestCode(context.Background(), email)
		if KindOf(err) != want {
			t.Errorf("%d: %v, want %v", status, err, want)
		}
		noSecrets(t, err)
	}
}

func TestVerifyOK(t *testing.T) {
	c, s := server(t, 200, `{"setup_key":"x","app_token":"`+token+`","connect_url":"`+conn+`","box_ip":"100.64.0.7"}`)
	l, err := c.Verify(context.Background(), email, code)
	if err != nil || l.ConnectURL != conn || l.AppToken != token {
		t.Fatal(l.ConnectURL, err)
	}
	b := s.body[0]
	if s.reqs[0].URL.Path != "/api/app/v1/login/verify" || b["email"] != email || b["code"] != code ||
		b["device_name"] != "JetBox-Windows" || b["platform"] != "windows" {
		t.Fatalf("тело %v", b)
	}
	if strings.Contains(l.String()+fmt.Sprintf("%v %+v %#v", l, l, l), token) {
		t.Fatal("токен в String")
	}
}

func TestVerifyErrors(t *testing.T) {
	cases := []struct {
		status int
		body   string
		kind   Kind
		left   int
	}{
		{401, `{"error":"bad_code","attempts_left":3}`, KindBadCode, 3},
		{401, `{"error":"bad_code","attempts_left":0}`, KindBadCode, 0},
		{401, `{"error":"bad_code"}`, KindBadCode, -1},
		{410, `{"error":"expired"}`, KindExpired, -1},
		{410, `{"error":"expired","reason":"used"}`, KindUsed, -1},
		{409, `{"error":"device_limit"}`, KindDeviceLimit, -1},
		{409, `{"error":"not_available"}`, KindNotAvailable, -1},
		{422, `{"error":"bad_request"}`, KindBadRequest, -1},
		{429, `{"error":"rate_limited","retry_after":30}`, KindTooMany, -1},
		{502, `{"error":"unavailable"}`, KindUnavailable, -1},
		{200, `{"app_token":"x"}`, KindUnexpected, -1}, // без ссылки
		{200, `not json`, KindUnexpected, -1},
		{500, ``, KindUnexpected, -1},
	}
	for _, tc := range cases {
		c, _ := server(t, tc.status, tc.body)
		_, err := c.Verify(context.Background(), email, code)
		var e *Error
		if !asError(err, &e) || e.Kind != tc.kind || e.AttemptsLeft != tc.left || e.Status != tc.status {
			t.Errorf("%d %s: %+v", tc.status, tc.body, err)
		}
		noSecrets(t, err)
	}
}

func asError(err error, e **Error) bool {
	x, ok := err.(*Error)
	*e = x
	return ok
}

func TestRevokeAndDeleteSendBearer(t *testing.T) {
	for _, call := range []struct {
		path string
		do   func(*Client) error
	}{
		{"/api/app/v1/device/revoke", func(c *Client) error { return c.Revoke(context.Background(), token) }},
		{"/api/app/v1/account/delete", func(c *Client) error { return c.DeleteAccount(context.Background(), token) }},
	} {
		c, s := server(t, 200, `{"ok":true}`)
		if err := call.do(c); err != nil {
			t.Fatal(call.path, err)
		}
		r := s.reqs[0]
		if r.URL.Path != call.path || r.Header.Get("Authorization") != "Bearer "+token || len(s.body[0]) != 0 {
			t.Fatalf("%s: %v %v", r.URL.Path, r.Header, s.body[0])
		}
	}
}

func TestRevokeErrors(t *testing.T) {
	for status, want := range map[int]Kind{401: KindUnauthorized, 429: KindTooMany, 502: KindUnavailable, 500: KindUnexpected} {
		c, _ := server(t, status, `{"error":"bad_token"}`)
		err := c.Revoke(context.Background(), token)
		if KindOf(err) != want {
			t.Errorf("%d: %v", status, err)
		}
		noSecrets(t, err)
	}
}

func TestDeleteAccountErrors(t *testing.T) {
	c, _ := server(t, 409, `{"error":"last_owner","support":"help@example.com"}`)
	err := c.DeleteAccount(context.Background(), token)
	var e *Error
	if !asError(err, &e) || e.Kind != KindLastOwner || e.Support != "help@example.com" {
		t.Fatalf("%+v", err)
	}
	c, _ = server(t, 409, `{"error":"last_owner"}`)
	if err := c.DeleteAccount(context.Background(), token); !asError(err, &e) || e.Kind != KindLastOwner || e.Support != "" {
		t.Fatalf("без адреса: %+v", err)
	}
	for status, want := range map[int]Kind{401: KindUnauthorized, 429: KindTooMany, 502: KindUnavailable, 409: KindUnexpected} {
		c, _ := server(t, status, `{"error":"x"}`)
		err := c.DeleteAccount(context.Background(), token)
		if KindOf(err) != want {
			t.Errorf("%d: %v", status, err)
		}
		noSecrets(t, err)
	}
}

// Обрыв соединения до ответа: POST не повторяется — ни на свежем соединении, ни на
// переиспользованном (keep-alive) — и ошибка сети без адреса и токена.
func TestPostIsNeverRetried(t *testing.T) {
	var revokes, all atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		all.Add(1)
		if strings.HasSuffix(r.URL.Path, "/device/revoke") || strings.HasSuffix(r.URL.Path, "/account/delete") {
			revokes.Add(1)
			_, _ = io.ReadAll(r.Body)
			hj, _ := w.(http.Hijacker)
			c, _, _ := hj.Hijack()
			_ = c.Close() // обрыв без ответа
			return
		}
		w.WriteHeader(202)
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL + "/", HTTP: NewHTTPClient()}
	// Сначала удачный запрос: следующий пойдёт по тому же keep-alive соединению.
	if err := c.RequestCode(context.Background(), email); err != nil {
		t.Fatal(err)
	}
	err := c.Revoke(context.Background(), token)
	if KindOf(err) != KindNetwork {
		t.Fatalf("revoke: %v", err)
	}
	noSecrets(t, err)
	if strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("адрес в ошибке: %v", err)
	}
	err = c.DeleteAccount(context.Background(), token)
	if KindOf(err) != KindNetwork {
		t.Fatalf("delete: %v", err)
	}
	if revokes.Load() != 2 || all.Load() != 3 {
		t.Fatalf("запросов: revoke+delete %d, всего %d — POST повторён", revokes.Load(), all.Load())
	}
}

// Кабинета нет — KindNetwork.
func TestNetworkDown(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	c := &Client{BaseURL: "http://" + addr + "/", HTTP: NewHTTPClient()}
	err = c.RequestCode(context.Background(), email)
	if KindOf(err) != KindNetwork || strings.Contains(err.Error(), addr) {
		t.Fatalf("%v", err)
	}
	noSecrets(t, err)
}

// Редирект не выполняется (тело не уходит второй раз): ответ как есть — Unexpected.
func TestNoRedirect(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL + "/", HTTP: NewHTTPClient()}
	if err := c.Revoke(context.Background(), token); KindOf(err) != KindUnexpected || hits.Load() != 1 {
		t.Fatalf("%v, запросов %d", err, hits.Load())
	}
}

// Без своего HTTP — один клиент (и Transport) на все вызовы.
func TestDefaultHTTPClientIsShared(t *testing.T) {
	c := &Client{}
	a, b := c.http(), c.http()
	if a == nil || a != b || a.Transport == nil || a.Transport != b.Transport {
		t.Fatal("клиент создаётся на каждый вызов")
	}
}
