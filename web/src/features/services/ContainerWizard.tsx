import { useState } from "react";
import { ArrowRight, Check, LoaderCircle, TriangleAlert } from "lucide-react";
import { Button } from "../../components/ui/button";
import type { Workspace } from "../../types/workspace";
import { suggest } from "../orchestration/Checks";
import { docker, type Discovered, type Permissions, type Port } from "./docker";
import {
  ContainerTable,
  initialPermissions,
  PermissionFields,
} from "./ContainerFields";
import { Endpoints } from "./Fields";
import { Modal, Options } from "./common";
import {
  categories,
  conflicts,
  defaults,
  endpointProblem,
  mapping,
  services,
  type Endpoint,
  type Service,
} from "./model";

type Draft = {
  id: string;
  container?: Discovered;
  name: string;
  description: string;
  category: string;
  tags: string;
  endpoints: Endpoint[];
  permissions: Permissions;
  // "running", "docker" or the name of an endpoint to check over TCP.
  readiness: string;
};
const steps = ["Select Containers", "Configuration", "Review"];

function draftOf(c: Discovered): Draft {
  return {
    id: c.id,
    container: c,
    name: c.suggestion.name || c.name,
    description: "",
    category: c.suggestion.category,
    tags: "",
    endpoints: (c.suggestion.endpoints ?? []).map((e) => ({ ...e, path: "" })),
    permissions: initialPermissions,
    readiness:
      c.health === "not_configured" || c.health === "unknown"
        ? "running"
        : "docker",
  };
}
function problemOf(d: Draft) {
  if (!d.name.trim() || [...d.name.trim()].length > 80)
    return "Enter a service name of 1–80 characters.";
  const t = d.permissions.stop_timeout_seconds;
  if (!Number.isInteger(t) || t < 0 || t > 120)
    return "Use a stop timeout of 0–120 seconds.";
  return endpointProblem(d.endpoints);
}
const tagsOf = (d: Draft) =>
  d.tags
    .split(",")
    .map((v) => v.trim())
    .filter(Boolean);

function Form({
  draft: d,
  set,
  ports,
}: {
  draft: Draft;
  ports?: Port[];
  set: (change: Partial<Draft>) => void;
}) {
  const probes = d.endpoints.filter((e) => e.name && e.protocol !== "udp");
  return (
    <>
      <div className="sp-pair">
        <label>
          Service name
          <input
            value={d.name}
            onChange={(e) => set({ name: e.target.value })}
          />
        </label>
        <label>
          Category
          <select
            value={d.category}
            onChange={(e) => set({ category: e.target.value })}
          >
            <Options values={categories} />
          </select>
        </label>
        <label>
          Description
          <input
            value={d.description}
            onChange={(e) => set({ description: e.target.value })}
          />
        </label>
        <label>
          Tags
          <input
            placeholder="shared, infrastructure"
            value={d.tags}
            onChange={(e) => set({ tags: e.target.value })}
          />
        </label>
      </div>
      <PermissionFields
        value={d.permissions}
        set={(change) => set({ permissions: { ...d.permissions, ...change } })}
      />
      <Endpoints
        values={d.endpoints}
        set={(endpoints) => set({ endpoints })}
        ports={[]}
        published={ports ?? d.container?.ports ?? []}
      />
      {d.container && (
        <label>
          Readiness
          <select
            value={d.readiness}
            onChange={(e) => set({ readiness: e.target.value })}
          >
            <option value="running">Container Running</option>
            <option
              value="docker"
              disabled={d.container.health === "not_configured"}
            >
              Docker Health Check
              {d.container.health === "not_configured" && " (not configured)"}
            </option>
            {probes.map((e) => (
              <option key={e.name} value={"tcp:" + e.name}>
                TCP connection · {e.name}
              </option>
            ))}
          </select>
        </label>
      )}
    </>
  );
}

export default function ContainerWizard({
  workspace,
  items,
  item,
  ports,
  back,
  close,
  done,
}: {
  workspace: Workspace;
  items: Service[];
  item?: Service;
  ports?: Port[];
  back?: () => void;
  close: () => void;
  done: (message: string) => Promise<void>;
}) {
  const [step, setStep] = useState(0);
  const [drafts, setDrafts] = useState<Draft[]>(() =>
    item?.docker
      ? [
          {
            id: item.docker.container_id,
            name: item.name,
            description: item.description,
            category: item.category,
            tags: item.tags.join(", "),
            endpoints: item.endpoints,
            permissions: {
              ...item.docker,
              stop_timeout_seconds: item.docker.stop_timeout_seconds ?? 0,
            },
            readiness: "",
          },
        ]
      : [],
  );
  const [problem, setProblem] = useState("");
  const [pending, setPending] = useState(false);
  const [saved, setSaved] = useState(0);
  const change = (id: string, values: Partial<Draft>) => {
    setProblem("");
    setDrafts((old) => old.map((d) => (d.id === id ? { ...d, ...values } : d)));
  };
  function move(n: number) {
    setProblem("");
    setStep(n);
  }
  function next() {
    if (!step) {
      if (!drafts.length) return setProblem("Select at least one container.");
    } else {
      const names = new Set(items.map((s) => s.name.toLowerCase()));
      for (const d of drafts) {
        const issue = problemOf(d);
        if (issue) return setProblem(d.name + ": " + issue);
        const key = d.name.trim().toLowerCase();
        if (names.has(key))
          return setProblem(
            d.name + ": This name is already used in the workspace.",
          );
        names.add(key);
      }
    }
    move(step + 1);
  }
  async function submit() {
    setPending(true);
    setProblem("");
    let count = saved;
    let current = drafts[0];
    try {
      if (item) {
        const issue = problemOf(current);
        if (issue) throw new Error(issue);
        const { name, description, category, endpoints } = current;
        await docker.permit(item.id, {
          management_mode: current.permissions.management_mode,
          auto_start: current.permissions.auto_start,
          auto_stop: current.permissions.auto_stop,
          collect_logs: current.permissions.collect_logs,
          stop_timeout_seconds: current.permissions.stop_timeout_seconds,
        });
        await services.edit(item.id, {
          name,
          description,
          category,
          endpoints,
          tags: tagsOf(current),
        });
        await done("Service updated");
        return;
      }
      const warnings: string[] = [];
      for (current of drafts) {
        const { name, description, category, endpoints } = current;
        const created = await docker.register(workspace.id, {
          ...current.permissions,
          native_health: current.readiness === "docker",
          container_id: current.id,
          name: name.trim(),
          description,
          category,
          tags: tagsOf(current),
          endpoints,
        });
        // A retry must not register the finished ones again.
        const id = current.id;
        setDrafts((old) => old.filter((d) => d.id !== id));
        setSaved(++count);
        const probe = created.endpoints.find(
          (e) => "tcp:" + e.name === current.readiness,
        );
        if (probe)
          await docker
            .check(created.id, { ...suggest(probe), type: "tcp", tls: false })
            .catch(() => warnings.push(created.name));
      }
      await done(
        warnings.length
          ? "Registered. Add the health check manually for " +
              warnings.join(", ")
          : count === 1
            ? "Container registered"
            : count + " containers registered",
      );
    } catch (e) {
      setProblem(
        (current && !item ? current.name + ": " : "") +
          (e instanceof Error ? e.message : "Could not save") +
          (count ? " (" + count + " already registered)" : ""),
      );
    } finally {
      setPending(false);
    }
  }
  return (
    <Modal
      title={item ? "Edit Service" : "Add Docker Containers"}
      close={saved ? () => void done(saved + " registered") : close}
      busy={pending}
      kind="wizard containers"
    >
      {!item && (
        <ol className="steps">
          {steps.map((label, i) => (
            <li
              key={label}
              aria-current={step === i ? "step" : undefined}
              className={step > i ? "done" : ""}
            >
              <span>{step > i ? <Check size={13} /> : i + 1}</span>
              {label}
            </li>
          ))}
        </ol>
      )}
      <div className="sp-body" key={step}>
        {item ? (
          <Form
            ports={ports}
            draft={drafts[0]}
            set={(v) => change(drafts[0].id, v)}
          />
        ) : step === 0 ? (
          <>
            <p>
              Choose existing containers. Discovery is read-only and shows no
              environment values.
            </p>
            <ContainerTable
              selected={drafts.map((d) => d.id)}
              toggle={(c) => {
                setProblem("");
                setDrafts((old) =>
                  old.some((d) => d.id === c.id)
                    ? old.filter((d) => d.id !== c.id)
                    : [...old, draftOf(c)],
                );
              }}
              disabled={(c) => {
                const own = c.registered.find(
                  (r) => r.workspace_id === workspace.id,
                );
                return own && "Registered here as " + own.service_name;
              }}
              note={(c) =>
                c.registered.length
                  ? "Shared with " +
                    c.registered.map((r) => r.workspace_name).join(", ")
                  : ""
              }
            />
          </>
        ) : step === 1 ? (
          drafts.map((d, i) => (
            <details key={d.id} className="container-draft" open={i === 0}>
              <summary>
                <strong>{d.container!.name}</strong> ·{" "}
                <code>{d.container!.image}</code>
              </summary>
              <Form draft={d} set={(v) => change(d.id, v)} />
            </details>
          ))
        ) : (
          <>
            {drafts.map((d) => {
              const p = d.permissions;
              return (
                <div className="review" key={d.id}>
                  <strong>{d.name}</strong>
                  {[
                    [
                      "Container",
                      d.container!.name + " · " + d.container!.short_id,
                    ],
                    ["Image", d.container!.image],
                    ["Category", categories[d.category]],
                    [
                      "Management",
                      p.management_mode === "managed"
                        ? "Managed"
                        : "Monitor Only",
                    ],
                    ["Automatic startup", p.auto_start ? "On" : "Off"],
                    ["Automatic shutdown", p.auto_stop ? "On" : "Off"],
                    ["Logs", p.collect_logs ? "Collected" : "Not collected"],
                    [
                      "Readiness",
                      d.readiness === "running"
                        ? "Container Running"
                        : d.readiness === "docker"
                          ? "Docker Health Check"
                          : "TCP connection · " + d.readiness.slice(4),
                    ],
                    [
                      "Endpoints",
                      d.endpoints
                        .map((e) => e.name + " · " + mapping(e))
                        .join("\n") || "No endpoints",
                    ],
                  ].map(([k, v]) => (
                    <div key={k}>
                      <span>{k}</span>
                      <code>{v}</code>
                    </div>
                  ))}
                  {conflicts(
                    { ...defaults, endpoints: d.endpoints },
                    items,
                  ).map((w) => (
                    <p className="sp-warning" key={w}>
                      <TriangleAlert />
                      {w}
                    </p>
                  ))}
                </div>
              );
            })}
            <p>
              Saving stores the registration only. No container will be started,
              stopped or changed.
            </p>
          </>
        )}
      </div>
      {problem && (
        <p className="sp-error red" role="alert">
          {problem}
        </p>
      )}
      <footer>
        <Button
          variant="ghost"
          className="mr-auto"
          disabled={pending}
          onClick={saved ? () => void done(saved + " registered") : close}
        >
          {saved ? "Close" : "Cancel"}
        </Button>
        {!item && !saved && (step > 0 || back) && (
          <Button
            variant="outline"
            disabled={pending}
            onClick={() => (step ? move(step - 1) : back?.())}
          >
            Back
          </Button>
        )}
        {item || step === 2 ? (
          <Button disabled={pending} onClick={submit}>
            {pending ? <LoaderCircle className="animate-spin" /> : <Check />}
            {item
              ? "Save Service"
              : drafts.length > 1
                ? "Register " + drafts.length + " Containers"
                : "Register Container"}
          </Button>
        ) : (
          <Button onClick={next}>
            Next <ArrowRight />
          </Button>
        )}
      </footer>
    </Modal>
  );
}
