export type Box = "inbox" | "sent" | "all";

export type User = {
  email: string;
  emails: string[];
};

export type AccountSummary = {
  email: string;
  unread: number;
};

export type MessageSummary = {
  id: string;
  from: string;
  fromName: string;
  to: string[];
  subject: string;
  snippet: string;
  createdAt: string;
  read: boolean;
  hasAttachments: boolean;
};

export type MessagePage = {
  messages: MessageSummary[];
  page: number;
  limit: number;
  total: number;
  hasMore: boolean;
};

export type Attachment = {
  id: number;
  filename: string;
  contentType: string;
  contentId: string;
  size: number;
};

export type MessageDetail = {
  id: string;
  from: string;
  fromName: string;
  envelopeFrom: string;
  to: string[];
  cc: string[];
  bcc: string[];
  subject: string;
  text: string;
  html: string;
  createdAt: string;
  rawSize: number;
  attachments: Attachment[];
};

export type MessageAction = "read" | "unread" | "delete";

export type Draft = {
  to: string;
  subject: string;
  text: string;
  html: string;
  original: { text: string; html: string; hasAttachments: boolean } | null;
};
