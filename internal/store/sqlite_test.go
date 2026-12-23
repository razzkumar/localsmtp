package store

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"
)

func openStore(t *testing.T, path string, maxMessages int) *Store {
	t.Helper()
	s, err := Open(t.Context(), path, maxMessages)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if err := s.EnsureSchema(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s
}

func insert(t *testing.T, s *Store, id string, recipients ...Recipient) {
	t.Helper()
	message := Message{ID: id, From: "from@x.com", FromName: "Sender", Subject: "subject " + id, Plain: "body 100% " + id, Raw: []byte("raw"), CreatedAt: time.Unix(1000, 0)}
	if err := s.InsertMessage(t.Context(), message, recipients, nil); err != nil {
		t.Fatal(err)
	}
}

func inbox(email string) Recipient {
	return Recipient{Email: email, Type: "to", InInbox: true}
}

func list(t *testing.T, s *Store, email, box, search string) []string {
	t.Helper()
	messages, total, err := s.ListMessages(t.Context(), email, box, search, "newest", 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if int(total) != len(messages) {
		t.Errorf("total = %d, listed %d", total, len(messages))
	}
	ids := []string{}
	for _, message := range messages {
		ids = append(ids, message.ID)
	}
	return ids
}

func expect(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func TestListKeepsArrivalOrderWithinOneSecond(t *testing.T) {
	s := openStore(t, "", 0)
	want := []string{}
	for _, id := range []string{"m", "a", "z", "c", "b"} {
		insert(t, s, id, inbox("me@x.com"))
		want = slices.Insert(want, 0, id)
	}
	expect(t, "newest first", list(t, s, "me@x.com", BoxInbox, ""), want...)
}

func TestOldestFirst(t *testing.T) {
	s := openStore(t, "", 0)
	insert(t, s, "1", inbox("me@x.com"))
	insert(t, s, "2", inbox("me@x.com"))
	messages, _, err := s.ListMessages(t.Context(), "me@x.com", BoxInbox, "", "oldest", 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 1 || messages[0].ID != "1" {
		t.Errorf("oldest = %+v", messages)
	}
}

func TestCancelledRequestKeepsTheInMemoryDatabase(t *testing.T) {
	s := openStore(t, "", 0)
	insert(t, s, "1", inbox("a@x.com"))
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()

	if _, _, err := s.ListMessages(cancelled, "a@x.com", BoxInbox, "body", "newest", 0, 10); err != nil {
		t.Errorf("list: %v", err)
	}
	if _, _, _, err := s.GetMessage(cancelled, "1"); err != nil {
		t.Errorf("get: %v", err)
	}
	if _, err := s.UnreadCounts(cancelled, []string{"a@x.com"}); err != nil {
		t.Errorf("unread: %v", err)
	}
	if err := s.MarkRead(cancelled, "a@x.com", []string{"1"}, time.Now()); err != nil {
		t.Errorf("mark read: %v", err)
	}
	if err := s.InsertMessage(cancelled, Message{ID: "2", Raw: []byte("raw")}, []Recipient{inbox("a@x.com")}, nil); err != nil {
		t.Errorf("insert: %v", err)
	}
	if err := s.Ping(cancelled); err != nil {
		t.Errorf("ping: %v", err)
	}
	expect(t, "all mail", list(t, s, "a@x.com", BoxAll, ""), "1", "2")
}

func TestOnlyDeliveredMailCountsAsUnread(t *testing.T) {
	s := openStore(t, "", 0)
	insert(t, s, "1", inbox("a@x.com"), Recipient{Email: "named-only@x.com", Type: "to"})
	insert(t, s, "2", inbox("a@x.com"))
	if _, err := s.DeleteMessages(t.Context(), "a@x.com", BoxInbox, []string{"2"}); err != nil {
		t.Fatal(err)
	}
	expect(t, "named-only inbox", list(t, s, "named-only@x.com", BoxInbox, ""))
	counts, err := s.UnreadCounts(t.Context(), []string{"a@x.com", "named-only@x.com"})
	if err != nil {
		t.Fatal(err)
	}
	if counts["a@x.com"] != 1 || counts["named-only@x.com"] != 0 {
		t.Errorf("unread = %v", counts)
	}
}

func TestDeleteOnlyAffectsTheChosenBox(t *testing.T) {
	s := openStore(t, "", 0)
	insert(t, s, "1", inbox("a@x.com"), inbox("b@x.com"))

	if _, err := s.DeleteMessages(t.Context(), "a@x.com", BoxInbox, []string{"1"}); err != nil {
		t.Fatal(err)
	}
	expect(t, "a inbox", list(t, s, "a@x.com", BoxInbox, ""))
	expect(t, "b inbox", list(t, s, "b@x.com", BoxInbox, ""), "1")
	expect(t, "sender's sent", list(t, s, "from@x.com", BoxSent, ""), "1")

	if _, err := s.DeleteMessages(t.Context(), "from@x.com", BoxSent, []string{"1"}); err != nil {
		t.Fatal(err)
	}
	expect(t, "sender's sent", list(t, s, "from@x.com", BoxSent, ""))
	expect(t, "all mail", list(t, s, "a@x.com", BoxAll, ""), "1")

	if _, err := s.DeleteMessages(t.Context(), "a@x.com", BoxAll, []string{"1"}); err != nil {
		t.Fatal(err)
	}
	expect(t, "all mail", list(t, s, "a@x.com", BoxAll, ""))
	expect(t, "b inbox", list(t, s, "b@x.com", BoxInbox, ""))
}

func TestReadStateIsPerMailbox(t *testing.T) {
	s := openStore(t, "", 0)
	insert(t, s, "1", inbox("a@x.com"), inbox("b@x.com"))
	insert(t, s, "2", inbox("a@x.com"))

	unread := func() map[string]int32 {
		counts, err := s.UnreadCounts(t.Context(), []string{"a@x.com", "b@x.com"})
		if err != nil {
			t.Fatal(err)
		}
		return counts
	}
	if err := s.MarkRead(t.Context(), "a@x.com", []string{"1", "2", "missing"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := unread(); got["a@x.com"] != 0 || got["b@x.com"] != 1 {
		t.Errorf("after read: %v", got)
	}
	if err := s.MarkUnread(t.Context(), "a@x.com", []string{"1"}); err != nil {
		t.Fatal(err)
	}
	if got := unread(); got["a@x.com"] != 1 {
		t.Errorf("after unread: %v", got)
	}
}

func TestSearch(t *testing.T) {
	s := openStore(t, "", 0)
	insert(t, s, "1", inbox("a@x.com"), Recipient{Email: "secret@x.com", Type: "bcc", InInbox: true})

	for _, tt := range []struct {
		box, search string
		found       bool
	}{
		{BoxInbox, "subject 1", true},
		{BoxInbox, "body", true},
		{BoxInbox, "sender", true},
		{BoxInbox, "100%", true},
		{BoxInbox, "b%y", false},
		{BoxInbox, "s_bject", false},
		{BoxInbox, "secret", false},
		{BoxAll, "secret", true},
	} {
		if got := len(list(t, s, "a@x.com", tt.box, tt.search)) == 1; got != tt.found {
			t.Errorf("search %q in %s: found = %v, want %v", tt.search, tt.box, got, tt.found)
		}
	}
}

func TestMaxMessagesRemovesTheOldest(t *testing.T) {
	s := openStore(t, "", 3)
	for i := range 5 {
		insert(t, s, strconv.Itoa(i), inbox("a@x.com"))
	}
	expect(t, "kept", list(t, s, "a@x.com", BoxInbox, ""), "4", "3", "2")

	var orphans int
	if err := s.db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM recipients WHERE message_id NOT IN (SELECT id FROM messages);`).Scan(&orphans); err != nil {
		t.Fatal(err)
	}
	if orphans != 0 {
		t.Errorf("%d recipients left behind", orphans)
	}
}

func TestExistingDatabaseIsUpgraded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := Open(t.Context(), path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.db.ExecContext(t.Context(), migrations[0]+`
        INSERT INTO messages VALUES ('1', 'from@x.com', 'old', 'line one' || char(13) || char(10) || 'line two', '', 'raw', 3, 1000);
        INSERT INTO recipients (message_id, email, type) VALUES ('1', 'a@x.com', 'to');`); err != nil {
		t.Fatal(err)
	}
	old.Close()

	for range 2 {
		s := openStore(t, path, 0)
		messages, _, err := s.ListMessages(t.Context(), "a@x.com", BoxInbox, "", "newest", 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(messages) != 1 || messages[0].Snippet != "line one line two" || messages[0].Read {
			t.Errorf("messages = %+v", messages)
		}
		s.Close()
	}
}
