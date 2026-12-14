import { Plus, Trash2 } from "lucide-react";
import { Button } from "../../components/ui/button";
import { Options } from "./common";
import { protocols, type Endpoint, type Detection } from "./model";

export function Suggestions({
  result,
  pick,
}: {
  result: Detection;
  pick: (value: string) => void;
}) {
  const scripts = result.scripts.map(
    (s) =>
      result.package_manager +
      ((result.package_manager === "npm" && s !== "start") ||
      result.package_manager === "bun"
        ? " run "
        : " ") +
      s,
  );
  const others = [
    ...result.make_targets.map((t) => "make " + t),
    ...scripts,
  ].filter((s) => !result.commands.includes(s));
  const chips = (values: string[]) => (
    <div className="chips">
      {values.map((v) => (
        <button key={v} className="mono" onClick={() => pick(v)}>
          {v}
        </button>
      ))}
    </div>
  );
  return (
    <>
      {result.commands.length > 0 && (
        <div>
          <small>Suggested commands</small>
          {chips(result.commands)}
        </div>
      )}
      {others.length > 0 && (
        <details>
          <summary>Other Make targets and package scripts</summary>
          {chips(others)}
        </details>
      )}
    </>
  );
}

export function Endpoints({
  values,
  set,
  ports,
}: {
  values: Endpoint[];
  set: (items: Endpoint[]) => void;
  ports: number[];
}) {
  function update(index: number, changes: Partial<Endpoint>) {
    set(
      values.map((e, i) =>
        index === i
          ? { ...e, ...changes }
          : changes.is_primary
            ? { ...e, is_primary: false }
            : e,
      ),
    );
  }
  return (
    <>
      <div className="sp-row justify-between">
        <div>
          <strong>Network endpoints</strong>
          <p>Optional for workers and non-listening services.</p>
        </div>
        <Button
          variant="outline"
          onClick={() =>
            set([
              ...values,
              {
                name: "",
                host: "127.0.0.1",
                protocol: "http",
                port: 0,
                path: "",
                is_primary: !values.length,
              },
            ])
          }
        >
          <Plus />
          Add Endpoint
        </Button>
      </div>
      {ports.length > 0 && <p>Detected ports · {ports.join(", ")}</p>}
      {values.map((e, i) => (
        <fieldset className="endpoint" key={i}>
          <label>
            Endpoint name
            <input
              placeholder="REST API"
              value={e.name}
              onChange={(ev) => update(i, { name: ev.target.value })}
            />
          </label>
          <label>
            Protocol
            <select
              value={e.protocol}
              onChange={(ev) => update(i, { protocol: ev.target.value })}
            >
              <Options values={protocols} />
            </select>
          </label>
          <label>
            Host
            <input
              className="mono"
              value={e.host}
              onChange={(ev) => update(i, { host: ev.target.value })}
            />
          </label>
          <label>
            Port
            <input
              className="mono"
              type="number"
              placeholder="8080"
              min="1"
              max="65535"
              value={e.port || ""}
              onChange={(ev) => update(i, { port: Number(ev.target.value) })}
            />
          </label>
          <label>
            Path
            <input
              className="mono"
              placeholder="/"
              value={e.path}
              onChange={(ev) => update(i, { path: ev.target.value })}
            />
          </label>
          <label className="sp-check">
            <input
              type="checkbox"
              checked={e.is_primary}
              onChange={(ev) => update(i, { is_primary: ev.target.checked })}
            />
            Primary
          </label>
          <Button
            variant="ghost"
            size="icon"
            aria-label={"Remove endpoint " + (i + 1)}
            onClick={() => set(values.filter((_, n) => i !== n))}
          >
            <Trash2 />
          </Button>
        </fieldset>
      ))}
    </>
  );
}
