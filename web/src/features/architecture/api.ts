import { useEffect } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { request } from "../../services/api";
import type { Sample } from "../orchestration/useFlow";
import { listen, useConnection } from "../realtime/client";
import { availability, failing, useConnections } from "../remote/api";
import { label, runtime } from "../services/runtime";
import type { Architecture, Node, Relation } from "./graph";

const configuration = [
  "dependency.changed",
  "health.configuration.changed",
  "service.configuration.changed",
  // A restarted container can publish another port.
  "service.status.changed",
  "environment.updated",
  "remote.environment.updated",
  "remote.endpoint.updated",
  "profile.updated",
  "profile.applied",
  "subscribed",
  "resync.required",
];
export function useArchitecture(id: string, profile: string) {
  const client = useQueryClient();
  const live = useConnection() === "Connected";
  useEffect(
    () =>
      listen((e) => {
        if (e.workspace_id && e.workspace_id !== id) return;
        if (configuration.includes(e.type))
          void client.invalidateQueries({ queryKey: ["flow", id] });
        else if (e.type === "health.changed")
          void client.invalidateQueries({ queryKey: ["flow", id, "health"] });
      }),
    [id, client],
  );
  return useQuery({
    queryKey: ["flow", id, "architecture", profile],
    queryFn: ({ signal }) =>
      request<Architecture>(
        "workspaces/" +
          id +
          "/architecture" +
          (profile ? "?" + new URLSearchParams({ profile }) : ""),
        "GET",
        undefined,
        signal,
      ),
    refetchInterval: live ? false : 5000,
    staleTime: 0,
    retry: false,
  });
}

export type Status = { text: string; tone: "" | "good" | "bad" | "busy" };

// Processes and checks follow the applied configuration, so another profile
// has no status to show.
export function useStatus(id: string, enabled: boolean) {
  const live = useConnection() === "Connected";
  const options = {
    enabled,
    refetchInterval: live ? (false as const) : 3000,
    staleTime: 0,
    retry: false,
  };
  const { data: states } = useQuery({
    ...options,
    queryKey: ["runtime", id, ""],
    queryFn: ({ signal }) => runtime.list(id, "", signal),
  });
  const { data: health } = useQuery({
    ...options,
    queryKey: ["flow", id, "health"],
    queryFn: () =>
      request<Record<string, Sample>>("workspaces/" + id + "/health"),
  });
  const { data: connections } = useConnections(id, enabled);
  return (n: Node): Status | undefined => {
    if (!enabled) return;
    if (!n.enabled) return { text: "Disabled", tone: "" };
    if (n.execution_mode === "remote") {
      const c = connections?.find((c) => c.service_id === n.service_id);
      if (!c) return;
      const state = availability(c);
      return {
        text: label({ execution_mode: "remote", availability: state }),
        tone: state === "available" ? "good" : failing(state) ? "bad" : "",
      };
    }
    const r = states?.find((r) => r.service_id === n.service_id);
    if (!r && n.execution_mode !== "external") return;
    const samples = n.endpoints.map((e) => health?.[e.id!]?.state);
    const bad = samples.includes("unhealthy");
    const healthy = samples.includes("healthy");
    const text =
      label(n, r) + (bad ? " · Unhealthy" : healthy ? " · Healthy" : "");
    if (bad || r?.state === "failed") return { text, tone: "bad" };
    if (r && ["starting", "stopping", "restarting"].includes(r.state))
      return { text, tone: "busy" };
    return { text, tone: healthy || r?.state === "running" ? "good" : "" };
  };
}

// An informational link documents communication. It never changes a startup.
export async function saveLink(r: Relation, target: Node) {
  // Remote endpoints belong to an environment, not to the saved service.
  const endpoints = new Set(
    r.connections.map(
      (c) =>
        (target.execution_mode !== "remote" &&
          target.endpoints.find((e) => e.key === c.target_endpoint_key)?.id) ||
        "",
    ),
  );
  for (const target_endpoint_id of endpoints)
    await request("services/" + r.source + "/dependencies", "POST", {
      target_service_id: r.target,
      target_endpoint_id,
      relationship_type: "informational",
      startup_condition: "running",
      auto_start: false,
      startup_timeout_ms: 30000,
      enabled: true,
    });
}
