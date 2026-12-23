import { useEffect, useId, useRef, type ButtonHTMLAttributes, type ReactNode } from "react";

const paths = {
  menu: "M4 7h16M4 12h16M4 17h16",
  search: "M11 18a7 7 0 1 0 0-14 7 7 0 0 0 0 14ZM20 20l-4-4",
  close: "M6 6l12 12M18 6 6 18",
  compose: "M4 20h4L19 9l-4-4L4 16v4ZM13 7l4 4",
  inbox: "M4 13l2.5-8h11L20 13v6H4v-6ZM4 13h5a3 3 0 0 0 6 0h5",
  sent: "M4 12 20 4l-5 16-3.5-6.5L4 12ZM11.5 13.5 20 4",
  all: "M12 3 3 8l9 5 9-5-9-5ZM3 12.5l9 5 9-5M3 17l9 5 9-5",
  plus: "M12 5v14M5 12h14",
  back: "M19 12H5M11 6l-6 6 6 6",
  previous: "M15 6l-6 6 6 6",
  next: "M9 6l6 6-6 6",
  trash: "M5 7h14M10 7V4h4v3M7 7l1 13h8l1-13M10 11v5M14 11v5",
  read: "M4 10l8-6 8 6v9H4v-9ZM4 10l8 5 8-5",
  unread: "M4 6h16v12H4V6ZM4 7l8 6 8-6",
  reply: "M9 7l-5 5 5 5M4 12h9a6 6 0 0 1 6 6v1",
  forward: "M15 7l5 5-5 5M20 12h-9a6 6 0 0 0-6 6v1",
  refresh: "M19 8a8 8 0 1 0 1 6M20 4v5h-5",
  clip: "M19 11l-7.5 7.5a4.5 4.5 0 0 1-6.4-6.4L13 4.3a3 3 0 0 1 4.2 4.2l-7.7 7.7a1.5 1.5 0 0 1-2.1-2.1L14 7.5",
  download: "M12 4v11M7 10.5l5 5 5-5M5 20h14",
  desktop: "M3 5h18v11H3V5ZM9 20h6M12 16v4",
  phone: "M8 3h8v18H8V3ZM11 18h2",
};

export type IconName = keyof typeof paths;

export function Icon({ name, label }: { name: IconName; label?: string }) {
  return (
    <svg className="icon" viewBox="0 0 24 24" role={label ? "img" : undefined} aria-label={label} aria-hidden={!label}>
      <path d={paths[name]} />
    </svg>
  );
}

export function IconButton({
  icon,
  label,
  ...props
}: { icon: IconName; label: string } & ButtonHTMLAttributes<HTMLButtonElement>) {
  return (
    <button type="button" className="icon-button" aria-label={label} title={label} {...props}>
      <Icon name={icon} />
    </button>
  );
}

export function Logo() {
  return (
    <span className="logo">
      <img src="/favicon.svg" alt="" width="28" height="28" />
      LocalSMTP
    </span>
  );
}

export function Modal({ title, onClose, children }: { title: string; onClose: () => void; children: ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null);
  const titleId = useId();

  useEffect(() => {
    ref.current?.showModal();
  }, []);

  return (
    <dialog className="modal" ref={ref} onClose={onClose} aria-labelledby={titleId}>
      <h2 id={titleId}>{title}</h2>
      {children}
    </dialog>
  );
}

export function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : "Something went wrong";
}
