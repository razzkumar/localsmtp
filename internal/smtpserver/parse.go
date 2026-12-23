package smtpserver

import (
	"bytes"
	"cmp"
	"errors"
	"html"
	"io"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset"
	"github.com/emersion/go-message/mail"
	"github.com/google/uuid"

	"github.io/razzkumar/localsmtp/internal/store"
)

const (
	unknownSender       = "unknown@localsmtp"
	invisibleCharacters = "\u00ad\u034f\u200b\u200c\u200d\ufeff"
	maxNesting          = 32
)

var (
	errTooDeep          = errors.New("multipart nesting is too deep")
	contentIDReference  = regexp.MustCompile(`(?i)cid:([^"'<>()\s]+)`)
	addressInFreeText   = regexp.MustCompile(`[^\s<>()\[\],;:"]+@[^\s<>()\[\],;:"]+`)
	tagsWithHiddenText  = []string{"style", "script", "title"}
	recipientHeaderKind = []struct{ header, kind string }{{"To", "to"}, {"Cc", "cc"}, {"Bcc", "bcc"}}
)

func parseMessage(envelopeFrom string, envelopeTo []string, raw []byte) (store.Message, []store.Recipient, []store.Attachment, error) {
	parsed := store.Message{
		ID:           uuid.NewString(),
		From:         normalizeEmail(envelopeFrom),
		EnvelopeFrom: normalizeEmail(envelopeFrom),
		Raw:          raw,
		RawSize:      int64(len(raw)),
		CreatedAt:    time.Now(),
	}

	entity, readErr := message.Read(bytes.NewReader(raw))
	if entity == nil {
		parsed.From = cmp.Or(parsed.From, unknownSender)
		return parsed, resolveRecipients(envelopeTo, nil), nil, readErr
	}

	header := mail.Header{Header: entity.Header}
	subject, err := header.Subject()
	if err != nil {
		subject = header.Get("Subject")
	}
	parsed.Subject = subject
	if from, err := header.AddressList("From"); err == nil && len(from) > 0 {
		parsed.From = normalizeEmail(from[0].Address)
		parsed.FromName = strings.TrimSpace(from[0].Name)
	}
	parsed.From = cmp.Or(parsed.From, unknownSender)

	attachments, partErr := parseParts(entity, &parsed)
	parsed.Plain = plainText(parsed.TextBody, parsed.HTMLBody)
	return parsed, resolveRecipients(envelopeTo, headerRecipients(header)), attachments, errors.Join(readErr, partErr)
}

func parseParts(entity *message.Entity, parsed *store.Message) ([]store.Attachment, error) {
	var attachments []store.Attachment
	var textParts, htmlParts []string
	var firstProblem error

	walkErr := entity.Walk(func(path []int, part *message.Entity, partErr error) error {
		if len(path) > maxNesting {
			return errTooDeep
		}
		mediaType, _, _ := part.Header.ContentType()
		if strings.HasPrefix(mediaType, "multipart/") {
			return nil
		}
		body, readErr := io.ReadAll(part.Body)
		if firstProblem == nil {
			firstProblem = errors.Join(partErr, readErr)
		}

		disposition, _, _ := part.Header.ContentDisposition()
		attached := disposition == "attachment"
		switch {
		case !attached && (mediaType == "text/plain" || mediaType == ""):
			textParts = append(textParts, string(body))
		case !attached && mediaType == "text/html":
			htmlParts = append(htmlParts, string(body))
		default:
			attachments = append(attachments, store.Attachment{
				Filename:    attachmentFilename(part.Header),
				ContentType: cmp.Or(mediaType, "application/octet-stream"),
				ContentID:   strings.Trim(part.Header.Get("Content-Id"), "<> "),
				Data:        body,
				Size:        int64(len(body)),
			})
		}
		return nil
	})
	parsed.TextBody = strings.Join(textParts, "\n")
	parsed.HTMLBody = strings.Join(htmlParts, "\n")

	referenced := referencedContentIDs(parsed.HTMLBody)
	for i := range attachments {
		if !referenced[attachments[i].ContentID] {
			attachments[i].ContentID = ""
		}
	}
	return attachments, errors.Join(firstProblem, walkErr)
}

func attachmentFilename(header message.Header) string {
	filename, _ := (&mail.AttachmentHeader{Header: header}).Filename()
	return cmp.Or(strings.TrimSpace(filename), "attachment")
}

func referencedContentIDs(htmlBody string) map[string]bool {
	referenced := map[string]bool{}
	for _, match := range contentIDReference.FindAllStringSubmatch(htmlBody, -1) {
		referenced[match[1]] = true
		if unescaped, err := url.PathUnescape(match[1]); err == nil {
			referenced[unescaped] = true
		}
	}
	return referenced
}

func plainText(textBody, htmlBody string) string {
	source := textBody
	if strings.TrimSpace(source) == "" {
		source = html.UnescapeString(stripTags(htmlBody))
	}
	words := strings.Fields(source)
	visible := words[:0]
	for _, word := range words {
		if strings.Trim(word, invisibleCharacters) != "" {
			visible = append(visible, word)
		}
	}
	return strings.Join(visible, " ")
}

func stripTags(htmlBody string) string {
	lower := asciiLower(htmlBody)
	var text strings.Builder
	for position := 0; position < len(htmlBody); {
		offset := strings.IndexByte(htmlBody[position:], '<')
		if offset < 0 {
			text.WriteString(htmlBody[position:])
			break
		}
		tag := position + offset
		text.WriteString(htmlBody[position:tag])
		end := endOfMarkup(lower, tag)
		if end == tag {
			text.WriteByte('<')
			end++
		} else {
			text.WriteByte(' ')
		}
		position = end
	}
	return text.String()
}

func endOfMarkup(lower string, tag int) int {
	rest := lower[tag+1:]
	if rest == "" || !strings.ContainsRune("abcdefghijklmnopqrstuvwxyz/!?", rune(rest[0])) {
		return tag
	}
	closing, skipped := ">", 1
	if strings.HasPrefix(rest, "!--") {
		closing, skipped = "-->", 3
	}
	for _, name := range tagsWithHiddenText {
		if after, found := strings.CutPrefix(rest, name); found && (after == "" || strings.ContainsAny(after[:1], " \t\r\n/>")) {
			closing, skipped = "</"+name, 0
		}
	}
	end := strings.Index(rest, closing)
	if end < 0 {
		return len(lower)
	}
	return tag + 1 + end + skipped
}

func asciiLower(text string) string {
	lower := []byte(text)
	for i, character := range lower {
		if 'A' <= character && character <= 'Z' {
			lower[i] = character + 'a' - 'A'
		}
	}
	return string(lower)
}

func headerRecipients(header mail.Header) []store.Recipient {
	var recipients []store.Recipient
	seen := map[store.Recipient]bool{}
	for _, field := range recipientHeaderKind {
		for _, address := range headerAddresses(header, field.header) {
			recipient := store.Recipient{Email: normalizeEmail(address), Type: field.kind}
			if recipient.Email == "" || seen[recipient] {
				continue
			}
			seen[recipient] = true
			recipients = append(recipients, recipient)
		}
	}
	return recipients
}

func headerAddresses(header mail.Header, name string) []string {
	parsed, err := header.AddressList(name)
	if err != nil {
		return addressInFreeText.FindAllString(header.Get(name), -1)
	}
	addresses := make([]string, len(parsed))
	for i, address := range parsed {
		addresses[i] = address.Address
	}
	return addresses
}

func resolveRecipients(envelopeTo []string, fromHeaders []store.Recipient) []store.Recipient {
	recipients := make([]store.Recipient, 0, len(fromHeaders)+len(envelopeTo))
	delivered := map[string]bool{}
	for _, address := range envelopeTo {
		delivered[normalizeEmail(address)] = true
	}
	listed := map[string]bool{"": true}
	for _, recipient := range fromHeaders {
		recipient.InInbox = delivered[recipient.Email]
		listed[recipient.Email] = true
		recipients = append(recipients, recipient)
	}
	for _, address := range envelopeTo {
		email := normalizeEmail(address)
		if listed[email] {
			continue
		}
		listed[email] = true
		recipients = append(recipients, store.Recipient{Email: email, Type: "bcc", InInbox: true})
	}
	return recipients
}

func normalizeEmail(email string) string {
	return strings.TrimSpace(strings.ToLower(email))
}
