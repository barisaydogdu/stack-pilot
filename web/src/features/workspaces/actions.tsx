import { createContext, useContext } from "react";
import * as Menu from "@radix-ui/react-dropdown-menu";
import {
  Box,
  Layers,
  CodeXml,
  Globe,
  Database,
  Terminal,
  Rocket,
  Folder,
  Ellipsis,
  ArrowUpRight,
  Pencil,
  Copy,
  Pin,
  PinOff,
  Trash2,
} from "lucide-react";
import { Link } from "react-router-dom";
import type { Workspace, Fields } from "../../types/workspace";
import { Button } from "../../components/ui/button";
import { useWorkspaceMutation } from "./queries";
import { api } from "../../services/api";

export const icons = {
  layers: Layers,
  code: CodeXml,
  box: Box,
  globe: Globe,
  database: Database,
  terminal: Terminal,
  rocket: Rocket,
  folder: Folder,
};
export type DialogState =
  { kind: "create" } | { kind: "edit" | "delete"; workspace: Workspace };
export const ActionsContext = createContext<{
  show: (state: DialogState) => void;
  notify: (message: string) => void;
} | null>(null);
export function useActions() {
  const actions = useContext(ActionsContext);
  if (!actions) throw new Error("Missing workspace actions");
  return actions;
}
export function WorkspaceIcon({
  item,
  small = false,
}: {
  item: Pick<Fields, "color" | "icon">;
  small?: boolean;
}) {
  const Icon = icons[item.icon as keyof typeof icons] || Layers;
  return (
    <span
      className={small ? "small-icon" : "workspace-icon"}
      style={{ color: item.color }}
    >
      <Icon size={small ? 16 : 22} />
    </span>
  );
}

export function WorkspaceActions({
  item,
  detail = false,
}: {
  item: Workspace;
  detail?: boolean;
}) {
  const { show, notify } = useActions();
  const mutation = useWorkspaceMutation((action: "pin" | "copy") =>
    action === "pin"
      ? api.update(item.id, { is_pinned: !item.is_pinned })
      : api.duplicate(item.id),
  );
  function run(action: "pin" | "copy") {
    mutation.mutate(action, {
      onSuccess: () =>
        notify(
          action === "copy"
            ? "Workspace duplicated"
            : item.is_pinned
              ? "Workspace unpinned"
              : "Workspace pinned",
        ),
      onError: (e) => notify(e.message),
    });
  }
  return (
    <Menu.Root>
      <Menu.Trigger asChild>
        <Button
          variant="ghost"
          size="icon"
          aria-label={"Actions for " + item.name}
          disabled={mutation.isPending}
        >
          <Ellipsis />
        </Button>
      </Menu.Trigger>
      <Menu.Portal>
        <Menu.Content align="end" className="menu" sideOffset={5}>
          {!detail && (
            <Menu.Item asChild>
              <Link to={"/workspaces/" + item.id}>
                <ArrowUpRight />
                Open
              </Link>
            </Menu.Item>
          )}
          <Menu.Item onSelect={() => show({ kind: "edit", workspace: item })}>
            <Pencil />
            Edit
          </Menu.Item>
          <Menu.Item onSelect={() => run("copy")}>
            <Copy />
            Duplicate
          </Menu.Item>
          <Menu.Item onSelect={() => run("pin")}>
            {item.is_pinned ? <PinOff /> : <Pin />}
            {item.is_pinned ? "Unpin" : "Pin"}
          </Menu.Item>
          <Menu.Separator />
          <Menu.Item
            className="red"
            onSelect={() => show({ kind: "delete", workspace: item })}
          >
            <Trash2 />
            Delete
          </Menu.Item>
        </Menu.Content>
      </Menu.Portal>
    </Menu.Root>
  );
}
