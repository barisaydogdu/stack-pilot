import { useState } from "react";
import { useLocation } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import * as Menu from "@radix-ui/react-dropdown-menu";
import {
  Check,
  Copy,
  Download,
  Ellipsis,
  Eye,
  FileInput,
  Pencil,
  Play,
  Plus,
  Star,
  Trash2,
} from "lucide-react";
import { Button } from "../../components/ui/button";
import type { Workspace } from "../../types/workspace";
import { ExportDialog } from "../portable/ExportDialog";
import { ImportProfile } from "../portable/ImportProfile";
import { Modal } from "../services/common";
import { services } from "../services/model";
import { useActions, WorkspaceIcon } from "../workspaces/actions";
import { WorkspacePage } from "../workspaces/WorkspacePage";
import {
  profiles,
  useProfileRefresh,
  useProfiles,
  type Action,
  type Summary,
} from "./api";
import { Editor } from "./Editor";
import { modes, useRemote } from "../remote/api";
import { Transition } from "./Transition";
import "../services/services.css";
import "./profiles.css";

type Dialog =
  | { kind: "edit" | "export" | "remove"; item: Summary }
  | { kind: "create" | "import" }
  | { kind: "run"; id: string; action: Action };
const plural = (n: number, one: string, many = one + "s") =>
  n + " " + (n === 1 ? one : many);

function Profiles({ item }: { item: Workspace }) {
  const id = item.id;
  const { data, error } = useProfiles(id);
  const { data: items = [] } = useQuery({
    queryKey: ["services", id],
    queryFn: ({ signal }) => services.list(id, signal),
  });
  const { data: remotes } = useRemote(id);
  const environment = (p: Summary) =>
    remotes?.environments.find((e) => e.id === p.remote_environment_id)?.name;
  const refresh = useProfileRefresh(id);
  const { notify } = useActions();
  const requested = (useLocation().state as { edit?: string } | null)?.edit;
  const [opened, setOpened] = useState(false);
  const [dialog, show] = useState<Dialog>();
  // Another page can ask for one profile to be opened in the editor.
  const wanted = data?.profiles.find((p) => p.id === requested);
  if (wanted && !opened) {
    setOpened(true);
    show({ kind: "edit", item: wanted });
  }
  if (error)
    return (
      <p className="red" role="alert">
        {error.message}
      </p>
    );
  if (!data) return <p role="status">Loading profiles…</p>;
  const attempt = (work: Promise<unknown>, message: string) =>
    work.then(
      () => {
        notify(message);
        void refresh();
      },
      (e) => notify(e.message),
    );
  const close = () => show(undefined);
  const run = (p: Summary, action: Action) =>
    show({ kind: "run", id: p.id, action });
  return (
    <section className="service-panel">
      <div className="sp-row service-title">
        <h2>
          Profiles <span>{data.profiles.length}</span>
        </h2>
        <div className="sp-row ml-auto">
          <Button
            size="sm"
            variant="outline"
            onClick={() => show({ kind: "import" })}
          >
            <FileInput />
            Import profile
          </Button>
          <Button
            size="sm"
            disabled={!items.length}
            onClick={() => show({ kind: "create" })}
          >
            <Plus />
            New profile
          </Button>
        </div>
      </div>
      {!data.profiles.length ? (
        <section className="empty services">
          <h2>No profiles yet</h2>
          <p>
            {items.length
              ? "A profile picks the services to start and the values they use for one kind of work."
              : "Add services to this workspace first."}
          </p>
        </section>
      ) : (
        <div className="profile-list">
          {data.profiles.map((p) => {
            const applied = data.applied_profile_id === p.id;
            const selected = data.selected_profile_id === p.id;
            return (
              <article key={p.id} aria-label={p.name}>
                <WorkspaceIcon item={p} />
                <div className="min-w-0 grow">
                  <div className="sp-row">
                    <strong className="truncate" title={p.name}>
                      {p.name}
                    </strong>
                    {p.is_default && <small className="tag">Default</small>}
                    {selected && <small className="tag">Selected</small>}
                    {applied && (
                      <small className={"tag " + data.applied_state}>
                        {data.applied_state === "partial"
                          ? "Partly applied"
                          : data.applied_state === "applying"
                            ? "Applying"
                            : "Applied"}
                      </small>
                    )}
                  </div>
                  {p.description && <p className="truncate">{p.description}</p>}
                  <small>
                    {environment(p) && environment(p) + " · "}
                    {plural(p.root_count, "root")} ·{" "}
                    {plural(p.dependency_count, "dependency", "dependencies")} ·{" "}
                    {plural(p.override_count, "environment override")}
                  </small>
                  {p.problems.map((w) => (
                    <small className="block problem" key={w}>
                      {w}
                    </small>
                  ))}
                </div>
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => run(p, "apply")}
                >
                  <Eye />
                  Preview
                </Button>
                {(applied || !data.applied_profile_id) && (
                  <Button
                    size="icon"
                    variant="ghost"
                    title="Start profile"
                    aria-label={"Start " + p.name}
                    onClick={() => run(p, "start")}
                  >
                    <Play />
                  </Button>
                )}
                <Button
                  size="icon"
                  variant="ghost"
                  title="Edit profile"
                  aria-label={"Edit " + p.name}
                  onClick={() => show({ kind: "edit", item: p })}
                >
                  <Pencil />
                </Button>
                <Menu.Root>
                  <Menu.Trigger asChild>
                    <Button
                      size="icon"
                      variant="ghost"
                      aria-label={"Actions for " + p.name}
                    >
                      <Ellipsis />
                    </Button>
                  </Menu.Trigger>
                  <Menu.Portal>
                    <Menu.Content className="menu" align="end">
                      {!selected && (
                        <Menu.Item
                          onSelect={() =>
                            attempt(
                              profiles.select(id, p.id),
                              "Profile selected",
                            )
                          }
                        >
                          <Check />
                          Select
                        </Menu.Item>
                      )}
                      {!p.is_default && (
                        <Menu.Item
                          onSelect={() =>
                            attempt(
                              profiles.update(p.id, { is_default: true }),
                              "Default profile changed",
                            )
                          }
                        >
                          <Star />
                          Set as default
                        </Menu.Item>
                      )}
                      <Menu.Item
                        onSelect={() =>
                          attempt(
                            profiles.duplicate(p.id),
                            "Profile duplicated",
                          )
                        }
                      >
                        <Copy />
                        Duplicate
                      </Menu.Item>
                      <Menu.Item
                        onSelect={() => show({ kind: "export", item: p })}
                      >
                        <Download />
                        Export
                      </Menu.Item>
                      <Menu.Separator />
                      <Menu.Item
                        className="red"
                        onSelect={() => show({ kind: "remove", item: p })}
                      >
                        <Trash2 />
                        Delete
                      </Menu.Item>
                    </Menu.Content>
                  </Menu.Portal>
                </Menu.Root>
              </article>
            );
          })}
        </div>
      )}
      {data.profiles.length > 0 && items.length > 0 && (
        <details>
          <summary>Compare service modes</summary>
          <div className="service-table">
            <table aria-label="Service modes by profile">
              <thead>
                <tr>
                  <th>Service</th>
                  <th>Saved</th>
                  {data.profiles.map((p) => (
                    <th key={p.id}>{p.name}</th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {items.map((s) => (
                  <tr key={s.id}>
                    <td>{s.name}</td>
                    <td>{modes[s.execution_mode]}</td>
                    {data.profiles.map((p) => {
                      const o = p.services.find((x) => x.service_id === s.id);
                      return (
                        <td key={p.id}>
                          {o?.participation === "excluded"
                            ? "Excluded"
                            : modes[o?.execution_mode || s.execution_mode]}
                        </td>
                      );
                    })}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </details>
      )}
      {(dialog?.kind === "create" || dialog?.kind === "edit") && (
        <Editor
          workspace={id}
          items={items}
          profile={dialog.kind === "edit" ? dialog.item : undefined}
          close={close}
          saved={(p, preview) => {
            notify("Profile saved");
            void refresh();
            show(
              preview ? { kind: "run", id: p.id, action: "apply" } : undefined,
            );
          }}
        />
      )}
      {dialog?.kind === "run" && (
        <Transition
          workspace={id}
          id={dialog.id}
          action={dialog.action}
          edit={() => {
            const target = data.profiles.find((p) => p.id === dialog.id);
            show(target && { kind: "edit", item: target });
          }}
          close={close}
        />
      )}
      {dialog?.kind === "export" && (
        <ExportDialog
          path={"profiles/" + dialog.item.id + "/export"}
          close={close}
        />
      )}
      {dialog?.kind === "import" && (
        <ImportProfile
          workspace={id}
          done={() => {
            notify("Profile imported");
            void refresh();
            close();
          }}
          close={close}
        />
      )}
      {dialog?.kind === "remove" && (
        <Modal
          title={"Delete “" + dialog.item.name + "”?"}
          kind="confirm-service"
          close={close}
        >
          <div className="sp-body">
            <p>
              Services and running processes stay as they are. Only this profile
              and its overrides are deleted.
            </p>
          </div>
          <footer>
            <Button variant="outline" onClick={close}>
              Cancel
            </Button>
            <Button
              variant="destructive"
              onClick={() => {
                void attempt(
                  profiles.remove(dialog.item.id),
                  "Profile deleted",
                );
                close();
              }}
            >
              Delete Profile
            </Button>
          </footer>
        </Modal>
      )}
    </section>
  );
}
export default function ProfilesPage({ id }: { id: string }) {
  return (
    <WorkspacePage id={id} active="profiles">
      {(item) => <Profiles item={item} />}
    </WorkspacePage>
  );
}
