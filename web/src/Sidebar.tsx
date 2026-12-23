import { buildRoute, type Route } from "./lib";
import type { AccountSummary, Box } from "./types";
import { Icon, type IconName } from "./ui";

const folders: { box: Box; label: string; icon: IconName }[] = [
  { box: "inbox", label: "Inbox", icon: "inbox" },
  { box: "sent", label: "Sent", icon: "sent" },
  { box: "all", label: "All mail", icon: "all" },
];

export function Sidebar({
  route,
  accounts,
  onCompose,
  onAddMailbox,
}: {
  route: Route;
  accounts: AccountSummary[];
  onCompose: () => void;
  onAddMailbox: () => void;
}) {
  const unread = accounts.find((account) => account.email === route.email)?.unread ?? 0;
  const close = () => document.getElementById("sidebar")?.hidePopover();

  return (
    <nav id="sidebar" className="sidebar" popover="auto" aria-label="Mail">
      <button type="button" className="button primary compose-button" onClick={() => { close(); onCompose(); }}>
        <Icon name="compose" /> Compose
      </button>
      <ul>
        {folders.map(({ box, label, icon }) => (
          <li key={box}>
            <a
              href={buildRoute(route.email, box)}
              aria-current={route.box === box ? "page" : undefined}
              onClick={close}
            >
              <Icon name={icon} />
              <span className="nav-label">{label}</span>
              {box === "inbox" && unread > 0 && <UnreadCount count={unread} />}
            </a>
          </li>
        ))}
      </ul>
      <h2>Mailboxes</h2>
      <ul>
        {accounts.map((account) => (
          <li key={account.email}>
            <a
              href={buildRoute(account.email, "inbox")}
              aria-current={account.email === route.email ? "true" : undefined}
              title={account.email}
              onClick={close}
            >
              <span className="nav-label">{account.email}</span>
              {account.unread > 0 && <UnreadCount count={account.unread} />}
            </a>
          </li>
        ))}
        <li>
          <button type="button" onClick={() => { close(); onAddMailbox(); }}>
            <Icon name="plus" />
            <span className="nav-label">Add mailbox</span>
          </button>
        </li>
      </ul>
    </nav>
  );
}

function UnreadCount({ count }: { count: number }) {
  return (
    <span className="count">
      {count}
      <span className="sr-only"> unread</span>
    </span>
  );
}
