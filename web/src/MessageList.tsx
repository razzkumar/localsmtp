import { buildRoute, formatFullDate, formatListDate, senderName } from "./lib";
import type { Box, MessageAction, MessagePage, MessageSummary } from "./types";
import { Icon, IconButton } from "./ui";

type Act = (action: MessageAction, ids: string[]) => void;

export function MessageList({
  email,
  box,
  search,
  list,
  selected,
  onSelect,
  onAct,
  onPage,
  onRefresh,
  onCompose,
}: {
  email: string;
  box: Box;
  search: string;
  list: MessagePage;
  selected: ReadonlySet<string>;
  onSelect: (ids: Set<string>) => void;
  onAct: Act;
  onPage: (page: number) => void;
  onRefresh: () => void;
  onCompose: () => void;
}) {
  const { messages, page, limit, total, hasMore } = list;
  const ids = [...selected];
  const allSelected = messages.length > 0 && ids.length === messages.length;
  const first = (page - 1) * limit + 1;

  const toggle = (id: string) => {
    const next = new Set(selected);
    if (!next.delete(id)) {
      next.add(id);
    }
    onSelect(next);
  };

  return (
    <>
      <div className="toolbar" role="toolbar" aria-label="Messages">
        <input
          type="checkbox"
          aria-label="Select all on this page"
          checked={allSelected}
          disabled={messages.length === 0}
          ref={(input) => {
            if (input) {
              input.indeterminate = ids.length > 0 && !allSelected;
            }
          }}
          onChange={() => onSelect(allSelected ? new Set() : new Set(messages.map((message) => message.id)))}
        />
        {ids.length > 0 ? (
          <>
            {box !== "sent" && (
              <>
                <IconButton icon="read" label="Mark as read" onClick={() => onAct("read", ids)} />
                <IconButton icon="unread" label="Mark as unread" onClick={() => onAct("unread", ids)} />
              </>
            )}
            <IconButton icon="trash" label={deleteLabel(box)} onClick={() => onAct("delete", ids)} />
            <span className="toolbar-text">{ids.length} selected</span>
          </>
        ) : (
          <IconButton icon="refresh" label="Refresh" onClick={onRefresh} />
        )}
        <span className="spacer" />
        {messages.length > 0 && (
          <span className="toolbar-text">
            {first}–{first + messages.length - 1} of {total}
          </span>
        )}
        <IconButton icon="previous" label="Newer page" disabled={page === 1} onClick={() => onPage(page - 1)} />
        <IconButton icon="next" label="Older page" disabled={!hasMore} onClick={() => onPage(page + 1)} />
      </div>
      {messages.length === 0 ? (
        <EmptyState email={email} box={box} search={search} onCompose={onCompose} />
      ) : (
        <ul className="rows" data-box={box}>
          {messages.map((message) => (
            <Row
              key={message.id}
              message={message}
              email={email}
              box={box}
              selected={selected.has(message.id)}
              onToggle={() => toggle(message.id)}
              onAct={onAct}
            />
          ))}
        </ul>
      )}
    </>
  );
}

function Row({
  message,
  email,
  box,
  selected,
  onToggle,
  onAct,
}: {
  message: MessageSummary;
  email: string;
  box: Box;
  selected: boolean;
  onToggle: () => void;
  onAct: Act;
}) {
  const subject = message.subject || "(no subject)";
  const recipients = message.to.join(", ") || "no recipients";
  const unread = box !== "sent" && !message.read;

  return (
    <li className="row" data-id={message.id} data-unread={unread || undefined} data-selected={selected || undefined}>
      <input type="checkbox" aria-label={`Select ${subject}`} checked={selected} onChange={onToggle} />
      <a className="row-link" href={buildRoute(email, box, message.id)}>
        {unread && <span className="sr-only">Unread.</span>}
        <span className="row-people" title={box === "sent" ? recipients : message.from}>
          {box === "sent" ? `To: ${recipients}` : senderName(message)}
          {box === "all" && <span className="row-to"> to {recipients}</span>}
        </span>
        <span className="row-text">
          <span className="row-subject">{subject}</span>
          {message.snippet && <span className="row-snippet">{message.snippet}</span>}
        </span>
        {message.hasAttachments && <Icon name="clip" label="Has attachments" />}
        <time dateTime={message.createdAt} title={formatFullDate(message.createdAt)}>
          {formatListDate(message.createdAt)}
        </time>
      </a>
      <div className="row-actions">
        {box !== "sent" && (
          <IconButton
            icon={unread ? "read" : "unread"}
            label={unread ? "Mark as read" : "Mark as unread"}
            onClick={() => onAct(unread ? "read" : "unread", [message.id])}
          />
        )}
        <IconButton icon="trash" label={deleteLabel(box)} onClick={() => onAct("delete", [message.id])} />
      </div>
    </li>
  );
}

export function deleteLabel(box: Box): string {
  return box === "all" ? "Delete for everyone" : "Delete";
}

function EmptyState({
  email,
  box,
  search,
  onCompose,
}: {
  email: string;
  box: Box;
  search: string;
  onCompose: () => void;
}) {
  if (search) {
    return (
      <div className="empty">
        <h2>No mail matches “{search}”</h2>
        <p>Search looks at subjects, addresses and message text.</p>
      </div>
    );
  }
  const text = {
    inbox: [`No mail for ${email} yet`, "Point your app's SMTP settings at LocalSMTP. Mail it sends to this address shows up here."],
    sent: [`Nothing sent from ${email}`, "Mail your app sends with this From address shows up here."],
    all: ["No mail captured yet", "Every message LocalSMTP receives shows up here, whoever it was sent to."],
  }[box];
  return (
    <div className="empty">
      <h2>{text[0]}</h2>
      <p>{text[1]}</p>
      <button type="button" className="button" onClick={onCompose}>Send a test email</button>
    </div>
  );
}
