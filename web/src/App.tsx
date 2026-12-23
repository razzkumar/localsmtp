import { useEffect, useState } from "react";
import { getMe } from "./api";
import { Mail } from "./Mail";
import { MailboxForm } from "./MailboxForm";
import type { User } from "./types";
import { Logo } from "./ui";

export default function App() {
  const [user, setUser] = useState<User | null | undefined>(undefined);

  useEffect(() => {
    getMe().then(setUser, () => setUser(null));
  }, []);

  if (user === undefined) {
    return <div className="boot" aria-busy="true" />;
  }
  if (user === null) {
    return (
      <main className="login">
        <div className="login-card">
          <Logo />
          <h1>Open a mailbox</h1>
          <p>Enter any address to see the mail your app sends to it. There is no password and no sign-up.</p>
          <MailboxForm submitLabel="Open mailbox" onDone={setUser} />
        </div>
      </main>
    );
  }
  return <Mail user={user} onUserChange={setUser} />;
}
