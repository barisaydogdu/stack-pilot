import type { Service } from "../services/model";
import { usePorts } from "./api";
import { join, PortTable, portRows } from "./PortsPage";
import { ConflictNote } from "./Resolve";
import { statuses } from "./api";

export function ServicePorts({
  item,
  edit,
}: {
  item: Service;
  edit: () => void;
}) {
  const { data, error, refetch } = usePorts("services/" + item.id + "/ports");
  if (!data)
    return error ? (
      <p role="alert" className="red">
        {error.message}
      </p>
    ) : (
      <p role="status">Loading ports…</p>
    );
  const active = { ...data, endpoints: data.endpoints ?? [] };
  return (
    <>
      {data.conflicts?.map((c) => (
        <ConflictNote key={c.id} item={c} edit={edit} refresh={refetch} />
      ))}
      <h3>Configured endpoints</h3>
      {active.endpoints.length ? (
        active.endpoints.map((e) => (
          <div className="flow-line" key={e.endpoint_id}>
            <span>
              <strong>{e.endpoint_name}</strong>{" "}
              <code>{e.actual_address || join(e.host, e.port)}</code>
              {e.message && <small className="block">{e.message}</small>}
            </span>
            <span className={"port-status " + e.status}>
              {statuses[e.status] ?? e.status}
            </span>
          </div>
        ))
      ) : (
        <p>No endpoints</p>
      )}
      <h3>Open ports of this service</h3>
      <PortTable
        rows={portRows(active).filter((p) => p.source !== "configuration")}
      />
    </>
  );
}
