import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { Copy, Link2 } from "lucide-react";
import { Button } from "../../components/ui/button";
import { useActions } from "../workspaces/actions";
import {
  docker,
  healthLabels,
  portLabel,
  resemblance,
  type Permissions,
} from "./docker";
import { ContainerTable, PermissionFields } from "./ContainerFields";
import { Buttons, Indicator } from "./RuntimeControls";
import { Modal, Technical, useCopy } from "./common";
import { categories, mapping, type DockerConfig, type Service } from "./model";
import { uptime, type Controls } from "./runtime";

const ownership: Record<string, string> = {
  stackpilot: "Started by StackPilot",
  pre_existing: "Started outside StackPilot",
};

function Rows({ values }: { values: [string, unknown][] }) {
  return (
    <div className="review">
      {values.map(([k, v]) => (
        <div key={k}>
          <span>{k}</span>
          {v == null || v === "" ? "—" : String(v)}
        </div>
      ))}
    </div>
  );
}

const permissionsOf = (d: DockerConfig): Permissions => ({
  management_mode: d.management_mode,
  auto_start: d.auto_start,
  auto_stop: d.auto_stop,
  stop_timeout_seconds: d.stop_timeout_seconds ?? 0,
  collect_logs: d.collect_logs,
  native_health: d.native_health,
});

export function ContainerDetails({
  item: s,
  controls,
}: {
  item: Service;
  controls: Controls;
}) {
  const d = s.docker!;
  const r = controls.byId.get(s.id);
  const c = r?.container;
  const client = useQueryClient();
  const { notify } = useActions();
  const copy = useCopy();
  const [draft, set] = useState<Partial<Permissions>>({});
  const [busy, wait] = useState(false);
  const [issue, fail] = useState("");
  const [rebinding, rebind] = useState(false);
  const { data: live } = useQuery({
    queryKey: ["docker", "container", d.container_id, r?.state],
    queryFn: ({ signal }) => docker.inspect(d.container_id, signal),
    enabled: !!r && !["missing", "unavailable", "unknown"].includes(r.state),
    retry: false,
    gcTime: 0,
  });
  const shared = live?.registered.filter((x) => x.service_id !== s.id) ?? [];
  async function save() {
    wait(true);
    fail("");
    try {
      await docker.permit(s.id, draft);
      await Promise.all(
        ["services", "runtime"].map((k) =>
          client.invalidateQueries({ queryKey: [k, s.workspace_id] }),
        ),
      );
      set({});
      notify("Management settings saved");
    } catch (e) {
      fail((e as Error).message);
    } finally {
      wait(false);
    }
  }
  const health = c?.health ?? "unknown";
  return (
    <>
      <h3>Overview</h3>
      <div className="sp-row flex-wrap">
        <Indicator item={s} r={r} />
        <Buttons item={s} controls={controls} full />
        <Button
          size="sm"
          variant="ghost"
          onClick={() => copy(d.container_id)}
          title="Copy the full container ID"
        >
          <Copy />
          Copy ID
        </Button>
      </div>
      {r?.state === "missing" && (
        <div className="sp-warning">
          The registered container no longer exists. StackPilot does not adopt a
          replacement automatically.{" "}
          <Button size="sm" variant="outline" onClick={() => rebind(true)}>
            <Link2 />
            Reconnect
          </Button>
        </div>
      )}
      {r?.state === "unavailable" && (
        <p className="sp-warning">
          Docker is unavailable, so the container state is not known. Its
          configuration is preserved.
        </p>
      )}
      {r?.state === "paused" && (
        <p className="sp-warning">
          The container is paused. Unpause it in Docker before using lifecycle
          actions.
        </p>
      )}
      {r?.last_error && r.state !== "missing" && (
        <p className="red">{r.last_error}</p>
      )}
      <Rows
        values={[
          ["Container", c?.name ?? d.container_name],
          ["Image", c?.image ?? d.image_reference],
          ["Container ID", d.container_id.slice(0, 12)],
          ["Compose project", live?.compose_project],
          ["Category", categories[s.category]],
          ["Docker state", c?.state],
          ["Docker health", healthLabels[health]],
          ["Ownership", ownership[r?.ownership ?? ""] ?? "Unknown"],
          ["Uptime", uptime(r?.uptime_seconds)],
          ["Started", r?.started_at && new Date(r.started_at).toLocaleString()],
          ["Last exit code", r?.last_exit_code],
          ["Docker restarts", c?.restart_count],
          ["Tags", s.tags.join(", ")],
        ]}
      />
      {c?.log_error && <p className="sp-warning">{c.log_error}</p>}
      <h3>Networking</h3>
      {c?.ports.length ? (
        c.ports.map((p, i) => (
          <code className="block" key={i}>
            {portLabel(p)}
          </code>
        ))
      ) : (
        <p>No published ports</p>
      )}
      {s.endpoints.map((e) => (
        <div key={e.id}>
          <small>
            {e.name}
            {e.container_port && " · follows " + e.container_port}
            {e.is_primary && " · Primary"}
          </small>
          <Technical value={mapping(e)} />
        </div>
      ))}
      <h3>Management</h3>
      <PermissionFields
        value={{ ...permissionsOf(d), ...draft }}
        set={(v) => set({ ...draft, ...v })}
      />
      <label className="sp-check">
        <input
          type="checkbox"
          disabled={health === "not_configured" && !d.native_health}
          checked={draft.native_health ?? d.native_health}
          onChange={(e) => set({ ...draft, native_health: e.target.checked })}
        />
        Require Docker health for Running conditions
        {health === "not_configured" && " (not configured)"}
      </label>
      {issue && (
        <p role="alert" className="red">
          {issue}
        </p>
      )}
      <div className="sp-row flex-wrap">
        <Button
          size="sm"
          disabled={busy || !Object.keys(draft).length}
          onClick={save}
        >
          Save management settings
        </Button>
        {r?.state !== "missing" && (
          <Button size="sm" variant="ghost" onClick={() => rebind(true)}>
            <Link2 />
            Use another container
          </Button>
        )}
      </div>
      <h3>Shared usage</h3>
      {shared.length ? (
        <>
          {shared.map((x) => (
            <p key={x.service_id}>
              <Link to={"/workspaces/" + x.workspace_id}>
                {x.workspace_name}
              </Link>{" "}
              · {x.service_name}
            </p>
          ))}
          <p>
            Automatic shutdown preserves this container while another workspace
            requires it.
          </p>
        </>
      ) : (
        <p>Only this workspace registers this container.</p>
      )}
      {rebinding && <Rebind item={s} close={() => rebind(false)} />}
    </>
  );
}

function Rebind({ item: s, close }: { item: Service; close: () => void }) {
  const d = s.docker!;
  const client = useQueryClient();
  const { notify } = useActions();
  const [target, choose] = useState<{
    id: string;
    name: string;
    image: string;
  }>();
  const [confirmed, confirm] = useState(false);
  const [busy, wait] = useState(false);
  const [issue, fail] = useState("");
  async function submit() {
    wait(true);
    fail("");
    try {
      await docker.rebind(s.id, target!.id);
      await Promise.all(
        ["services", "runtime", "flow", "docker"].map((k) =>
          client.invalidateQueries({ queryKey: [k] }),
        ),
      );
      notify("Container reconnected as Monitor Only");
      close();
    } catch (e) {
      fail((e as Error).message);
    } finally {
      wait(false);
    }
  }
  return (
    <Modal
      title={"Reconnect " + s.name}
      close={close}
      busy={busy}
      kind="wizard containers rebind"
    >
      <div className="sp-body">
        <p>
          Currently registered: <strong>{d.container_name}</strong> ·{" "}
          <code>{d.image_reference}</code> ·{" "}
          <code>{d.container_id.slice(0, 12)}</code>
        </p>
        <ContainerTable
          single
          selected={target ? [target.id] : []}
          toggle={(c) => {
            choose(c);
            confirm(false);
          }}
          disabled={(c) => {
            if (c.id === d.container_id) return "Currently registered";
            const own = c.registered.find(
              (r) => r.workspace_id === s.workspace_id,
            );
            return own && "Registered here as " + own.service_name;
          }}
          note={(c) => {
            const reasons = resemblance(c, d);
            return reasons.length
              ? "Potential replacement · " + reasons.join(", ")
              : "";
          }}
        />
        {target && (
          <>
            <p className="sp-warning">
              {target.name} is a different container. Dependencies, endpoints
              and health checks stay. Management returns to Monitor Only until
              you allow it again.
            </p>
            <label className="sp-check">
              <input
                type="checkbox"
                checked={confirmed}
                onChange={(e) => confirm(e.target.checked)}
              />
              Use {target.name} for {s.name}
            </label>
          </>
        )}
        {issue && (
          <p role="alert" className="red">
            {issue}
          </p>
        )}
      </div>
      <footer>
        <Button variant="outline" disabled={busy} onClick={close}>
          Cancel
        </Button>
        <Button disabled={!target || !confirmed || busy} onClick={submit}>
          Reconnect Container
        </Button>
      </footer>
    </Modal>
  );
}
