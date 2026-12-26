import { Copy } from "lucide-react";
import { Button } from "../../components/ui/button";
import {
  endpointVariable,
  useConnections,
  type Connection,
} from "../remote/api";
import { AddressLabel, Modal, Technical, useCopy } from "./common";
import type { Service } from "./model";

function assignments(connections: Connection[], services: Service[]) {
  const browser = new Map(services.map((s) => [s.id, s.browser_url]));
  const used = new Set<string>();
  return connections.map((c) => {
    const lines: { text: string; protocol: string }[] = [];
    const name = c.name
      .toUpperCase()
      .normalize("NFKD")
      .replace(/\p{Mark}/gu, "");
    const base = /[A-Z0-9]/.test(name) ? name : c.service_key;
    function add(
      name: string,
      field: "url" | "address",
      value: string,
      protocol: string,
    ) {
      let key = endpointVariable(name, field);
      // Different names can normalize to the same environment variable.
      for (let i = 2; used.has(key); i++)
        key = endpointVariable(name + "_" + i, field);
      used.add(key);
      lines.push({ text: key + "=" + value, protocol });
    }
    for (const field of ["url", "address"] as const) {
      const matches = c.endpoints.filter((e) =>
        field === "url" ? e.url : !e.url,
      );
      const main = matches.find((e) => e.is_primary) ?? matches[0];
      for (const ep of matches) {
        add(
          ep === main ? base : base + "_" + ep.endpoint_key,
          field,
          ep.url || ep.address,
          ep.protocol,
        );
      }
    }
    const fallback = browser.get(c.service_id);
    if (
      fallback &&
      c.execution_mode !== "remote" &&
      !c.problems.length &&
      !c.endpoints.some((e) => e.url)
    ) {
      // Browser links can contain a UI path, query parameters or fragments.
      const url = URL.parse(fallback);
      if (url && ["http:", "https:"].includes(url.protocol))
        add(base, "url", url.origin, "browser");
    }
    return { connection: c, lines };
  });
}

export function ServiceURLs({
  workspace,
  services,
  close,
}: {
  workspace: string;
  services: Service[];
  close: () => void;
}) {
  const { data, error, isPlaceholderData, refetch } = useConnections(workspace);
  const copy = useCopy();
  const groups = assignments(
    error || isPlaceholderData ? [] : (data ?? []),
    services,
  );
  const lines = groups.flatMap((g) => g.lines.map((l) => l.text));
  return (
    <Modal title="Service URLs" close={close}>
      <div className="sp-body">
        <p>
          Copy the current workspace addresses as environment variables.
          Protocols such as gRPC use host:port. Browser links supply the origin
          when no URL endpoint is configured.
        </p>
        {error ? (
          <div role="alert">
            {error.message}{" "}
            <Button variant="outline" onClick={() => void refetch()}>
              Retry
            </Button>
          </div>
        ) : !data || isPlaceholderData ? (
          <p role="status">Loading addresses…</p>
        ) : (
          groups.map(({ connection: c, lines }) => (
            <section key={c.service_id}>
              <strong>{c.name}</strong>
              {lines.map(({ text, protocol }) => (
                <div className="sp-row service-url-line" key={text}>
                  <AddressLabel protocol={protocol} />
                  <Technical value={text} />
                </div>
              ))}
              {c.problems.map((problem) => (
                <p className="sp-warning" key={problem}>
                  {problem}
                </p>
              ))}
              {!lines.length && !c.problems.length && (
                <p>
                  No address configured. Add an endpoint or Browser URL in
                  Network &amp; Environment.
                </p>
              )}
            </section>
          ))
        )}
      </div>
      <footer>
        <Button variant="outline" onClick={close}>
          Done
        </Button>
        <Button disabled={!lines.length} onClick={() => copy(lines.join("\n"))}>
          <Copy /> Copy all
        </Button>
      </footer>
    </Modal>
  );
}
