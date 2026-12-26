import { StrictMode, type ReactNode } from "react";
import { act, renderHook } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, expect, it, vi } from "vitest";
import { bounded, pathFor, useFeed, type Entry } from "./feed";
import { applyStatus, useConnection, useRealtime } from "../realtime/client";
import type { Runtime } from "../services/runtime";
import * as api from "../../services/api";

const row = (sequence: number): Entry => ({
  sequence,
  instance_id: "server",
  workspace_id: "A",
  service_id: "api",
  execution_id: "exec",
  timestamp: "2026-01-01T00:00:00Z",
  type: "service.log",
  data: {
    message: "row " + sequence,
    service_name: "test",
    level: "info",
    stream: "stdout",
  },
});
function page(start: number, end: number) {
  return {
    instance_id: "server",
    through: end,
    history_truncated: false,
    entries: Array.from({ length: end - start + 1 }, (_, i) => row(i + start)),
  };
}
afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
  sessionStorage.clear();
});
it("limits count and bytes and encodes each selected service", () => {
  const rows = Array.from({ length: 4000 }, (_, i) => row(i));
  expect(bounded(rows)[0].sequence).toBe(1000);
  expect(bounded(rows, true).at(-1)?.sequence).toBe(2999);
  const big = row(1);
  big.data.message = "x".repeat(64000);
  expect(bounded(Array(500).fill(big)).length).toBeLessThan(100);
  expect(pathFor("A", ["a", "b"], { request_id: "a&b" })).toBe(
    "workspaces/A/logs?service_id=a&service_id=b&request_id=a%26b",
  );
});
it("rejects a late transition from an earlier run even after an HTTP refresh", () => {
  const current = {
    service_id: "api",
    execution_id: "current",
    instance_id: "server",
    revision: 9,
    state: "running",
  } as Runtime;
  expect(
    applyStatus(current, {
      ...current,
      execution_id: "older",
      revision: 7,
      state: "stopped",
    }),
  ).toBe(current);
  expect(
    applyStatus(current, {
      ...current,
      instance_id: "new",
      revision: 1,
      state: "failed",
    }).state,
  ).toBe("failed");
});
it("merges a live handoff once, freezes on pause, recovers and clears locally", async () => {
  vi.useFakeTimers();
  const request = vi
    .spyOn(api, "request")
    .mockResolvedValueOnce(page(1, 2))
    .mockResolvedValueOnce(page(3, 4))
    .mockResolvedValueOnce({ ...page(6, 7), history_truncated: true });
  const client = new QueryClient();
  function wrapper({ children }: { children: ReactNode }) {
    return (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    );
  }
  sessionStorage.setItem("stackpilot-token", "test");
  let deliver: (frame: unknown) => void;
  class Socket {
    static OPEN = 1;
    readyState = 1;
    onmessage?: (event: { data: string }) => void;
    constructor() {
      deliver = (frame) => this.onmessage?.({ data: JSON.stringify(frame) });
    }
    onopen?: () => void;
    send() {}
    close() {}
  }
  vi.stubGlobal("WebSocket", Socket);
  async function advance(ms = 130) {
    await act(async () => {
      await vi.advanceTimersByTimeAsync(ms);
    });
  }
  const select = vi.spyOn(Socket.prototype, "send");
  const active = renderHook(
    ({ scope }) => {
      useRealtime(scope);
      return useFeed("workspaces/A/logs?");
    },
    { wrapper, initialProps: { scope: "" } },
  );
  await advance();
  active.rerender({ scope: "A" });
  expect(select).toHaveBeenCalledTimes(1);
  deliver!({ type: "subscribed", data: { request_id: "1" } });
  deliver!([row(3), row(4), row(5), row(5)]);
  await advance();
  expect(active.result.current.view.rows.map((r) => r.sequence)).toEqual([
    1, 2, 3, 4, 5,
  ]);
  act(() => active.result.current.actions.current.pause());
  deliver!([row(6), row(7)]);
  await advance();
  expect(active.result.current.view.incoming).toBe(2);
  expect(active.result.current.view.rows).toHaveLength(5);
  act(() => active.result.current.actions.current.pause());
  await advance();
  expect(active.result.current.view.rows).toHaveLength(7);
  expect(active.result.current.view.gap).toBe(true);
  act(() => active.result.current.actions.current.clear());
  expect(active.result.current.view.rows).toHaveLength(0);
  expect(request).toHaveBeenCalledTimes(3);
  active.unmount();
});
it("opens a single socket under StrictMode and replaces subscriptions on navigation", async () => {
  vi.useFakeTimers();
  sessionStorage.setItem("stackpilot-token", "test");
  const client = new QueryClient();
  function wrapper({ children }: { children: ReactNode }) {
    return (
      <StrictMode>
        <QueryClientProvider client={client}>{children}</QueryClientProvider>
      </StrictMode>
    );
  }
  const send = vi.fn(),
    close = vi.fn();
  class Socket {
    static OPEN = 1;
    readyState = 1;
    send = send;
    close = close;
    onopen?: () => void;
    onmessage?: (e: { data: string }) => void;
    onclose?: () => void;
    constructor() {
      sockets.push(this);
    }
  }
  const sockets: Socket[] = [];
  vi.stubGlobal("WebSocket", Socket);
  const hook = renderHook(
    ({ scope }) => {
      useRealtime(scope);
      return useConnection();
    },
    { wrapper, initialProps: { scope: "A" } },
  );
  await act(async () => {
    await vi.advanceTimersByTimeAsync(1);
  });
  expect(sockets).toHaveLength(1);
  act(() => sockets[0].onopen?.());
  act(() =>
    sockets[0].onmessage?.({
      data: JSON.stringify({ type: "subscribed", data: { request_id: "1" } }),
    }),
  );
  expect(hook.result.current).toBe("Connected");
  hook.rerender({ scope: "B" });
  expect(JSON.parse(send.mock.calls.at(-1)![0]).workspace_id).toBe("B");
  act(() => sockets[0].onclose?.());
  expect(hook.result.current).toBe("Reconnecting");
  await act(async () => {
    await vi.advanceTimersByTimeAsync(1300);
  });
  expect(sockets).toHaveLength(2);
  hook.unmount();
  expect(close).toHaveBeenCalledOnce();
});
