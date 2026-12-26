import { useState, type ReactNode } from "react";
import * as Menu from "@radix-ui/react-dropdown-menu";
import { ArrowDown, ArrowUp, Check, Columns3 } from "lucide-react";
import { Button } from "./button";

// A setting that survives a reload. Unknown entries come from other versions.
export function useStoredList<T extends string>(
  key: string,
  allowed: readonly T[],
  initial: T[],
) {
  const [list, set] = useState<T[]>(() => {
    try {
      const saved = JSON.parse(localStorage.getItem("stackpilot." + key) ?? "");
      if (Array.isArray(saved)) return allowed.filter((k) => saved.includes(k));
    } catch {
      // Nothing stored yet.
    }
    return initial;
  });
  return [
    list,
    (next: T[]) => {
      set(next);
      localStorage.setItem("stackpilot." + key, JSON.stringify(next));
    },
  ] as const;
}

type Value = string | number | null | undefined;

// Rows without a value stay at the end in both directions.
export function useSort<T, K extends string>(
  value: (row: T, key: K) => Value,
  initial: K,
  descending = false,
) {
  const [key, choose] = useState(initial);
  const [desc, reverse] = useState(descending);
  return {
    key,
    desc,
    toggle(next: K) {
      reverse(next === key ? !desc : false);
      choose(next);
    },
    apply(rows: T[]) {
      return [...rows].sort((a, b) => {
        const x = value(a, key),
          y = value(b, key);
        if (x == null || y == null) return x == null ? (y == null ? 0 : 1) : -1;
        const order =
          typeof x === "number" && typeof y === "number"
            ? x - y
            : String(x).localeCompare(String(y), undefined, { numeric: true });
        return desc ? -order : order;
      });
    },
  };
}

export function SortHead<K extends string>({
  id,
  sort,
  numeric,
  children,
}: {
  id: K;
  sort: { key: K; desc: boolean; toggle: (key: K) => void };
  numeric?: boolean;
  children: ReactNode;
}) {
  const active = sort.key === id;
  return (
    <th
      className={numeric ? "num" : ""}
      aria-sort={active ? (sort.desc ? "descending" : "ascending") : undefined}
    >
      <button className="sp-row" onClick={() => sort.toggle(id)}>
        {children}
        {active && (sort.desc ? <ArrowDown /> : <ArrowUp />)}
      </button>
    </th>
  );
}

export function ColumnMenu<K extends string>({
  names,
  hidden,
  hide,
}: {
  names: [K, string][];
  hidden: K[];
  hide: (next: K[]) => void;
}) {
  return (
    <Menu.Root>
      <Menu.Trigger asChild>
        <Button
          variant="outline"
          size="icon"
          aria-label="Columns"
          title="Columns"
        >
          <Columns3 />
        </Button>
      </Menu.Trigger>
      <Menu.Portal>
        <Menu.Content className="menu" align="end">
          {names.map(([k, name]) => (
            <Menu.CheckboxItem
              key={k}
              checked={!hidden.includes(k)}
              onSelect={(e) => e.preventDefault()}
              onCheckedChange={(on) =>
                hide(on ? hidden.filter((v) => v !== k) : [...hidden, k])
              }
            >
              {name}
              <Menu.ItemIndicator className="ml-auto">
                <Check />
              </Menu.ItemIndicator>
            </Menu.CheckboxItem>
          ))}
        </Menu.Content>
      </Menu.Portal>
    </Menu.Root>
  );
}
