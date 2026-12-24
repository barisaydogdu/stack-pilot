import type { Listener } from "../ports/api";
import type { Service } from "./model";

export function overviewPorts(items: Service[], listeners?: Listener[] | null) {
  const detected = new Map<string, Set<number>>();
  for (const listener of listeners ?? []) {
    for (const { service_id } of listener.services ?? []) {
      const values = detected.get(service_id) ?? new Set<number>();
      values.add(listener.port);
      detected.set(service_id, values);
    }
  }

  const result = new Map<string, { text: string; title: string }>();
  for (const service of items) {
    const remote = service.execution_mode === "remote";
    let values = remote ? undefined : detected.get(service.id);
    let source = "Detected ports";
    if (!values) {
      source = "Endpoint ports";
      values = new Set(
        service.endpoints.map((e) => e.port).filter((port) => port > 0),
      );
    }
    if (!values.size && !remote && service.browser_url) {
      source = "Browser URL";
      const port = URL.parse(service.browser_url)?.port;
      if (port && Number(port) > 0) values.add(Number(port));
    }
    if (values.size) {
      const text = [...values].sort((a, b) => a - b).join(", ");
      result.set(service.id, { text, title: source + ": " + text });
    }
  }
  return result;
}
