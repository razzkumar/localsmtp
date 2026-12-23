import type { Attachment, Box, Draft, MessageDetail } from "./types";

export type Route = {
  email: string;
  box: Box;
  id: string | null;
};

const boxes: readonly string[] = ["inbox", "sent", "all"];

export function buildRoute(email: string, box: Box, id?: string | null): string {
  const base = `#/${encodeURIComponent(email)}/${box}`;
  return id ? `${base}/${encodeURIComponent(id)}` : base;
}

export function parseRoute(hash: string, emails: string[]): Route {
  const [email, box, id] = hash.replace(/^#\/?/, "").split("/").map(decodeSegment);
  return {
    email: emails.includes(email) ? email : emails[0],
    box: boxes.includes(box) ? (box as Box) : "inbox",
    id: id || null,
  };
}

function decodeSegment(segment: string): string {
  try {
    return decodeURIComponent(segment);
  } catch {
    return "";
  }
}

export function emailDocument(html: string, attachments: Attachment[], urlFor: (attachment: Attachment) => string): string {
  const urls = new Map(attachments.map((attachment) => [attachment.contentId, urlFor(attachment)]));
  urls.delete("");
  const linked = html.replace(
    /cid:([^"'<>()\s]+)/gi,
    (reference, contentId: string) => urls.get(contentId) ?? urls.get(decodeSegment(contentId)) ?? reference,
  );
  return `<base target="_blank"><meta name="referrer" content="no-referrer">${linked}`;
}

export function senderName(message: { from: string; fromName: string }): string {
  return message.fromName || message.from;
}

export function formatListDate(value: string, now = new Date()): string {
  const date = new Date(value);
  if (date.toDateString() === now.toDateString()) {
    return date.toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" });
  }
  if (date.getFullYear() === now.getFullYear()) {
    return date.toLocaleDateString(undefined, { month: "short", day: "numeric" });
  }
  return date.toLocaleDateString(undefined, { year: "2-digit", month: "numeric", day: "numeric" });
}

export function formatFullDate(value: string): string {
  return new Date(value).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
}

export function formatBytes(size: number): string {
  if (size < 1024) {
    return `${size} B`;
  }
  if (size < 1024 * 1024) {
    return `${(size / 1024).toFixed(1)} KB`;
  }
  return `${(size / (1024 * 1024)).toFixed(1)} MB`;
}

export const emptyDraft: Draft = { to: "", subject: "", text: "", html: "", original: null };

export function replyDraft(message: MessageDetail, self: string): Draft {
  const to = message.from === self ? message.to.join(", ") : message.from;
  const quoted = message.text.trimEnd().split(/\r?\n/).map((line) => `> ${line}`).join("\n");
  return {
    ...emptyDraft,
    to,
    subject: withPrefix("Re:", message.subject),
    text: `\n\nOn ${formatFullDate(message.createdAt)}, ${senderName(message)} wrote:\n${quoted}`,
  };
}

export function forwardDraft(message: MessageDetail): Draft {
  const header = [
    "---------- Forwarded message ----------",
    `From: ${message.fromName ? `${message.fromName} <${message.from}>` : message.from}`,
    `Date: ${formatFullDate(message.createdAt)}`,
    `Subject: ${message.subject}`,
    `To: ${message.to.join(", ")}`,
  ].join("\n");
  return {
    ...emptyDraft,
    subject: withPrefix("Fwd:", message.subject),
    text: `\n\n${header}`,
    original: { text: message.text, html: message.html, hasAttachments: message.attachments.length > 0 },
  };
}

export function outgoingBody({ text, html, original }: Draft): { text: string; html: string } {
  if (!original) {
    return { text, html };
  }
  const note = `<div style="white-space:pre-wrap">${escapeHTML(text)}</div><br>`;
  return {
    text: `${text}\n\n${original.text}`,
    html: original.html && note + original.html,
  };
}

function escapeHTML(text: string): string {
  return text.replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;");
}

function withPrefix(prefix: string, subject: string): string {
  return subject.toLowerCase().startsWith(prefix.toLowerCase()) ? subject : `${prefix} ${subject}`.trim();
}
