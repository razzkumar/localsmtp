import { useRef, useState, type FormEvent, type KeyboardEvent } from "react";
import { sendMessage } from "./api";
import type { Draft } from "./types";
import { errorMessage, IconButton } from "./ui";

function placeCaretAtStart(textarea: HTMLTextAreaElement | null) {
  if (textarea && document.activeElement === textarea) {
    textarea.setSelectionRange(0, 0);
  }
}

export function Compose({
  from,
  initial,
  onClose,
  onSent,
}: {
  from: string;
  initial: Draft;
  onClose: () => void;
  onSent: () => void;
}) {
  const [draft, setDraft] = useState(initial);
  const [format, setFormat] = useState<"text" | "html">("text");
  const [sending, setSending] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const inFlight = useRef(false);

  const update = (field: "to" | "subject" | "text" | "html") => (event: { target: { value: string } }) =>
    setDraft((current) => ({ ...current, [field]: event.target.value }));

  const handleSubmit = async (event: FormEvent) => {
    event.preventDefault();
    if (inFlight.current) {
      return;
    }
    if (!draft.text.trim() && !draft.html.trim()) {
      setError("Write a text or HTML body first.");
      return;
    }
    inFlight.current = true;
    setSending(true);
    setError(null);
    try {
      await sendMessage(from, draft);
      onSent();
    } catch (failure) {
      setError(errorMessage(failure));
      setSending(false);
      inFlight.current = false;
    }
  };

  const sendOnShortcut = (event: KeyboardEvent<HTMLFormElement>) => {
    if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) {
      event.preventDefault();
      event.currentTarget.requestSubmit();
    }
  };

  return (
    <section className="compose" role="dialog" aria-label="New message">
      <header>
        <h2>New message</h2>
        <IconButton icon="close" label="Discard and close" onClick={onClose} />
      </header>
      <form onSubmit={handleSubmit} onKeyDown={sendOnShortcut}>
        <p className="compose-from">
          <span className="muted">From</span> {from}
        </p>
        <label>
          <span className="muted">To</span>
          <input
            id="compose-to"
            value={draft.to}
            onChange={update("to")}
            placeholder="one@example.com, two@example.com"
            autoFocus={!initial.to}
            required
          />
        </label>
        <label>
          <span className="muted">Subject</span>
          <input value={draft.subject} onChange={update("subject")} />
        </label>
        <textarea
          key={format}
          aria-label={format === "text" ? "Plain text body" : "HTML body"}
          className={format === "html" ? "code" : undefined}
          value={draft[format]}
          onChange={update(format)}
          placeholder={format === "text" ? "Write a message" : "<h1>Hello</h1>"}
          autoFocus={Boolean(initial.to)}
          ref={placeCaretAtStart}
        />
        {draft.original && (
          <p className="compose-original muted">
            The original message is added below your note
            {draft.original.hasAttachments && ", without its attachments and embedded images"}.
          </p>
        )}
        {error && <p className="error" role="alert">{error}</p>}
        <footer>
          <button type="submit" className="button primary" disabled={sending}>
            {sending ? "Sending…" : "Send"}
          </button>
          {!draft.original && (
            <div className="segments" role="group" aria-label="Body format">
              <button type="button" aria-pressed={format === "text"} onClick={() => setFormat("text")}>Text</button>
              <button type="button" aria-pressed={format === "html"} onClick={() => setFormat("html")}>HTML</button>
            </div>
          )}
          <span className="muted">Stays inside LocalSMTP</span>
        </footer>
      </form>
    </section>
  );
}
