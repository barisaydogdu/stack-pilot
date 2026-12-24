import * as Dialog from "@radix-ui/react-dialog";
import { X, Copy, ArrowUp, ArrowDown, Trash2, Plus } from "lucide-react";
import type { ReactNode } from "react";
import { Button } from "../../components/ui/button";
import { useActions } from "../workspaces/actions";
import { categories, categoryIcons, protocols, type Config } from "./model";

export function Modal({
  title,
  children,
  close,
  kind = "",
  busy = false,
}: {
  title: string;
  children: ReactNode;
  close: () => void;
  kind?: string;
  busy?: boolean;
}) {
  return (
    <Dialog.Root
      open
      onOpenChange={(open) => {
        if (!open && !busy) close();
      }}
    >
      <Dialog.Portal>
        <Dialog.Overlay className="overlay sp-overlay" />
        <Dialog.Content
          className={"sp-modal " + kind}
          aria-describedby={undefined}
        >
          <div className="sp-heading">
            <Dialog.Title>{title}</Dialog.Title>
            <Dialog.Close asChild>
              <Button
                variant="ghost"
                size="icon"
                aria-label="Close"
                disabled={busy}
              >
                <X />
              </Button>
            </Dialog.Close>
          </div>
          {children}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
export function AddressLabel({ protocol }: { protocol: string }) {
  const browser = protocol === "browser";
  const api = protocol === "http" || protocol === "https";
  return (
    <span
      className="address-label"
      data-kind={browser ? "browser" : api ? "api" : "protocol"}
    >
      {browser ? "Browser" : api ? "API" : (protocols[protocol] ?? protocol)}
    </span>
  );
}

export function Badge({ item }: { item: Config }) {
  const Icon = categoryIcons[item.category];
  return (
    <span
      className={"service-icon " + item.category}
      title={categories[item.category]}
    >
      <Icon size={17} />
    </span>
  );
}
export function useCopy() {
  const { notify } = useActions();
  return async (value: string) => {
    try {
      await navigator.clipboard.writeText(value);
      notify("Copied to clipboard");
    } catch {
      notify("Clipboard access denied. Select and copy the value manually.");
    }
  };
}
export function Technical({ value }: { value: string }) {
  const copy = useCopy();
  return (
    <div className="technical">
      <code>{value}</code>
      <Button
        variant="ghost"
        size="icon"
        title="Copy"
        aria-label={"Copy " + value}
        onClick={() => copy(value)}
      >
        <Copy size={14} />
      </Button>
    </div>
  );
}

export function Options({ values }: { values: Record<string, string> }) {
  return Object.entries(values).map(([v, label]) => (
    <option key={v} value={v}>
      {label}
    </option>
  ));
}
export function OrderedValues({
  label,
  values,
  set,
  status,
}: {
  label: string;
  values: string[];
  set: (values: string[]) => void;
  status?: Record<string, boolean>;
}) {
  function move(i: number, d: number) {
    const next = [...values];
    next.splice(i + d, 0, ...next.splice(i, 1));
    set(next);
  }
  return (
    <div className="ordered">
      {values.map((v, i) => (
        <div key={i}>
          <input
            className="mono"
            aria-label={label + " " + (i + 1)}
            value={v}
            onChange={(e) =>
              set(values.map((old, n) => (i === n ? e.target.value : old)))
            }
            placeholder={label === "Argument" ? "Argument" : "config/.env"}
          />
          {status && v && Object.hasOwn(status, v) && (
            <small>{status[v] ? "Exists" : "Missing"}</small>
          )}
          <Button
            variant="ghost"
            size="icon"
            aria-label={"Move " + label + " " + (i + 1) + " up"}
            disabled={!i}
            onClick={() => move(i, -1)}
          >
            <ArrowUp />
          </Button>
          <Button
            variant="ghost"
            size="icon"
            aria-label={"Move " + label + " " + (i + 1) + " down"}
            disabled={i === values.length - 1}
            onClick={() => move(i, 1)}
          >
            <ArrowDown />
          </Button>
          <Button
            variant="ghost"
            size="icon"
            aria-label={"Remove " + label + " " + (i + 1)}
            onClick={() => set(values.filter((_, n) => i !== n))}
          >
            <Trash2 />
          </Button>
        </div>
      ))}
      <Button variant="outline" size="sm" onClick={() => set([...values, ""])}>
        <Plus />
        Add {label}
      </Button>
    </div>
  );
}
