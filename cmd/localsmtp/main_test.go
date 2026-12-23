package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/smtp"
	"strings"
	"testing"
	"time"

	"github.io/razzkumar/localsmtp/internal/config"
)

const (
	username = "user"
	password = "hunter2"
)

type app struct {
	url    string
	smtp   string
	logs   *bytes.Buffer
	cancel context.CancelFunc
	done   chan error
}

func freePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

func start(t *testing.T) app {
	t.Helper()
	cfg := config.Config{
		HTTPPort: freePort(t), SMTPPort: freePort(t),
		SMTPAuthEnabled: true, SMTPUsername: username, SMTPPassword: password,
		MaxMessages: 2,
	}
	ctx, cancel := context.WithCancel(t.Context())
	a := app{
		url:    fmt.Sprintf("http://127.0.0.1:%d", cfg.HTTPPort),
		smtp:   fmt.Sprintf("127.0.0.1:%d", cfg.SMTPPort),
		logs:   &bytes.Buffer{},
		cancel: cancel,
		done:   make(chan error, 1),
	}
	go func() { a.done <- run(ctx, cfg, slog.New(slog.NewTextHandler(a.logs, nil))) }()
	for _, address := range []string{strings.TrimPrefix(a.url, "http://"), a.smtp} {
		deadline := time.Now().Add(5 * time.Second)
		for {
			conn, err := net.Dial("tcp", address)
			if err == nil {
				conn.Close()
				break
			}
			if time.Now().After(deadline) {
				t.Fatal(err)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	return a
}

func (a app) stop(t *testing.T) {
	t.Helper()
	a.cancel()
	select {
	case err := <-a.done:
		if err != nil {
			t.Errorf("stopped with %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("did not stop within 3 seconds")
	}
}

func (a app) login(t *testing.T, email string) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	a.call(t, client, "POST", "/api/login", map[string]string{"email": email}, nil)
	return client
}

func (a app) call(t *testing.T, client *http.Client, method, path string, body, out any) *http.Response {
	t.Helper()
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequestWithContext(t.Context(), method, a.url+path, bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	content, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode >= 300 {
		t.Fatalf("%s %s: %d %s", method, path, response.StatusCode, content)
	}
	if out != nil {
		if err := json.Unmarshal(content, out); err != nil {
			t.Fatal(err)
		}
	}
	return response
}

func (a app) send(t *testing.T, subject string, to ...string) {
	t.Helper()
	raw := "To: " + strings.Join(to, ", ") + "\r\nSubject: " + subject + "\r\n\r\nbody\r\n"
	if err := smtp.SendMail(a.smtp, smtp.PlainAuth("", username, password, "127.0.0.1"), "from@x.com", to, []byte(raw)); err != nil {
		t.Fatal(err)
	}
}

type summary struct {
	ID, From, FromName, Subject, Snippet string
	To                                   []string
	Read, HasAttachments                 bool
}

type detail struct {
	To, Cc, Bcc []string
	HTML        string
	Attachments []struct {
		ID        int64
		ContentID string
	}
}

func (a app) list(t *testing.T, client *http.Client, query string) []summary {
	t.Helper()
	var page struct{ Messages []summary }
	a.call(t, client, "GET", "/api/messages"+query, nil, &page)
	return page.Messages
}

func TestCapturedMail(t *testing.T) {
	a := start(t)
	defer a.stop(t)

	raw := strings.Join([]string{
		"From: Acme <hello@acme.com>", "To: to@x.com, named-only@x.com", "Cc: cc@x.com", "Subject: Welcome",
		"MIME-Version: 1.0", "Content-Type: multipart/related; boundary=B", "",
		"--B", "Content-Type: text/html; charset=utf-8", "", `<p>Hi there</p><img src="cid:logo">` + strings.Repeat("x", 5000),
		"--B", "Content-Type: image/png", "Content-ID: <logo>", "Content-Disposition: inline; filename=\"लोगो.png\"", "", "png", "--B--", "",
	}, "\r\n")
	credentials := smtp.PlainAuth("", username, password, "127.0.0.1")
	if err := smtp.SendMail(a.smtp, credentials, "bounce@mailer.com", []string{"to@x.com", "cc@x.com", "hidden@x.com"}, []byte(raw)); err != nil {
		t.Fatal(err)
	}

	recipient := a.login(t, "to@x.com")
	messages := a.list(t, recipient, "")
	if len(messages) != 1 {
		t.Fatalf("inbox = %+v", messages)
	}
	message := messages[0]
	if got := len(a.list(t, a.login(t, "named-only@x.com"), "")); got != 0 {
		t.Errorf("an address that was only named in the header got %d messages", got)
	}
	if got := fmt.Sprint(message.To, a.list(t, recipient, "?box=all")[0].To); got != "[to@x.com named-only@x.com] [to@x.com named-only@x.com cc@x.com hidden@x.com]" {
		t.Errorf("inbox and all mail list recipients %s", got)
	}
	if message.Read || message.HasAttachments || message.FromName != "Acme" || message.From != "hello@acme.com" || !strings.HasPrefix(message.Snippet, "Hi there") {
		t.Errorf("summary = %+v", message)
	}

	var seenByRecipient, seenByBcc, seenInAllMail detail
	a.call(t, recipient, "GET", "/api/messages/"+message.ID, nil, &seenByRecipient)
	a.call(t, a.login(t, "hidden@x.com"), "GET", "/api/messages/"+message.ID, nil, &seenByBcc)
	a.call(t, recipient, "GET", "/api/messages/"+message.ID+"?box=all", nil, &seenInAllMail)
	if got := fmt.Sprint(seenByRecipient.To, seenByRecipient.Cc, seenByRecipient.Bcc); got != "[to@x.com named-only@x.com] [cc@x.com] []" {
		t.Errorf("recipient sees %s", got)
	}
	if got := fmt.Sprint(seenByBcc.Bcc, seenInAllMail.Bcc); got != "[hidden@x.com] [hidden@x.com]" {
		t.Errorf("bcc recipient and all mail see %s", got)
	}
	if !a.list(t, recipient, "")[0].Read {
		t.Error("opening the message did not mark it read")
	}

	attachment := seenByRecipient.Attachments[0]
	if attachment.ContentID != "logo" {
		t.Errorf("content id = %q", attachment.ContentID)
	}
	response := a.call(t, recipient, "GET", fmt.Sprintf("/api/messages/%s/attachments/%d", message.ID, attachment.ID), nil, nil)
	if got := response.Header.Get("Content-Disposition"); !strings.HasPrefix(got, "attachment; filename*=utf-8''") {
		t.Errorf("content disposition = %q", got)
	}

	a.call(t, recipient, "POST", "/api/messages/actions", map[string]any{"action": "unread", "ids": []string{message.ID}}, nil)
	if a.list(t, recipient, "")[0].Read {
		t.Error("message still read after marking it unread")
	}
	a.call(t, recipient, "POST", "/api/messages/actions", map[string]any{"action": "delete", "ids": []string{message.ID}}, nil)
	if got := len(a.list(t, recipient, "")); got != 0 {
		t.Errorf("%d messages left in the inbox", got)
	}
	if got := len(a.list(t, a.login(t, "cc@x.com"), "")); got != 1 {
		t.Errorf("cc recipient has %d messages", got)
	}
}

func TestSendFromTheApp(t *testing.T) {
	a := start(t)
	defer a.stop(t)
	sender := a.login(t, "me@x.com")
	a.call(t, sender, "POST", "/api/send", map[string]any{"to": []string{"you@x.com"}, "subject": "नमस्ते", "text": "body"}, nil)
	sent := a.list(t, sender, "?box=sent")
	if len(sent) != 1 || sent[0].Subject != "नमस्ते" || fmt.Sprint(sent[0].To) != "[you@x.com]" {
		t.Errorf("sent = %+v", sent)
	}
}

func TestResponsesOnlyAllowOwnScripts(t *testing.T) {
	a := start(t)
	defer a.stop(t)
	response := a.call(t, http.DefaultClient, "GET", "/health", nil, nil)
	if policy := response.Header.Get("Content-Security-Policy"); !strings.Contains(policy, "script-src 'self';") {
		t.Errorf("content security policy = %q", policy)
	}
}

func TestCrossSiteWrites(t *testing.T) {
	a := start(t)
	defer a.stop(t)
	for name, test := range map[string]struct {
		method, path, contentType, header, value string
		want                                     int
	}{
		"form post from another site":           {"POST", "/api/login", "text/plain", "Sec-Fetch-Site", "cross-site", http.StatusForbidden},
		"form post from another local port":     {"POST", "/api/login", "text/plain", "Sec-Fetch-Site", "same-site", http.StatusForbidden},
		"form post without fetch metadata":      {"POST", "/api/login", "text/plain", "Origin", "http://mail.lan", http.StatusForbidden},
		"empty post from another site":          {"POST", "/api/logout", "", "Sec-Fetch-Site", "cross-site", http.StatusForbidden},
		"permission request from another site":  {"OPTIONS", "/api/login", "", "Origin", "http://mail.lan", http.StatusMethodNotAllowed},
		"own app behind a host-rewriting proxy": {"POST", "/api/login", "application/json", "Origin", "http://mail.lan", http.StatusOK},
		"script without browser headers":        {"POST", "/api/login", "", "Accept", "*/*", http.StatusOK},
	} {
		request, err := http.NewRequestWithContext(t.Context(), test.method, a.url+test.path, strings.NewReader(`{"email":"me@x.com"}`))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", test.contentType)
		request.Header.Set(test.header, test.value)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != test.want {
			t.Errorf("%s got %d, want %d", name, response.StatusCode, test.want)
		}
		if allowed := response.Header.Get("Access-Control-Allow-Origin"); allowed != "" {
			t.Errorf("%s allows origin %q", name, allowed)
		}
	}
}

func TestDeleteRespectsTheBox(t *testing.T) {
	a := start(t)
	defer a.stop(t)
	a.send(t, "one", "a@x.com", "b@x.com")
	first, second := a.login(t, "a@x.com"), a.login(t, "b@x.com")
	id := a.list(t, first, "")[0].ID

	a.call(t, first, "DELETE", "/api/messages/"+id, nil, nil)
	if got := []int{len(a.list(t, first, "")), len(a.list(t, second, ""))}; got[0] != 0 || got[1] != 1 {
		t.Errorf("after deleting from one inbox: %v", got)
	}
	a.call(t, first, "POST", "/api/messages/actions?box=all", map[string]any{"action": "delete", "ids": []string{id}}, nil)
	if got := len(a.list(t, second, "")); got != 0 {
		t.Errorf("after deleting for everyone: %d left", got)
	}
}

func TestKeepsOnlyTheNewestMessages(t *testing.T) {
	a := start(t)
	defer a.stop(t)
	for _, subject := range []string{"one", "two", "three"} {
		a.send(t, subject, "a@x.com")
	}
	messages := a.list(t, a.login(t, "a@x.com"), "")
	if len(messages) != 2 || messages[0].Subject != "three" || messages[1].Subject != "two" {
		t.Errorf("messages = %+v", messages)
	}
}

func TestNewMailIsAnnounced(t *testing.T) {
	a := start(t)
	defer a.stop(t)
	request, err := http.NewRequestWithContext(t.Context(), "GET", a.url+"/api/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	client := a.login(t, "someone-else@x.com")
	stream, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	timeout := time.AfterFunc(5*time.Second, func() { stream.Body.Close() })
	defer timeout.Stop()

	events := bufio.NewScanner(stream.Body)
	for events.Scan() {
		switch events.Text() {
		case "event: ready":
			a.send(t, "one", "a@x.com")
		case "event: message":
			return
		}
	}
	t.Error("the stream ended without announcing the message")
}

func TestSMTPRequiresCredentials(t *testing.T) {
	a := start(t)
	defer a.stop(t)
	if err := smtp.SendMail(a.smtp, nil, "a@x.com", []string{"b@x.com"}, []byte("body")); err == nil {
		t.Error("mail without credentials was accepted")
	}
	wrong := smtp.PlainAuth("", username, "wrong", "127.0.0.1")
	if err := smtp.SendMail(a.smtp, wrong, "a@x.com", []string{"b@x.com"}, []byte("body")); err == nil {
		t.Error("mail with a wrong password was accepted")
	}
}

func TestStopsQuicklyWithAnOpenStream(t *testing.T) {
	a := start(t)
	request, err := http.NewRequestWithContext(t.Context(), "GET", a.url+"/api/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := a.login(t, "me@x.com").Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	if _, err := io.ReadFull(stream.Body, make([]byte, len("event: ready"))); err != nil {
		t.Fatal(err)
	}
	a.stop(t)
	if strings.Contains(a.logs.String(), password) {
		t.Error("the SMTP password was logged")
	}
}

func TestFailsWhenAPortIsTaken(t *testing.T) {
	listener, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	taken := listener.Addr().(*net.TCPAddr).Port

	for name, cfg := range map[string]config.Config{
		"smtp server": {HTTPPort: freePort(t), SMTPPort: taken},
		"http server": {HTTPPort: taken, SMTPPort: freePort(t)},
	} {
		if err := run(t.Context(), cfg, slog.New(slog.DiscardHandler)); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: run returned %v", name, err)
		}
	}
}
