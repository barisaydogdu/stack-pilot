import { useMemo, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import {
  Background,
  Controls,
  Handle,
  MarkerType,
  Position,
  ReactFlow,
  type Edge,
  type Node as FlowNode,
  type NodeProps,
  type OnEdgesChange,
  type OnNodesChange,
} from "@xyflow/react";
import * as Menu from "@radix-ui/react-dropdown-menu";
import { Download, RefreshCw, Undo2 } from "lucide-react";
import { Button } from "../../components/ui/button";
import { PageTitle } from "../monitoring/Card";
import { useProfiles } from "../profiles/api";
import { useCopy } from "../services/common";
import { categoryIcons } from "../services/model";
import { useActions } from "../workspaces/actions";
import { useWorkspace } from "../workspaces/queries";
import { saveLink, useArchitecture, useStatus, type Status } from "./api";
import { Legend, NodeDetails, RelationDetails } from "./Details";
import {
  arrange,
  describe,
  mermaid,
  reach,
  relations,
  size,
  subtitle,
  svg,
  tierOf,
  tiers,
  type Node,
  type Positions,
} from "./graph";
import "@xyflow/react/style.css";
import "../orchestration/flow.css";
import "../services/services.css";
import "./architecture.css";

type Box = FlowNode<{ node: Node; status?: Status; faded: boolean }, "service">;

function ServiceBox({ data: { node, status, faded } }: NodeProps<Box>) {
  const Icon = categoryIcons[node.category] ?? categoryIcons.custom;
  const ports = node.endpoints.map(describe).join(", ");
  return (
    <div
      className={
        "arch-node" + (faded ? " faded" : "") + (node.enabled ? "" : " off")
      }
      style={{ borderLeftColor: tiers[tierOf(node)].color }}
    >
      <Handle type="target" position={Position.Left} isConnectable={false} />
      <strong title={node.name}>
        <Icon size={15} aria-hidden="true" />
        <span className="truncate">{node.name}</span>
      </strong>
      <small className="truncate">{subtitle(node)}</small>
      <small className="truncate" title={ports}>
        {ports || "No endpoint"}
      </small>
      {status && (
        <small className={"arch-status " + status.tone}>{status.text}</small>
      )}
      <Handle type="source" position={Position.Right} isConnectable={false} />
    </div>
  );
}
const nodeTypes = { service: ServiceBox };
const fit = { padding: 24, maxZoom: 1 };

function download(text: string, type: string, name: string) {
  const url = URL.createObjectURL(new Blob([text], { type }));
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

export default function ArchitecturePage({ id }: { id: string }) {
  const { data: workspace } = useWorkspace(id);
  const { data: saved } = useProfiles(id);
  const { notify } = useActions();
  const client = useQueryClient();
  const copy = useCopy();
  const [profile, choose] = useState("");
  const [inferred, showInferred] = useState(true);
  const [shared, showShared] = useState(false);
  const [node, pickNode] = useState("");
  const [edge, pickEdge] = useState("");
  const [moved, move] = useState<{ base?: Positions; at: Positions }>({
    at: {},
  });
  const { data, error, refetch, isFetching } = useArchitecture(id, profile);
  const status = useStatus(id, !profile && !!data?.services.length);
  const list = useMemo(
    () => (data ? relations(data, { inferred, shared }) : []),
    [data, inferred, shared],
  );
  const base = useMemo(
    () => (data ? arrange(data.services, list) : {}),
    [data, list],
  );
  const save = useMutation({
    mutationFn: async () => {
      const r = list.find((r) => r.id === edge)!;
      await saveLink(
        r,
        data!.services.find((n) => n.service_id === r.target)!,
      );
    },
    onSuccess: () => notify("Link saved"),
    onError: (e) => notify(e.message),
    onSettled: () => client.invalidateQueries({ queryKey: ["flow", id] }),
  });
  const title = (
    <PageTitle workspace={id} name={workspace?.name} title="Architecture" />
  );
  if (!data)
    return error ? (
      <div className="empty">
        <h2>Architecture unavailable</h2>
        <p>{error.message}</p>
        <button className="accent" onClick={() => refetch()}>
          Try again
        </button>
      </div>
    ) : (
      <p role="status">Loading architecture…</p>
    );
  if (!data.services.length)
    return (
      <>
        {title}
        <div className="empty">
          <h2>No services yet</h2>
          <p>Add services to this workspace to see how they are connected.</p>
        </div>
      </>
    );

  // A changed layout discards positions that were dragged in the old one.
  const at = moved.base === base ? { ...base, ...moved.at } : base;
  const name = (key: string) =>
    data.services.find((n) => n.service_id === key)?.name ?? "Removed service";
  const chosen = data.services.find((n) => n.service_id === node);
  const relation = list.find((r) => r.id === edge);
  const near = chosen
    ? new Set([
        node,
        ...reach(list, node, "source"),
        ...reach(list, node, "target"),
      ])
    : relation && new Set([relation.source, relation.target]);
  const nodes: Box[] = data.services.map((n) => ({
    id: n.service_id,
    type: "service",
    position: at[n.service_id],
    ...size,
    selected: n.service_id === node,
    ariaLabel: n.name + ", " + subtitle(n),
    data: {
      node: n,
      status: status(n),
      faded: !!near && !near.has(n.service_id),
    },
  }));
  const edges: Edge[] = list.map((r) => ({
    id: r.id,
    source: r.source,
    target: r.target,
    label: r.label,
    selected: r.id === edge,
    className:
      "arch-line " +
      r.style +
      (near && !(near.has(r.source) && near.has(r.target)) ? " faded" : ""),
    ariaLabel: name(r.source) + " uses " + name(r.target),
    markerEnd: { type: MarkerType.ArrowClosed, color: "var(--muted)" },
  }));
  const onNodesChange: OnNodesChange<Box> = (changes) => {
    const next = changes.applyTo(nodes);
    pickNode(next.find((n) => n.selected)?.id ?? "");
    if (next.some((n) => n.position !== at[n.id]))
      move({
        base,
        at: Object.fromEntries(next.map((n) => [n.id, n.position])),
      });
  };
  const onEdgesChange: OnEdgesChange = (changes) =>
    pickEdge(changes.applyTo(edges).find((e) => e.selected)?.id ?? "");
  const clear = () => {
    pickNode("");
    pickEdge("");
  };
  const file = (workspace?.name ?? "workspace").replace(/[^\w-]+/g, "-");
  const hidden = data.connections.filter((c) => c.shared).length;
  return (
    <div className="arch">
      {title}
      <div className="service-toolbar">
        <label className="sp-row">
          Profile
          <select value={profile} onChange={(e) => choose(e.target.value)}>
            <option value="">Applied configuration</option>
            <option value="base">Base workspace</option>
            {saved?.profiles.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </label>
        <label className="sp-check">
          <input
            type="checkbox"
            checked={inferred}
            onChange={(e) => showInferred(e.target.checked)}
          />
          Found in settings
        </label>
        {hidden > 0 && (
          <label className="sp-check">
            <input
              type="checkbox"
              checked={shared}
              onChange={(e) => showShared(e.target.checked)}
            />
            Shared variables ({hidden})
          </label>
        )}
        <span className="grow" />
        {moved.base === base && (
          <Button size="sm" variant="outline" onClick={() => move({ at: {} })}>
            <Undo2 /> Reset layout
          </Button>
        )}
        <Button
          size="sm"
          variant="outline"
          disabled={isFetching}
          title="Read environment files again"
          onClick={() => refetch()}
        >
          <RefreshCw /> Refresh
        </Button>
        <Menu.Root>
          <Menu.Trigger asChild>
            <Button size="sm" variant="outline">
              <Download /> Export
            </Button>
          </Menu.Trigger>
          <Menu.Portal>
            <Menu.Content className="menu" align="end">
              <Menu.Item
                onSelect={() =>
                  download(
                    svg(data, list, at),
                    "image/svg+xml",
                    file + "-architecture.svg",
                  )
                }
              >
                Download SVG
              </Menu.Item>
              <Menu.Item
                onSelect={() =>
                  download(
                    mermaid(data, list),
                    "text/plain",
                    file + "-architecture.mmd",
                  )
                }
              >
                Download Mermaid
              </Menu.Item>
              <Menu.Item onSelect={() => copy(mermaid(data, list))}>
                Copy Mermaid
              </Menu.Item>
            </Menu.Content>
          </Menu.Portal>
        </Menu.Root>
      </div>
      <div className="arch-body">
        <div className="arch-canvas">
          <ReactFlow
            key={profile}
            nodes={nodes}
            edges={edges}
            nodeTypes={nodeTypes}
            onNodesChange={onNodesChange}
            onEdgesChange={onEdgesChange}
            nodesConnectable={false}
            deleteKeyCode={null}
            multiSelectionKeyCode={null}
            selectionKeyCode={null}
            minZoom={0.2}
            fitView
            fitViewOptions={fit}
          >
            <Background />
            <Controls showInteractive={false} fitViewOptions={fit} />
          </ReactFlow>
        </div>
        {chosen ? (
          <NodeDetails
            node={chosen}
            status={status(chosen)}
            list={list}
            name={name}
            open={(r) => {
              pickNode("");
              pickEdge(r.id);
            }}
            close={clear}
          />
        ) : relation ? (
          <RelationDetails
            relation={relation}
            target={data.services.find(
              (n) => n.service_id === relation.target,
            )!}
            name={name}
            saving={save.isPending}
            save={() => save.mutate()}
            close={clear}
          />
        ) : (
          <Legend a={data} list={list} />
        )}
      </div>
    </div>
  );
}
