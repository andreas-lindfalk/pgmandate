import { Search, X } from "lucide-react";
import * as React from "react";
import { cn } from "@/lib/utils";

/** The most matches a picker lists at once. */
const maxShown = 50;

/** One thing a picker offers: what it holds (an id), how it reads, and what tells it apart from a namesake. */
export type PickerOption = { value: string; label: string; detail?: string; group?: string };

/**
 * A field that finds one thing by what it is called and holds its id. Typing
 * shows the matches as a list of buttons under the field; the down arrow
 * moves into the list, the arrows move between its buttons (Tab leaves), Enter picks,
 * Escape closes it and goes back to the field. It is a disclosure of buttons, not a
 * listbox (web/disclosure_test.go). Names are not unique, so each match shows
 * what tells it apart, and a full id pasted in is taken as it is. onQuery
 * lets the caller look further, as for proposals found by their title.
 */
export function Picker({
  id,
  label,
  value,
  valueLabel,
  options,
  onPick,
  onQuery,
  placeholder,
  className,
}: {
  id: string;
  label: string;
  value: string;
  /** How the picked value reads; the value itself when there is none. */
  valueLabel?: string;
  options: PickerOption[];
  onPick: (value: string) => void;
  onQuery?: (text: string) => void;
  placeholder?: string;
  className?: string;
}) {
  const [open, setOpen] = React.useState(false);
  const [text, setText] = React.useState("");
  const root = React.useRef<HTMLDivElement>(null);
  const field = React.useRef<HTMLInputElement>(null);
  const list = React.useRef<HTMLUListElement>(null);
  const query = text.trim().toLowerCase();
  const pasted = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(text.trim());
  const matching = query ? options.filter((o) => `${o.label} ${o.detail ?? ""} ${o.value}`.toLowerCase().includes(query)) : options;
  const shown = matching.slice(0, maxShown);
  const choices: PickerOption[] =
    pasted && !shown.some((o) => o.value === text.trim().toLowerCase()) ? [{ value: text.trim().toLowerCase(), label: "This id", detail: text.trim() }, ...shown] : shown;
  React.useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent) => {
      if (!root.current?.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("mousedown", close);
    return () => document.removeEventListener("mousedown", close);
  }, [open]);
  // Focus follows the field as it turns into the picked value and back,
  // instead of falling to the page with the element that had it.
  const clear = React.useRef<HTMLButtonElement>(null);
  const moveFocus = React.useRef<"clear" | "field" | null>(null);
  React.useEffect(() => {
    if (moveFocus.current === "clear") clear.current?.focus();
    if (moveFocus.current === "field") field.current?.focus();
    moveFocus.current = null;
  }, [value]);
  const focusFirst = React.useRef(false);
  React.useEffect(() => {
    if (open && focusFirst.current) {
      focusFirst.current = false;
      list.current?.querySelector<HTMLButtonElement>("button")?.focus();
    }
  }, [open]);
  const pick = (o: PickerOption) => {
    moveFocus.current = "clear";
    onPick(o.value);
    setText("");
    setOpen(false);
  };
  const buttons = () => Array.from(list.current?.querySelectorAll<HTMLButtonElement>("button") ?? []);
  const move = (from: HTMLElement, by: number) => {
    const all = buttons();
    const at = all.indexOf(from as HTMLButtonElement);
    if (at + by < 0) {
      field.current?.focus();
      return;
    }
    all[Math.min(at + by, all.length - 1)]?.focus();
  };
  const listId = `${id}-matches`;
  if (value && !open) {
    return (
      <div className={cn("flex h-10 items-center gap-2 rounded-[var(--radius-control)] border border-input-border bg-surface pl-3 pr-1 text-sm", className)}>
        <span className="min-w-0 flex-1 truncate" title={value}>
          <span className="sr-only">{label}: </span>
          {valueLabel || value}
        </span>
        <button
          ref={clear}
          type="button"
          className="flex size-8 shrink-0 items-center justify-center rounded-[4px] text-muted hover:bg-sunken hover:text-foreground"
          aria-label={`Clear ${label.toLowerCase()}`}
          onClick={() => {
            moveFocus.current = "field";
            onPick("");
          }}
        >
          <X className="size-4" />
        </button>
      </div>
    );
  }
  return (
    <div
      ref={root}
      className={cn("relative", className)}
      // Tab out of the field or its matches closes the list.
      onBlur={(e) => {
        if (!root.current?.contains(e.relatedTarget as Node | null)) setOpen(false);
      }}
      onKeyDown={(e) => {
        if (e.key === "Escape") {
          setOpen(false);
          field.current?.focus();
        }
      }}
    >
      <Search className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted" aria-hidden />
      <input
        ref={field}
        id={id}
        type="search"
        aria-label={label}
        aria-expanded={open}
        aria-controls={listId}
        autoComplete="off"
        value={text}
        placeholder={placeholder}
        // It opens on typing, a click or the down arrow, never on focus
        // alone: Escape puts focus back here without opening it again.
        onClick={() => setOpen(true)}
        onChange={(e) => {
          setText(e.target.value);
          setOpen(true);
          onQuery?.(e.target.value);
        }}
        onKeyDown={(e) => {
          if (e.key === "ArrowDown") {
            e.preventDefault();
            // Into the first match: now when the list is open, or once it
            // has rendered.
            if (open) buttons()[0]?.focus();
            else {
              focusFirst.current = true;
              setOpen(true);
            }
          } else if (e.key === "Escape") {
            // A search field's own Escape clears it, which would open the
            // list again: closing is all Escape does here.
            e.preventDefault();
            e.stopPropagation();
            setOpen(false);
          } else if (e.key === "Enter" && choices.length > 0 && (pasted || choices.length === 1)) {
            e.preventDefault();
            pick(choices[0]);
          }
        }}
        className="h-10 w-full rounded-[var(--radius-control)] border border-input-border bg-surface pl-9 pr-3 text-sm placeholder:text-muted focus:border-accent"
      />
      {open ? (
        <ul
          ref={list}
          id={listId}
          aria-label={`${label}: matches`}
          className="absolute z-50 mt-1 max-h-80 w-full min-w-64 overflow-y-auto rounded-[var(--radius-control)] border border-border bg-surface p-1 shadow-popover"
        >
          {choices.length === 0 ? (
            <li className="px-3 py-2 text-[13px] text-muted">Nothing by that name. A full id can be pasted in.</li>
          ) : (
            choices.map((o) => (
              <li key={`${o.group ?? ""}-${o.value}`}>
                <button
                  type="button"
                  // The arrows reach the matches; Tab leaves the picker.
                  tabIndex={-1}
                  onClick={() => pick(o)}
                  onKeyDown={(e) => {
                    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
                      e.preventDefault();
                      move(e.currentTarget, e.key === "ArrowDown" ? 1 : -1);
                    }
                  }}
                  className="flex w-full flex-col rounded-[4px] px-3 py-1.5 text-left hover:bg-sunken focus-visible:-outline-offset-2"
                >
                  <span className="flex items-center gap-2 text-[13.5px]">
                    {o.group ? <span className="label-mono text-[10px] text-muted">{o.group}</span> : null}
                    <span className="truncate">{o.label}</span>
                  </span>
                  {o.detail ? <span className="truncate font-mono text-[11.5px] text-muted">{o.detail}</span> : null}
                </button>
              </li>
            ))
          )}
          {matching.length > maxShown ? (
            <li className="px-3 py-2 text-[12px] text-muted">
              The first {maxShown} of {matching.length}: type to narrow.
            </li>
          ) : null}
        </ul>
      ) : null}
    </div>
  );
}
