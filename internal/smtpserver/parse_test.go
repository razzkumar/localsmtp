package smtpserver

import (
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.io/razzkumar/localsmtp/internal/store"
)

func crlf(lines ...string) []byte {
	return []byte(strings.Join(lines, "\r\n"))
}

func TestParseMessageRecipients(t *testing.T) {
	raw := crlf(
		"From: Acme Support <Hello@acme.com>",
		"To: to@x.com, not-delivered@x.com",
		"Cc: cc@x.com",
		"Subject: s", "", "body")

	message, recipients, _, err := parseMessage("bounce@mailer.com", []string{"to@x.com", "CC@x.com", "hidden@x.com"}, raw)
	if err != nil {
		t.Fatal(err)
	}

	want := []store.Recipient{
		{Email: "to@x.com", Type: "to", InInbox: true},
		{Email: "not-delivered@x.com", Type: "to", InInbox: false},
		{Email: "cc@x.com", Type: "cc", InInbox: true},
		{Email: "hidden@x.com", Type: "bcc", InInbox: true},
	}
	if !slices.Equal(recipients, want) {
		t.Errorf("recipients = %+v, want %+v", recipients, want)
	}
	if message.From != "hello@acme.com" || message.FromName != "Acme Support" || message.EnvelopeFrom != "bounce@mailer.com" {
		t.Errorf("sender = %q %q %q", message.From, message.FromName, message.EnvelopeFrom)
	}
}

func TestParseMessageSalvagesBrokenRecipientHeaders(t *testing.T) {
	_, recipients, _, _ := parseMessage("a@x.com", []string{"b@x.com", "c@x.com"}, crlf("To: b@x.com; c@x.com", "", "body"))
	want := []store.Recipient{
		{Email: "b@x.com", Type: "to", InInbox: true},
		{Email: "c@x.com", Type: "to", InInbox: true},
	}
	if !slices.Equal(recipients, want) {
		t.Errorf("recipients = %+v, want %+v", recipients, want)
	}
}

func TestParseMessageStaysFastOnHostileMail(t *testing.T) {
	const size = 2 << 20
	repeat := func(unit string) string { return strings.Repeat(unit, size/len(unit)) }
	multipart := func(part string) []byte {
		return crlf("Content-Type: multipart/mixed; boundary=B", "", repeat("--B\r\n"+part+"\r\n")+"--B--")
	}
	htmlBody := func(unit string) []byte {
		return crlf("Content-Type: text/html", "", repeat(unit))
	}
	nested := strings.Builder{}
	for nested.Len() < size {
		nested.WriteString("Content-Type: multipart/mixed; boundary=B\r\n\r\n--B\r\n")
	}
	for name, raw := range map[string][]byte{
		"unclosed comments":      htmlBody("<!--<style></style>"),
		"unclosed tags":          htmlBody("<style "),
		"bare angle brackets":    htmlBody("< "),
		"many text parts":        multipart("Content-Type: text/plain\r\n\r\nx"),
		"many unknown charsets":  multipart("Content-Type: text/plain; charset=x\r\n\r\nx"),
		"many content ids":       multipart("Content-Type: image/png\r\nContent-ID: <a>\r\n\r\nx\r\n--B\r\nContent-Type: text/html\r\n\r\ncid:cid:cid:"),
		"deeply nested messages": []byte(nested.String()),
	} {
		t.Run(name, func(t *testing.T) {
			started := time.Now()
			_, _, _, err := parseMessage("a@x.com", []string{"b@x.com"}, raw)
			if elapsed := time.Since(started); elapsed > 5*time.Second {
				t.Errorf("took %s", elapsed)
			}
			if err != nil && len(err.Error()) > 1000 {
				t.Errorf("error is %d bytes long", len(err.Error()))
			}
		})
	}
}

func TestParseMessageContent(t *testing.T) {
	tests := []struct {
		name        string
		raw         []byte
		subject     string
		text        string
		html        string
		plain       string
		attachments []store.Attachment
	}{
		{
			name:    "latin1 body and subject",
			raw:     crlf("Subject: =?ISO-8859-1?Q?Caf=E9?=", "Content-Type: text/plain; charset=iso-8859-1", "", "Caf\xe9 body"),
			subject: "Café",
			text:    "Café body",
			plain:   "Café body",
		},
		{
			name: "windows-1252 part inside multipart",
			raw: crlf("Subject: s", "MIME-Version: 1.0", "Content-Type: multipart/alternative; boundary=B", "",
				"--B", "Content-Type: text/plain; charset=windows-1252", "", "\x93quoted\x94",
				"--B", "Content-Type: text/html; charset=utf-8", "", "<b>html</b>", "--B--"),
			subject: "s",
			text:    "“quoted”",
			html:    "<b>html</b>",
			plain:   "“quoted”",
		},
		{
			name:    "unknown charset keeps the body",
			raw:     crlf("Subject: s", "Content-Type: text/plain; charset=x-made-up", "", "still here"),
			subject: "s",
			text:    "still here",
			plain:   "still here",
		},
		{
			name: "inline image is kept and linked by content id",
			raw: crlf("Subject: s", "MIME-Version: 1.0", "Content-Type: multipart/related; boundary=B", "",
				"--B", "Content-Type: text/html; charset=utf-8", "", `<img src="cid:logo@x">`,
				"--B", "Content-Type: image/png", "Content-ID: <logo@x>", "Content-Disposition: inline; filename=logo.png", "", "png",
				"--B", "Content-Type: application/pdf", "Content-ID: <unused>", "Content-Disposition: attachment; filename=a.pdf", "", "pdf", "--B--"),
			subject: "s",
			html:    `<img src="cid:logo@x">`,
			attachments: []store.Attachment{
				{Filename: "logo.png", ContentType: "image/png", ContentID: "logo@x", Data: []byte("png"), Size: 3},
				{Filename: "a.pdf", ContentType: "application/pdf", Data: []byte("pdf"), Size: 3},
			},
		},
		{
			name: "unknown transfer encoding keeps every part",
			raw: crlf("Subject: s", "Content-Type: multipart/mixed; boundary=B", "",
				"--B", "Content-Type: text/plain", "Content-Transfer-Encoding: utf-8", "", "text",
				"--B", "Content-Type: application/pdf", "Content-Disposition: attachment; filename=a.pdf", "", "pdf", "--B--"),
			subject:     "s",
			text:        "text",
			plain:       "text",
			attachments: []store.Attachment{{Filename: "a.pdf", ContentType: "application/pdf", Data: []byte("pdf"), Size: 3}},
		},
		{
			name:    "malformed content type parameter",
			raw:     crlf("Subject: s", `Content-Type: Text/HTML; charset="utf-8`, "", "<b>hi</b>"),
			subject: "s",
			html:    "<b>hi</b>",
			plain:   "hi",
		},
		{
			name:    "missing semicolon after the content type",
			raw:     crlf("Subject: s", "Content-Type: text/html charset=utf-8", "", "<b>hi</b>"),
			subject: "s",
			html:    "<b>hi</b>",
			plain:   "hi",
		},
		{
			name:    "unquoted boundary with special characters",
			raw:     crlf("Subject: s", "Content-Type: multipart/mixed; boundary=----=_Part_1.2", "", "------=_Part_1.2", "", "text", "------=_Part_1.2--"),
			subject: "s",
			text:    "text",
			plain:   "text",
		},
		{
			name:    "boundary next to a malformed parameter",
			raw:     crlf("Subject: s", `Content-Type: Multipart/Mixed; boundary="B"; charset="utf`, "", "--B", "", "text", "--B--"),
			subject: "s",
			text:    "text",
			plain:   "text",
		},
		{
			name: "text attachments keep their original bytes",
			raw: crlf("Subject: s", "Content-Type: multipart/mixed; boundary=B", "",
				"--B", "Content-Type: text/csv; charset=iso-8859-1", "Content-Disposition: attachment; filename=a.csv",
				"Content-Transfer-Encoding: quoted-printable", "", "caf=E9", "--B--"),
			subject:     "s",
			attachments: []store.Attachment{{Filename: "a.csv", ContentType: "text/csv", Data: []byte("caf\xe9"), Size: 4}},
		},
		{
			name:    "unknown transfer encoding on the whole message",
			raw:     crlf("Subject: s", "Content-Transfer-Encoding: utf-8", "", "text"),
			subject: "s",
			text:    "text",
			plain:   "text",
		},
		{
			name: "a similar content id does not hide an attachment",
			raw: crlf("Subject: s", "Content-Type: multipart/mixed; boundary=B", "",
				"--B", "Content-Type: text/html", "", "<img src='cid:f10'><p>1 < 2</p>",
				"--B", "Content-Type: application/pdf", "Content-ID: <f1>", "Content-Disposition: attachment; filename=a.pdf", "", "pdf", "--B--"),
			subject:     "s",
			html:        "<img src='cid:f10'><p>1 < 2</p>",
			plain:       "1 < 2",
			attachments: []store.Attachment{{Filename: "a.pdf", ContentType: "application/pdf", Data: []byte("pdf"), Size: 3}},
		},
		{
			name: "html only gets a readable preview",
			raw: crlf("Subject: s", "Content-Type: text/html; charset=utf-8", "",
				"<html><head><title>T</title><style>p{color:red}</style></head><!-- hidden --><p>Hi&nbsp;<b>there</b> &amp; you</p>&zwnj;&nbsp;&zwnj;"),
			subject: "s",
			html:    "<html><head><title>T</title><style>p{color:red}</style></head><!-- hidden --><p>Hi&nbsp;<b>there</b> &amp; you</p>&zwnj;&nbsp;&zwnj;",
			plain:   "Hi there & you",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			message, _, attachments, _ := parseMessage("a@x.com", []string{"b@x.com"}, tt.raw)
			for _, field := range []struct{ name, got, want string }{
				{"subject", message.Subject, tt.subject},
				{"text", message.TextBody, tt.text},
				{"html", message.HTMLBody, tt.html},
				{"plain", message.Plain, tt.plain},
			} {
				if field.got != field.want {
					t.Errorf("%s = %q, want %q", field.name, field.got, field.want)
				}
			}
			if !slices.EqualFunc(attachments, tt.attachments, func(a, b store.Attachment) bool {
				return a.Filename == b.Filename && a.ContentType == b.ContentType && a.ContentID == b.ContentID &&
					string(a.Data) == string(b.Data) && a.Size == b.Size
			}) {
				t.Errorf("attachments = %+v, want %+v", attachments, tt.attachments)
			}
		})
	}
}

func FuzzParseMessageDeliversToEveryEnvelopeRecipient(f *testing.F) {
	f.Add(crlf("To: b@x.com", "Subject: s", "", "body"))
	f.Add(crlf("Content-Type: multipart/mixed; boundary=B", "", "--B", "Content-Type: text/html", "", "<p", "--B--"))
	f.Add([]byte("not a message"))
	f.Fuzz(func(t *testing.T, raw []byte) {
		envelope := []string{"b@x.com", "c@x.com"}
		message, recipients, _, _ := parseMessage("a@x.com", envelope, raw)
		if message.From == "" || string(message.Raw) != string(raw) {
			t.Fatalf("sender or raw message lost: %+v", message)
		}
		if utf8.Valid(raw) && !utf8.ValidString(message.Plain) && !strings.Contains(strings.ToLower(string(raw)), "encoding") {
			t.Fatalf("preview is not valid text: %q", message.Plain)
		}
		for _, email := range envelope {
			if !slices.ContainsFunc(recipients, func(r store.Recipient) bool { return r.Email == email && r.InInbox }) {
				t.Fatalf("%s did not get the message: %+v", email, recipients)
			}
		}
	})
}
