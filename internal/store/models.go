package store

import "time"

type User struct {
	Email     string
	CreatedAt time.Time
	LastLogin time.Time
}

type Message struct {
	ID           string
	From         string
	FromName     string
	EnvelopeFrom string
	Subject      string
	Plain        string
	TextBody     string
	HTMLBody     string
	Raw          []byte
	RawSize      int64
	CreatedAt    time.Time
}

type Recipient struct {
	Email   string
	Type    string
	InInbox bool
}

type Attachment struct {
	ID          int64
	MessageID   string
	Filename    string
	ContentType string
	ContentID   string
	Data        []byte
	Size        int64
}

type MessageSummary struct {
	ID              string
	From            string
	FromName        string
	Subject         string
	Snippet         string
	CreatedAt       time.Time
	Read            bool
	HasAttachments  bool
	RecipientGroups map[string][]string
}
