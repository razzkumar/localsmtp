package api

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"net/smtp"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.io/razzkumar/localsmtp/internal/auth"
	"github.io/razzkumar/localsmtp/internal/config"
	"github.io/razzkumar/localsmtp/internal/pagination"
	"github.io/razzkumar/localsmtp/internal/sse"
	"github.io/razzkumar/localsmtp/internal/store"
	webassets "github.io/razzkumar/localsmtp/web"
)

const (
	maxBodyBytes = 25 << 20

	contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src * 'unsafe-inline'; " +
		"img-src * data: blob:; font-src * data:; media-src *; object-src 'none'; frame-ancestors 'none'"

	uiMissingMessage = "UI not built. Run npm install && npm run build inside ./web."
)

type Server struct {
	cfg      config.Config
	store    *store.Store
	auth     *auth.Manager
	hub      *sse.Hub
	logger   *slog.Logger
	smtpAddr string
	api      http.Handler
	staticFS fs.FS
}

func NewServer(cfg config.Config, store *store.Store, authManager *auth.Manager, hub *sse.Hub, logger *slog.Logger) *Server {
	staticFS, err := webassets.Dist()
	if err != nil {
		logger.Warn("ui assets not embedded", "error", err)
	}
	server := &Server{
		cfg:      cfg,
		store:    store,
		auth:     authManager,
		hub:      hub,
		logger:   logger,
		smtpAddr: fmt.Sprintf("127.0.0.1:%d", cfg.SMTPPort),
		staticFS: staticFS,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/login", server.handleLogin)
	mux.HandleFunc("POST /api/logout", server.handleLogout)
	mux.HandleFunc("GET /api/me", server.handleMe)
	mux.HandleFunc("GET /api/accounts", server.handleAccounts)
	mux.HandleFunc("GET /api/messages", server.withMailbox(server.handleMessages))
	mux.HandleFunc("POST /api/messages/actions", server.withMailbox(server.handleMessageActions))
	mux.HandleFunc("GET /api/messages/{id}", server.withMailbox(server.handleMessageDetail))
	mux.HandleFunc("DELETE /api/messages/{id}", server.withMailbox(server.handleMessageDelete))
	mux.HandleFunc("GET /api/messages/{id}/raw", server.withMailbox(server.handleMessageRaw))
	mux.HandleFunc("GET /api/messages/{id}/attachments/{attachmentID}", server.withMailbox(server.handleAttachment))
	mux.HandleFunc("GET /api/stream", server.handleStream)
	mux.HandleFunc("POST /api/send", server.withMailbox(server.handleSend))
	server.api = blockCrossSiteWrites(mux)
	return server
}

func blockCrossSiteWrites(next http.Handler) http.Handler {
	protection := http.NewCrossOriginProtection()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := protection.Check(r); err != nil && !browserAsksBeforeSendingCrossOrigin(r) {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func browserAsksBeforeSendingCrossOrigin(r *http.Request) bool {
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return r.Method == http.MethodDelete || mediaType == "application/json"
}

type mailbox struct {
	email string
	box   string
}

func (s *Server) withMailbox(next func(http.ResponseWriter, *http.Request, mailbox)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		email, err := s.sessionEmailForRequest(r)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		box := r.URL.Query().Get("box")
		switch box {
		case "":
			box = store.BoxInbox
		case store.BoxInbox, store.BoxSent, store.BoxAll:
		default:
			http.Error(w, "invalid box", http.StatusBadRequest)
			return
		}
		next(w, r, mailbox{email: email, box: box})
	}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")

	path := r.URL.Path
	if strings.HasPrefix(path, "/api/") {
		s.api.ServeHTTP(w, r)
		return
	}
	if strings.HasPrefix(path, "/webhooks") {
		http.NotFound(w, r)
		return
	}
	if path == "/health" {
		s.handleHealth(w, r)
		return
	}
	if path == "/ready" {
		s.handleReady(w, r)
		return
	}
	if path == "/metrics" {
		s.handleMetrics(w, r)
		return
	}

	s.serveStatic(w, r)
}

func (s *Server) serveStatic(w http.ResponseWriter, r *http.Request) {
	cleaned := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if cleaned == "" {
		cleaned = "index.html"
	}

	if strings.HasPrefix(cleaned, "assets/") {
		if s.serveEmbeddedFile(w, r, cleaned) {
			return
		}
		http.NotFound(w, r)
		return
	}

	if s.serveEmbeddedFile(w, r, cleaned) {
		return
	}

	if s.serveEmbeddedFile(w, r, "index.html") {
		return
	}

	s.respondText(w, http.StatusNotFound, uiMissingMessage)
}

func (s *Server) serveEmbeddedFile(w http.ResponseWriter, r *http.Request, name string) bool {
	file, err := s.staticFS.Open(name)
	if err != nil {
		return false
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil || info.IsDir() {
		return false
	}

	if seeker, ok := file.(io.ReadSeeker); ok {
		http.ServeContent(w, r, info.Name(), info.ModTime(), seeker)
		return true
	}

	data, err := io.ReadAll(file)
	if err != nil {
		return false
	}
	reader := bytes.NewReader(data)
	http.ServeContent(w, r, info.Name(), info.ModTime(), reader)
	return true
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var payload struct {
		Email string `json:"email"`
	}
	if !decodeJSON(w, r, &payload) {
		return
	}
	email, err := auth.NormalizeEmail(payload.Email)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	now := time.Now()
	current := []string{}
	if cookie, err := r.Cookie(s.auth.CookieName()); err == nil {
		if emails, err := s.auth.Parse(cookie.Value, now); err == nil {
			current = emails
		}
	}
	if err := s.store.UpsertUser(r.Context(), email, now); err != nil {
		http.Error(w, "unable to save user", http.StatusInternalServerError)
		return
	}
	sessionEmails := uniqueEmails(append([]string{email}, current...))
	token, err := s.auth.IssueEmails(sessionEmails, now)
	if err != nil {
		http.Error(w, "unable to create session", http.StatusInternalServerError)
		return
	}
	s.setSessionCookie(w, token, now)
	s.respondJSON(w, http.StatusOK, map[string]any{"email": email, "emails": sessionEmails})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     s.auth.CookieName(),
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	emails, err := s.sessionEmails(r)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	s.respondJSON(w, http.StatusOK, map[string]any{"email": emails[0], "emails": emails})
}

func (s *Server) handleAccounts(w http.ResponseWriter, r *http.Request) {
	emails, err := s.sessionEmails(r)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	counts, err := s.store.UnreadCounts(r.Context(), emails)
	if err != nil {
		http.Error(w, "unable to load unread counts", http.StatusInternalServerError)
		return
	}
	accounts := make([]map[string]any, 0, len(emails))
	for _, email := range emails {
		accounts = append(accounts, map[string]any{
			"email":  email,
			"unread": counts[email],
		})
	}
	s.respondJSON(w, http.StatusOK, map[string]any{"accounts": accounts})
}

func (s *Server) handleMessages(w http.ResponseWriter, r *http.Request, mb mailbox) {
	search := strings.TrimSpace(r.URL.Query().Get("search"))
	params := pagination.GetPaginationParams(r.URL.Query())
	messages, total, err := s.store.ListMessages(
		r.Context(),
		mb.email,
		mb.box,
		search,
		params.Sort,
		params.Offset,
		params.Limit,
	)
	if err != nil {
		http.Error(w, "unable to list messages", http.StatusInternalServerError)
		return
	}

	hasMore := pagination.GetHasNext(params.Offset, params.Limit, total)
	nextPage := int32(0)
	if hasMore {
		nextPage = params.Page + 1
	}

	response := struct {
		Messages []messageSummary `json:"messages"`
		Page     int32            `json:"page"`
		Limit    int32            `json:"limit"`
		Total    int32            `json:"total"`
		HasMore  bool             `json:"hasMore"`
		NextPage int32            `json:"nextPage"`
	}{
		Messages: make([]messageSummary, 0, len(messages)),
		Page:     params.Page,
		Limit:    params.Limit,
		Total:    total,
		HasMore:  hasMore,
		NextPage: nextPage,
	}
	for _, msg := range messages {
		response.Messages = append(response.Messages, toSummary(msg, mb.box))
	}
	s.respondJSON(w, http.StatusOK, response)
}

func (s *Server) handleMessageActions(w http.ResponseWriter, r *http.Request, mb mailbox) {
	var payload struct {
		Action string   `json:"action"`
		IDs    []string `json:"ids"`
	}
	if !decodeJSON(w, r, &payload) {
		return
	}
	var err error
	switch payload.Action {
	case "read":
		err = s.store.MarkRead(r.Context(), mb.email, payload.IDs, time.Now())
	case "unread":
		err = s.store.MarkUnread(r.Context(), mb.email, payload.IDs)
	case "delete":
		_, err = s.store.DeleteMessages(r.Context(), mb.email, mb.box, payload.IDs)
	default:
		http.Error(w, "invalid action", http.StatusBadRequest)
		return
	}
	if err != nil {
		s.logger.Error("message action", "action", payload.Action, "error", err)
		http.Error(w, "unable to update messages", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMessageDetail(w http.ResponseWriter, r *http.Request, mb mailbox) {
	id := r.PathValue("id")
	message, recipients, attachments, err := s.store.GetMessage(r.Context(), id)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return
		}
		if errors.Is(err, sql.ErrNoRows) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		http.Error(w, "unable to load message", http.StatusInternalServerError)
		return
	}
	if err := s.store.MarkRead(r.Context(), mb.email, []string{id}, time.Now()); err != nil {
		s.logger.Warn("mark message read", "error", err)
	}

	detail := messageDetail{
		ID:           message.ID,
		From:         message.From,
		FromName:     message.FromName,
		EnvelopeFrom: message.EnvelopeFrom,
		Subject:      message.Subject,
		Text:         message.TextBody,
		HTML:         message.HTMLBody,
		CreatedAt:    message.CreatedAt.UTC().Format(time.RFC3339),
		RawSize:      message.RawSize,
		To:           []string{},
		Cc:           []string{},
		Bcc:          []string{},
		Attachments:  []attachmentSummary{},
	}
	for _, recipient := range recipients {
		switch recipient.Type {
		case "cc":
			detail.Cc = append(detail.Cc, recipient.Email)
		case "bcc":
			if mb.box != store.BoxInbox || recipient.Email == mb.email {
				detail.Bcc = append(detail.Bcc, recipient.Email)
			}
		default:
			detail.To = append(detail.To, recipient.Email)
		}
	}
	for _, attachment := range attachments {
		detail.Attachments = append(detail.Attachments, attachmentSummary{
			ID:          attachment.ID,
			Filename:    attachment.Filename,
			ContentType: attachment.ContentType,
			ContentID:   attachment.ContentID,
			Size:        attachment.Size,
		})
	}
	s.respondJSON(w, http.StatusOK, detail)
}

func (s *Server) handleMessageRaw(w http.ResponseWriter, r *http.Request, _ mailbox) {
	message, _, _, err := s.store.GetMessage(r.Context(), r.PathValue("id"))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		http.Error(w, "unable to load message", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "message/rfc822")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=message-%s.eml", message.ID))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(message.Raw)
}

func (s *Server) handleAttachment(w http.ResponseWriter, r *http.Request, _ mailbox) {
	attachmentID, err := strconv.ParseInt(r.PathValue("attachmentID"), 10, 64)
	if err != nil {
		http.Error(w, "invalid attachment id", http.StatusBadRequest)
		return
	}
	attachment, err := s.store.GetAttachment(r.Context(), r.PathValue("id"), attachmentID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		http.Error(w, "unable to load attachment", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", attachment.ContentType)
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": attachment.Filename})
	w.Header().Set("Content-Disposition", cmp.Or(disposition, "attachment"))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(attachment.Data)
}

func (s *Server) handleMessageDelete(w http.ResponseWriter, r *http.Request, mb mailbox) {
	deleted, err := s.store.DeleteMessages(r.Context(), mb.email, mb.box, []string{r.PathValue("id")})
	if err != nil {
		http.Error(w, "unable to delete", http.StatusInternalServerError)
		return
	}
	if deleted == 0 {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	if _, err := s.sessionEmails(r); err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	events, unsubscribe := s.hub.Subscribe()
	defer unsubscribe()

	_, _ = w.Write([]byte("event: ready\ndata: {}\n\n"))
	flusher.Flush()

	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case payload, open := <-events:
			if !open {
				return
			}
			_, _ = w.Write(payload)
			flusher.Flush()
		case <-ticker.C:
			_, _ = w.Write([]byte(": ping\n\n"))
			flusher.Flush()
		}
	}
}

func (s *Server) handleSend(w http.ResponseWriter, r *http.Request, mb mailbox) {
	var payload sendRequest
	if !decodeJSON(w, r, &payload) {
		return
	}
	recipients := normalizeRecipients(payload.To)
	if len(recipients) == 0 {
		http.Error(w, "at least one recipient required", http.StatusBadRequest)
		return
	}
	subject := strings.TrimSpace(payload.Subject)
	textBody := strings.TrimSpace(payload.Text)
	htmlBody := strings.TrimSpace(payload.HTML)
	if textBody == "" && htmlBody == "" {
		http.Error(w, "message body required", http.StatusBadRequest)
		return
	}

	raw := buildOutboundMessage(mb.email, recipients, subject, textBody, htmlBody)
	var auth smtp.Auth
	if s.cfg.SMTPAuthEnabled {
		host, _, _ := strings.Cut(s.smtpAddr, ":")
		auth = smtp.PlainAuth("", s.cfg.SMTPUsername, s.cfg.SMTPPassword, host)
	}
	if err := smtp.SendMail(s.smtpAddr, auth, mb.email, recipients, raw); err != nil {
		s.logger.Error("send mail", "error", err)
		http.Error(w, "unable to send mail", http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) sessionEmails(r *http.Request) ([]string, error) {
	cookie, err := r.Cookie(s.auth.CookieName())
	if err != nil {
		return nil, errors.New("missing session")
	}
	emails, err := s.auth.Parse(cookie.Value, time.Now())
	if err != nil {
		return nil, err
	}
	return emails, nil
}

func (s *Server) sessionEmailForRequest(r *http.Request) (string, error) {
	emails, err := s.sessionEmails(r)
	if err != nil {
		return "", err
	}
	requested := strings.TrimSpace(r.URL.Query().Get("email"))
	if requested == "" {
		return emails[0], nil
	}
	if !slices.Contains(emails, requested) {
		return "", errors.New("invalid session email")
	}
	return requested, nil
}

func (s *Server) setSessionCookie(w http.ResponseWriter, value string, now time.Time) {
	maxAge := int(s.auth.MaxAge().Seconds())
	http.SetCookie(w, &http.Cookie{
		Name:     s.auth.CookieName(),
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		Expires:  now.Add(s.auth.MaxAge()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(target); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return false
	}
	return true
}

func (s *Server) respondJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	s.respondText(w, http.StatusOK, "ok")
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Ping(r.Context()); err != nil {
		s.respondText(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	s.respondText(w, http.StatusOK, "ready")
}

func (s *Server) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	s.respondText(w, http.StatusOK, "metrics")
}

func (s *Server) respondText(w http.ResponseWriter, status int, payload string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(payload))
}

type messageSummary struct {
	ID             string   `json:"id"`
	From           string   `json:"from"`
	FromName       string   `json:"fromName"`
	To             []string `json:"to"`
	Subject        string   `json:"subject"`
	Snippet        string   `json:"snippet"`
	CreatedAt      string   `json:"createdAt"`
	Read           bool     `json:"read"`
	HasAttachments bool     `json:"hasAttachments"`
}

type messageDetail struct {
	ID           string              `json:"id"`
	From         string              `json:"from"`
	FromName     string              `json:"fromName"`
	EnvelopeFrom string              `json:"envelopeFrom"`
	To           []string            `json:"to"`
	Cc           []string            `json:"cc"`
	Bcc          []string            `json:"bcc"`
	Subject      string              `json:"subject"`
	Text         string              `json:"text"`
	HTML         string              `json:"html"`
	CreatedAt    string              `json:"createdAt"`
	RawSize      int64               `json:"rawSize"`
	Attachments  []attachmentSummary `json:"attachments"`
}

type attachmentSummary struct {
	ID          int64  `json:"id"`
	Filename    string `json:"filename"`
	ContentType string `json:"contentType"`
	ContentID   string `json:"contentId"`
	Size        int64  `json:"size"`
}

type sendRequest struct {
	To      []string `json:"to"`
	Subject string   `json:"subject"`
	Text    string   `json:"text"`
	HTML    string   `json:"html"`
}

func toSummary(msg store.MessageSummary, box string) messageSummary {
	to := slices.Clone(msg.RecipientGroups["to"])
	if box != store.BoxInbox {
		to = slices.Concat(to, msg.RecipientGroups["cc"], msg.RecipientGroups["bcc"])
	}
	if to == nil {
		to = []string{}
	}
	return messageSummary{
		ID:             msg.ID,
		From:           msg.From,
		FromName:       msg.FromName,
		To:             to,
		Subject:        msg.Subject,
		Snippet:        msg.Snippet,
		CreatedAt:      msg.CreatedAt.UTC().Format(time.RFC3339),
		Read:           msg.Read,
		HasAttachments: msg.HasAttachments,
	}
}

func normalizeRecipients(recipients []string) []string {
	seen := map[string]struct{}{}
	result := []string{}
	for _, recipient := range recipients {
		trimmed := strings.ToLower(strings.TrimSpace(recipient))
		if trimmed == "" {
			continue
		}
		if _, ok := seen[trimmed]; ok {
			continue
		}
		seen[trimmed] = struct{}{}
		result = append(result, trimmed)
	}
	return result
}

func buildOutboundMessage(from string, to []string, subject, textBody, htmlBody string) []byte {
	boundary := fmt.Sprintf("localsmtp-%d", time.Now().UnixNano())
	from = sanitizeHeader(from)
	subject = sanitizeHeader(subject)
	cleanTo := make([]string, 0, len(to))
	for _, recipient := range to {
		cleanTo = append(cleanTo, sanitizeHeader(recipient))
	}
	headers := []string{
		fmt.Sprintf("From: %s", from),
		fmt.Sprintf("To: %s", strings.Join(cleanTo, ", ")),
		fmt.Sprintf("Subject: %s", subject),
		fmt.Sprintf("Date: %s", time.Now().Format(time.RFC1123Z)),
		"MIME-Version: 1.0",
	}

	if textBody != "" && htmlBody != "" {
		headers = append(headers, fmt.Sprintf("Content-Type: multipart/alternative; boundary=%q", boundary))
		body := []string{
			"",
			fmt.Sprintf("--%s", boundary),
			"Content-Type: text/plain; charset=utf-8",
			"",
			textBody,
			fmt.Sprintf("--%s", boundary),
			"Content-Type: text/html; charset=utf-8",
			"",
			htmlBody,
			fmt.Sprintf("--%s--", boundary),
			"",
		}
		return []byte(strings.Join(append(headers, body...), "\r\n"))
	}

	contentType := "text/plain"
	body := textBody
	if body == "" {
		contentType = "text/html"
		body = htmlBody
	}
	headers = append(headers, fmt.Sprintf("Content-Type: %s; charset=utf-8", contentType))
	return []byte(strings.Join(append(headers, "", body, ""), "\r\n"))
}

func sanitizeHeader(value string) string {
	cleaned := strings.ReplaceAll(value, "\r", "")
	cleaned = strings.ReplaceAll(cleaned, "\n", "")
	return strings.TrimSpace(cleaned)
}

func uniqueEmails(emails []string) []string {
	seen := map[string]struct{}{}
	result := make([]string, 0, len(emails))
	for _, email := range emails {
		if email == "" {
			continue
		}
		if _, ok := seen[email]; ok {
			continue
		}
		seen[email] = struct{}{}
		result = append(result, email)
	}
	return result
}
