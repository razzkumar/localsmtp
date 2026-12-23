import { useEffect, useMemo, useState, type SyntheticEvent } from "react";
import { attachmentUrl, getMessage, getRawMessage, rawMessageUrl } from "./api";
import { emailDocument, formatBytes, formatFullDate, forwardDraft, replyDraft, senderName } from "./lib";
import { deleteLabel } from "./MessageList";
import type { Box, Draft, MessageDetail } from "./types";
import { errorMessage, Icon, IconButton } from "./ui";

type View = "html" | "text" | "raw";

export function Reader({
  id,
  email,
  box,
  newerHref,
  olderHref,
  onBack,
  onDelete,
  onUnread,
  onCompose,
  onOpened,
}: {
  id: string;
  email: string;
  box: Box;
  newerHref: string | null;
  olderHref: string | null;
  onBack: () => void;
  onDelete: () => void;
  onUnread: () => void;
  onCompose: (draft: Draft) => void;
  onOpened: () => void;
}) {
  const [message, setMessage] = useState<MessageDetail | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    getMessage(email, box, id, controller.signal).then(
      (loaded) => {
        setMessage(loaded);
        onOpened();
      },
      (failure) => {
        if (!controller.signal.aborted) {
          setError(errorMessage(failure));
        }
      },
    );
    return () => controller.abort();
  }, [email, box, id, onOpened]);

  return (
    <article className="reader" aria-busy={!message && !error}>
      <div className="toolbar" role="toolbar" aria-label="Message">
        <IconButton icon="back" label="Back to list" onClick={onBack} />
        <IconButton icon="trash" label={deleteLabel(box)} disabled={!message} onClick={onDelete} />
        {box !== "sent" && (
          <IconButton icon="unread" label="Mark as unread" disabled={!message} onClick={onUnread} />
        )}
        <IconButton
          icon="reply"
          label="Reply"
          disabled={!message}
          data-shortcut="r"
          onClick={() => message && onCompose(replyDraft(message, email))}
        />
        <IconButton
          icon="forward"
          label="Forward"
          disabled={!message}
          data-shortcut="f"
          onClick={() => message && onCompose(forwardDraft(message))}
        />
        <span className="spacer" />
        <NeighbourLink href={newerHref} icon="previous" label="Newer message" />
        <NeighbourLink href={olderHref} icon="next" label="Older message" />
      </div>
      {error && (
        <div className="empty">
          <h2>This message can't be opened</h2>
          <p>{error === "not found" ? "It may have been deleted." : error}</p>
        </div>
      )}
      {message && <Message message={message} />}
    </article>
  );
}

function NeighbourLink({ href, icon, label }: { href: string | null; icon: "previous" | "next"; label: string }) {
  if (!href) {
    return <IconButton icon={icon} label={label} disabled />;
  }
  return (
    <a className="icon-button" href={href} aria-label={label} title={label}>
      <Icon name={icon} />
    </a>
  );
}

function Message({ message }: { message: MessageDetail }) {
  const [view, setView] = useState<View>(message.html ? "html" : message.text ? "text" : "raw");
  const [phoneWidth, setPhoneWidth] = useState(false);
  const files = message.attachments.filter((attachment) => !attachment.contentId);
  const recipients = [...message.to, ...message.cc, ...message.bcc];

  return (
    <>
      <header className="message-header">
        <h1>{message.subject || "(no subject)"}</h1>
        <div className="message-sender">
          <span className="avatar" aria-hidden="true">{senderName(message).charAt(0)}</span>
          <div className="message-people">
            <p>
              <strong>{senderName(message)}</strong>
              {message.fromName && <span className="muted"> &lt;{message.from}&gt;</span>}
            </p>
            <details>
              <summary>
                to {recipients[0] ?? "no recipients"}
                {recipients.length > 1 && ` and ${recipients.length - 1} more`}
              </summary>
              <dl>
                <Field name="From" value={message.fromName ? `${message.fromName} <${message.from}>` : message.from} />
                {message.envelopeFrom && message.envelopeFrom !== message.from && (
                  <Field name="Sent via" value={message.envelopeFrom} />
                )}
                <Field name="To" value={message.to.join(", ")} />
                <Field name="Cc" value={message.cc.join(", ")} />
                <Field name="Bcc" value={message.bcc.join(", ")} />
                <Field name="Size" value={formatBytes(message.rawSize)} />
              </dl>
            </details>
          </div>
          <time dateTime={message.createdAt}>{formatFullDate(message.createdAt)}</time>
        </div>
        {files.length > 0 && (
          <ul className="attachments" aria-label="Attachments">
            {files.map((file) => (
              <li key={file.id}>
                <a href={attachmentUrl(message.id, file.id)} title={file.contentType} download={file.filename}>
                  <Icon name="clip" />
                  <span>{file.filename}</span>
                  <span className="muted">{formatBytes(file.size)}</span>
                </a>
              </li>
            ))}
          </ul>
        )}
        <div className="view-bar">
          <div className="segments" role="group" aria-label="Message format">
            <Segment active={view === "html"} disabled={!message.html} onClick={() => setView("html")}>HTML</Segment>
            <Segment active={view === "text"} disabled={!message.text} onClick={() => setView("text")}>Text</Segment>
            <Segment active={view === "raw"} onClick={() => setView("raw")}>Raw</Segment>
          </div>
          {view === "html" && (
            <div className="segments" role="group" aria-label="Preview width">
              <Segment active={!phoneWidth} onClick={() => setPhoneWidth(false)}>
                <Icon name="desktop" label="Desktop width" />
              </Segment>
              <Segment active={phoneWidth} onClick={() => setPhoneWidth(true)}>
                <Icon name="phone" label="Phone width" />
              </Segment>
            </div>
          )}
          <a className="text-link" href={rawMessageUrl(message.id)} download>
            <Icon name="download" /> Download .eml
          </a>
        </div>
      </header>
      {view === "html" && <EmailFrame message={message} phoneWidth={phoneWidth} />}
      {view === "text" && <pre className="message-text">{message.text}</pre>}
      {view === "raw" && <RawMessage id={message.id} />}
    </>
  );
}

function Field({ name, value }: { name: string; value: string }) {
  return value ? (
    <>
      <dt>{name}</dt>
      <dd>{value}</dd>
    </>
  ) : null;
}

function Segment({
  active,
  disabled,
  onClick,
  children,
}: {
  active: boolean;
  disabled?: boolean;
  onClick: () => void;
  children: React.ReactNode;
}) {
  return (
    <button type="button" aria-pressed={active} disabled={disabled} onClick={onClick}>
      {children}
    </button>
  );
}

function EmailFrame({ message, phoneWidth }: { message: MessageDetail; phoneWidth: boolean }) {
  const content = useMemo(
    () => emailDocument(message.html, message.attachments, ({ id }) => window.location.origin + attachmentUrl(message.id, id)),
    [message],
  );

  const forwardShortcuts = (event: SyntheticEvent<HTMLIFrameElement>) => {
    event.currentTarget.contentDocument?.addEventListener("keydown", (key) => {
      const handled = !window.dispatchEvent(new KeyboardEvent("keydown", key));
      if (handled) {
        key.preventDefault();
      }
    });
  };

  return (
    <div className="email-frame" data-phone={phoneWidth || undefined}>
      <iframe
        title="Email content"
        sandbox="allow-same-origin allow-popups allow-popups-to-escape-sandbox"
        srcDoc={content}
        onLoad={forwardShortcuts}
      />
    </div>
  );
}

function RawMessage({ id }: { id: string }) {
  const [content, setContent] = useState("Loading…");

  useEffect(() => {
    const controller = new AbortController();
    getRawMessage(id, controller.signal).then(setContent, (failure) => {
      if (!controller.signal.aborted) {
        setContent(errorMessage(failure));
      }
    });
    return () => controller.abort();
  }, [id]);

  return <pre className="message-text raw">{content}</pre>;
}
