import {
  useCallback,
  useEffect,
  useEffectEvent,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import { ApiError, getAccounts, listMessages, logout, updateMessages } from "./api";
import { Compose } from "./Compose";
import { buildRoute, emptyDraft, parseRoute } from "./lib";
import { MailboxForm } from "./MailboxForm";
import { MessageList } from "./MessageList";
import { Reader } from "./Reader";
import { Sidebar } from "./Sidebar";
import { applyTheme, savedTheme, type Theme } from "./theme";
import type { AccountSummary, Draft, MessageAction, MessagePage, User } from "./types";
import { errorMessage, Icon, Logo, Modal } from "./ui";

const pageSize = 50;
const searchDelay = 250;
const refreshInterval = 400;
const toastDuration = 5000;

const shortcuts = [
  ["j / k", "Next / previous message"],
  ["Enter", "Open message"],
  ["u", "Back to list"],
  ["x", "Select message"],
  ["#", "Delete"],
  ["r / f", "Reply / forward"],
  ["c", "Compose"],
  ["/", "Search"],
  ["?", "Show shortcuts"],
];

function subscribeToHash(onChange: () => void) {
  window.addEventListener("hashchange", onChange);
  return () => window.removeEventListener("hashchange", onChange);
}

function navigate(hash: string) {
  window.location.hash = hash;
}

function rowLinks(): HTMLAnchorElement[] {
  return [...document.querySelectorAll<HTMLAnchorElement>(".row-link")];
}

export function Mail({ user, onUserChange }: { user: User; onUserChange: (user: User | null) => void }) {
  const hash = useSyncExternalStore(subscribeToHash, () => window.location.hash);
  const { email, box, id } = useMemo(() => parseRoute(hash, user.emails), [hash, user.emails]);

  const [accounts, setAccounts] = useState<AccountSummary[]>([]);
  const [list, setList] = useState<MessagePage | null>(null);
  const [listError, setListError] = useState<string | null>(null);
  const [query, setQuery] = useState("");
  const [search, setSearch] = useState("");
  const [page, setPage] = useState(1);
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
  const [revision, setRevision] = useState(0);
  const [compose, setCompose] = useState<{ from: string; draft: Draft } | null>(null);
  const [dialog, setDialog] = useState<"mailbox" | "shortcuts" | null>(null);
  const [pendingDelete, setPendingDelete] = useState<string[] | null>(null);
  const [toast, setToast] = useState<string | null>(null);
  const cursor = useRef(0);
  const lastOpened = useRef<string | null>(null);

  const view = `${email}/${box}`;
  const [currentView, setCurrentView] = useState(view);
  if (view !== currentView) {
    setCurrentView(view);
    setList(null);
    setQuery("");
    setSearch("");
    setPage(1);
    setSelected(new Set());
  }

  const refresh = useCallback(() => setRevision((current) => current + 1), []);

  const signOutWhenExpired = useCallback(
    (failure: unknown) => {
      if (failure instanceof ApiError && failure.status === 401) {
        onUserChange(null);
      }
    },
    [onUserChange],
  );

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setSearch(query.trim());
      setPage(1);
    }, searchDelay);
    return () => window.clearTimeout(timer);
  }, [query]);

  useEffect(() => {
    const controller = new AbortController();
    listMessages({ email, box, search, page, limit: pageSize }, controller.signal).then(
      (loaded) => {
        setListError(null);
        if (loaded.messages.length === 0 && page > 1) {
          setPage(page - 1);
          return;
        }
        setList(loaded);
        setSelected((current) => new Set(loaded.messages.map((message) => message.id).filter((id) => current.has(id))));
      },
      (failure) => {
        if (!controller.signal.aborted) {
          signOutWhenExpired(failure);
          setListError(errorMessage(failure));
        }
      },
    );
    return () => controller.abort();
  }, [email, box, search, page, revision, signOutWhenExpired]);

  useEffect(() => {
    const controller = new AbortController();
    getAccounts(controller.signal).then(setAccounts, signOutWhenExpired);
    return () => controller.abort();
  }, [user, revision, signOutWhenExpired]);

  useEffect(() => {
    const source = new EventSource("/api/stream");
    let connectedBefore = false;
    let timer: number | undefined;
    const scheduleRefresh = () => {
      timer ??= window.setTimeout(() => {
        timer = undefined;
        refresh();
      }, refreshInterval);
    };
    source.addEventListener("message", scheduleRefresh);
    source.addEventListener("ready", () => {
      if (connectedBefore) {
        scheduleRefresh();
      }
      connectedBefore = true;
    });
    source.addEventListener("error", () => {
      if (source.readyState === EventSource.CLOSED) {
        scheduleRefresh();
      }
    });
    return () => {
      window.clearTimeout(timer);
      source.close();
    };
  }, [refresh]);

  const unread = accounts.find((account) => account.email === email)?.unread ?? 0;
  useEffect(() => {
    document.title = `${unread > 0 ? `(${unread}) ` : ""}${email} – LocalSMTP`;
    return () => {
      document.title = "LocalSMTP";
    };
  }, [email, unread]);

  useEffect(() => {
    if (!toast) {
      return;
    }
    const timer = window.setTimeout(() => setToast(null), toastDuration);
    return () => window.clearTimeout(timer);
  }, [toast]);

  const listReady = list !== null;
  useEffect(() => {
    if (id) {
      lastOpened.current = id;
    } else if (listReady && lastOpened.current) {
      document.querySelector<HTMLElement>(`[data-id="${CSS.escape(lastOpened.current)}"] .row-link`)?.focus();
      lastOpened.current = null;
    }
  }, [id, listReady]);

  const openCompose = (next: Draft) => {
    if (compose) {
      document.getElementById("compose-to")?.focus();
      return;
    }
    setCompose({ from: email, draft: next });
  };

  const backToList = () => navigate(buildRoute(email, box));

  const runAction = async (action: MessageAction, ids: string[]) => {
    try {
      await updateMessages(email, box, action, ids);
    } catch (failure) {
      signOutWhenExpired(failure);
      setToast(errorMessage(failure));
      return;
    }
    if (id && action !== "read") {
      backToList();
    }
    if (action === "delete") {
      const count = ids.length === 1 ? "Message" : `${ids.length} messages`;
      setToast(box === "all" ? `${count} deleted for everyone.` : `${count} removed from this mailbox. Still in All mail.`);
    }
    setSelected(new Set());
    refresh();
  };

  const act = (action: MessageAction, ids: string[]) => {
    if (ids.length === 0) {
      return;
    }
    if (action === "delete" && box === "all") {
      setPendingDelete(ids);
      return;
    }
    void runAction(action, ids);
  };

  const messages = list?.messages ?? [];
  const openIndex = messages.findIndex((message) => message.id === id);
  const neighbourHref = (offset: number) => {
    const neighbour = openIndex >= 0 ? messages[openIndex + offset] : undefined;
    return neighbour ? buildRoute(email, box, neighbour.id) : null;
  };

  const focusRow = (offset: number) => {
    const links = rowLinks();
    const focused = links.indexOf(document.activeElement as HTMLAnchorElement);
    const target = focused >= 0 ? focused + offset : cursor.current;
    cursor.current = Math.max(0, Math.min(links.length - 1, target));
    links[cursor.current]?.focus();
  };

  const handleShortcut = useEffectEvent((event: KeyboardEvent) => {
    const target = event.target instanceof Element ? event.target : null;
    if (
      event.metaKey || event.ctrlKey || event.altKey || document.querySelector("dialog[open]") ||
      target?.closest("input:not([type=checkbox]), textarea, select")
    ) {
      return;
    }
    const focusedId = target?.closest<HTMLElement>("[data-id]")?.dataset.id;
    const move = (offset: number) => {
      const href = neighbourHref(offset);
      if (!id) {
        focusRow(offset);
      } else if (href) {
        navigate(href);
      }
    };
    const commands: Record<string, () => void> = {
      j: () => move(1),
      k: () => move(-1),
      u: () => id && backToList(),
      c: () => openCompose(emptyDraft),
      "/": () => document.getElementById("search")?.focus(),
      "?": () => setDialog("shortcuts"),
      x: () => focusedId && document.querySelector<HTMLElement>(`[data-id="${CSS.escape(focusedId)}"] > input`)?.click(),
      "#": () => act("delete", id ? [id] : selected.size > 0 ? [...selected] : focusedId ? [focusedId] : []),
      r: () => document.querySelector<HTMLElement>('[data-shortcut="r"]')?.click(),
      f: () => document.querySelector<HTMLElement>('[data-shortcut="f"]')?.click(),
    };
    const command = commands[event.key];
    if (command) {
      event.preventDefault();
      command();
    }
  });

  useEffect(() => {
    const listener = (event: KeyboardEvent) => handleShortcut(event);
    window.addEventListener("keydown", listener);
    return () => window.removeEventListener("keydown", listener);
  }, []);

  const signOut = async () => {
    try {
      await logout();
      onUserChange(null);
    } catch (failure) {
      setToast(errorMessage(failure));
    }
  };

  const knownAccounts = accounts.length > 0 ? accounts : user.emails.map((address) => ({ email: address, unread: 0 }));

  return (
    <div className="app">
      <header className="topbar">
        <button type="button" className="icon-button menu-button" popoverTarget="sidebar" aria-label="Menu">
          <Icon name="menu" />
        </button>
        <Logo />
        <div className="search" role="search">
          <Icon name="search" />
          <input
            id="search"
            type="search"
            aria-label="Search mail"
            placeholder="Search mail"
            value={query}
            onChange={(event) => {
              setQuery(event.target.value);
              if (id) {
                lastOpened.current = null;
                backToList();
              }
            }}
            onKeyDown={(event) => event.key === "Escape" && event.currentTarget.blur()}
          />
        </div>
        <button type="button" className="avatar account-button" popoverTarget="account" aria-label={`Account: ${email}`} title={email}>
          {email.charAt(0)}
        </button>
        <AccountMenu email={email} onShortcuts={() => setDialog("shortcuts")} onSignOut={signOut} />
      </header>

      <Sidebar
        route={{ email, box, id }}
        accounts={knownAccounts}
        onCompose={() => openCompose(emptyDraft)}
        onAddMailbox={() => setDialog("mailbox")}
      />

      <main className="content">
        {id && (
          <Reader
            key={`${view}/${id}`}
            id={id}
            email={email}
            box={box}
            newerHref={neighbourHref(-1)}
            olderHref={neighbourHref(1)}
            onBack={backToList}
            onDelete={() => act("delete", [id])}
            onUnread={() => act("unread", [id])}
            onCompose={openCompose}
            onOpened={refresh}
          />
        )}
        <section className="list" hidden={Boolean(id)} aria-label="Message list" aria-busy={!list}>
          {listError && (
            <p className="banner error" role="alert">
              Can't load mail: {listError}
              <button type="button" className="button" onClick={refresh}>Try again</button>
            </p>
          )}
          {list && (
            <MessageList
              email={email}
              box={box}
              search={search}
              list={list}
              selected={selected}
              onSelect={setSelected}
              onAct={act}
              onPage={setPage}
              onRefresh={refresh}
              onCompose={() => openCompose({ ...emptyDraft, to: email })}
            />
          )}
        </section>
      </main>

      {!compose && !id && (
        <button type="button" className="button primary compose-fab" aria-label="Compose" onClick={() => openCompose(emptyDraft)}>
          <Icon name="compose" />
        </button>
      )}
      {compose && (
        <Compose
          from={compose.from}
          initial={compose.draft}
          onClose={() => setCompose(null)}
          onSent={() => {
            setCompose((current) => (current === compose ? null : current));
            setToast("Message sent.");
          }}
        />
      )}

      <p className="toast" role="status" data-visible={toast ? true : undefined}>{toast}</p>

      {dialog === "mailbox" && (
        <Modal title="Add a mailbox" onClose={() => setDialog(null)}>
          <MailboxForm
            submitLabel="Add mailbox"
            onCancel={() => setDialog(null)}
            onDone={(next) => {
              setDialog(null);
              onUserChange(next);
              navigate(buildRoute(next.email, "inbox"));
            }}
          />
        </Modal>
      )}
      {dialog === "shortcuts" && (
        <Modal title="Keyboard shortcuts" onClose={() => setDialog(null)}>
          <dl className="shortcuts">
            {shortcuts.map(([keys, meaning]) => (
              <div key={keys}>
                <dt><kbd>{keys}</kbd></dt>
                <dd>{meaning}</dd>
              </div>
            ))}
          </dl>
          <form method="dialog" className="form-actions">
            <button className="button">Close</button>
          </form>
        </Modal>
      )}
      {pendingDelete && (
        <Modal title="Delete for everyone?" onClose={() => setPendingDelete(null)}>
          <p>
            {pendingDelete.length === 1 ? "This message" : `These ${pendingDelete.length} messages`} will be removed from
            every mailbox. You can't undo this.
          </p>
          <div className="form-actions">
            <button type="button" className="button" onClick={() => setPendingDelete(null)}>Cancel</button>
            <button
              type="button"
              className="button primary"
              onClick={() => {
                setPendingDelete(null);
                void runAction("delete", pendingDelete);
              }}
            >
              Delete
            </button>
          </div>
        </Modal>
      )}
    </div>
  );
}

function AccountMenu({ email, onShortcuts, onSignOut }: { email: string; onShortcuts: () => void; onSignOut: () => void }) {
  const [theme, setTheme] = useState(savedTheme);
  const close = () => document.getElementById("account")?.hidePopover();

  return (
    <div id="account" className="account-menu" popover="auto">
      <p className="account-email">{email}</p>
      <label>
        Theme
        <select
          value={theme}
          onChange={(event) => {
            const next = event.target.value as Theme;
            setTheme(next);
            applyTheme(next);
          }}
        >
          <option value="system">Match system</option>
          <option value="light">Light</option>
          <option value="dark">Dark</option>
        </select>
      </label>
      <button type="button" onClick={() => { close(); onShortcuts(); }}>Keyboard shortcuts</button>
      <button type="button" onClick={onSignOut}>Sign out of all mailboxes</button>
    </div>
  );
}
