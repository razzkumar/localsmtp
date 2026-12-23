import { useState, type FormEvent } from "react";
import { login } from "./api";
import type { User } from "./types";
import { errorMessage } from "./ui";

export function MailboxForm({
  submitLabel,
  onDone,
  onCancel,
}: {
  submitLabel: string;
  onDone: (user: User) => void;
  onCancel?: () => void;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const email = String(new FormData(event.currentTarget).get("email"));
    setBusy(true);
    setError(null);
    try {
      onDone(await login(email));
    } catch (failure) {
      setError(errorMessage(failure));
      setBusy(false);
    }
  };

  return (
    <form className="mailbox-form" onSubmit={handleSubmit}>
      <label>
        Email address
        <input name="email" type="email" placeholder="dev@example.com" autoComplete="email" autoFocus required />
      </label>
      {error && <p className="error" role="alert">{error}</p>}
      <div className="form-actions">
        {onCancel && <button type="button" className="button" onClick={onCancel}>Cancel</button>}
        <button type="submit" className="button primary" disabled={busy}>{submitLabel}</button>
      </div>
    </form>
  );
}
