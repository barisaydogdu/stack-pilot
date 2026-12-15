import type { Fields, Workspace, Health } from "../types/workspace";

export class ApiError extends Error {
  constructor(
    message: string,
    readonly fields?: Record<string, string>,
    readonly status?: number,
  ) {
    super(message);
  }
}

export async function request<T>(
  path: string,
  method = "GET",
  body?: object,
  signal?: AbortSignal,
): Promise<T> {
  const response = await fetch("/api/v1/" + path, {
    method,
    signal,
    headers: {
      ...(body ? { "Content-Type": "application/json" } : {}),
      Authorization:
        "Bearer " + (sessionStorage.getItem("stackpilot-token") ?? ""),
    },
    redirect: "error",
    body: body ? JSON.stringify(body) : undefined,
  });
  if (response.status === 401)
    window.dispatchEvent(new Event("stackpilot-locked"));
  if (response.status === 204) return undefined as T;
  const json = await response.json().catch(() => null);
  if (!response.ok || !json)
    throw new ApiError(
      json?.error?.message ?? "Backend unavailable",
      json?.error?.fields,
      response.status,
    );
  return json;
}
const workspaces = "workspaces";
const item = (id: string) => workspaces + "/" + encodeURIComponent(id);
export const api = {
  health: (signal: AbortSignal) =>
    request<Health>(
      "health",
      "GET",
      undefined,
      AbortSignal.any([signal, AbortSignal.timeout(4000)]),
    ),
  list: (search: string, sort: string, signal: AbortSignal) =>
    request<Workspace[]>(
      workspaces + "?" + new URLSearchParams({ search, sort }),
      "GET",
      undefined,
      signal,
    ),
  get: (id: string, signal: AbortSignal) =>
    request<Workspace>(item(id), "GET", undefined, signal),
  create: (data: Fields) => request<Workspace>(workspaces, "POST", data),
  update: (id: string, patch: Partial<Fields>) =>
    request<Workspace>(item(id), "PATCH", patch),
  remove: (id: string) => request<void>(item(id), "DELETE"),
  duplicate: (id: string) =>
    request<Workspace>(item(id) + "/duplicate", "POST"),
  open: (id: string) => request<Workspace>(item(id) + "/open", "POST"),
};
