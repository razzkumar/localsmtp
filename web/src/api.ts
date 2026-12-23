import { outgoingBody } from "./lib";
import type { AccountSummary, Box, Draft, MessageAction, MessageDetail, MessagePage, User } from "./types";

export class ApiError extends Error {
  status: number;

  constructor(status: number, message: string) {
    super(message);
    this.status = status;
  }
}

async function send(path: string, options: RequestInit = {}): Promise<Response> {
  const response = await fetch(path, options);
  if (!response.ok) {
    const message = (await response.text()).trim();
    throw new ApiError(response.status, message || response.statusText);
  }
  return response;
}

async function getJSON<T>(path: string, signal?: AbortSignal): Promise<T> {
  const response = await send(path, { signal });
  return response.json();
}

function post(path: string, body?: unknown): Promise<Response> {
  return send(path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
}

export function rawMessageUrl(id: string): string {
  return `/api/messages/${id}/raw`;
}

export function attachmentUrl(messageId: string, attachmentId: number): string {
  return `/api/messages/${messageId}/attachments/${attachmentId}`;
}

export function getMe(): Promise<User> {
  return getJSON("/api/me");
}

export async function login(email: string): Promise<User> {
  const response = await post("/api/login", { email });
  return response.json();
}

export async function logout(): Promise<void> {
  await post("/api/logout");
}

export async function getAccounts(signal?: AbortSignal): Promise<AccountSummary[]> {
  const { accounts } = await getJSON<{ accounts: AccountSummary[] }>("/api/accounts", signal);
  return accounts;
}

export function listMessages(
  query: { email: string; box: Box; search: string; page: number; limit: number },
  signal?: AbortSignal,
): Promise<MessagePage> {
  const params = new URLSearchParams({
    email: query.email,
    box: query.box,
    search: query.search,
    page: String(query.page),
    limit: String(query.limit),
  });
  return getJSON(`/api/messages?${params}`, signal);
}

export function getMessage(email: string, box: Box, id: string, signal?: AbortSignal): Promise<MessageDetail> {
  return getJSON(`/api/messages/${encodeURIComponent(id)}?${new URLSearchParams({ email, box })}`, signal);
}

export async function getRawMessage(id: string, signal?: AbortSignal): Promise<string> {
  const response = await send(rawMessageUrl(id), { signal });
  return response.text();
}

export async function updateMessages(email: string, box: Box, action: MessageAction, ids: string[]): Promise<void> {
  await post(`/api/messages/actions?${new URLSearchParams({ email, box })}`, { action, ids });
}

export async function sendMessage(email: string, draft: Draft): Promise<void> {
  await post(`/api/send?${new URLSearchParams({ email })}`, {
    ...outgoingBody(draft),
    subject: draft.subject,
    to: draft.to.split(",").map((address) => address.trim()).filter(Boolean),
  });
}
