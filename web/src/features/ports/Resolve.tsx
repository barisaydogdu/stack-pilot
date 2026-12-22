import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { Button } from "../../components/ui/button";
import { request } from "../../services/api";
import { useActions } from "../workspaces/actions";
import { Modal } from "../services/common";
import type { Conflict, Suggestion } from "./api";

// StackPilot changes its own configuration only after this review. It never
// stops the application that holds the port.
export function SuggestPort({
  service,
  endpoint,
  name,
  close,
}: {
  service: string;
  endpoint: string;
  name: string;
  close: () => void;
}) {
  const client = useQueryClient();
  const { notify } = useActions();
  const base = "services/" + service + "/ports/";
  const [picked, pick] = useState<number>();
  const { data, error, refetch, isFetching } = useQuery({
    queryKey: ["port-suggestion", service, endpoint],
    queryFn: () =>
      request<Suggestion>(base + "suggest", "POST", { endpoint_id: endpoint }),
    staleTime: 0,
    gcTime: 0,
  });
  const list = data?.alternatives ?? [];
  const port = picked && list.includes(picked) ? picked : list[0];
  const apply = useMutation({
    mutationFn: () =>
      request(base + "apply", "POST", { endpoint_id: endpoint, port }),
    onSuccess: () => {
      for (const key of ["ports", "services", "environment", "runtime"])
        void client.invalidateQueries({ queryKey: [key] });
      notify(name + " now uses port " + port);
      close();
    },
    onError: () => void refetch(),
  });
  const problem = apply.error ?? error;
  return (
    <Modal
      title={"Available port for " + name}
      close={close}
      busy={apply.isPending}
    >
      <div className="sp-body">
        {!data && !error && <p role="status">Checking ports…</p>}
        {data && (
          <>
            {list.length ? (
              <fieldset className="chips">
                <legend>Replace port {data.requested_port} with</legend>
                {list.map((p) => (
                  <button
                    type="button"
                    key={p}
                    aria-pressed={p === port}
                    onClick={() => pick(p)}
                  >
                    {p}
                  </button>
                ))}
              </fieldset>
            ) : (
              <p>No free port was found close to {data.requested_port}.</p>
            )}
            <p>{data.note}.</p>
            {data.profile_override && (
              <p className="sp-warning">
                The applied profile {data.profile_override} sets this port. Edit
                the profile instead.
              </p>
            )}
            {!!data.linked_variables?.length && (
              <p>Follows the new port: {data.linked_variables.join(", ")}</p>
            )}
            {!!data.literal_variables?.length && (
              <p className="sp-warning">
                These variables contain the old number and are not changed:{" "}
                {data.literal_variables.join(", ")}
              </p>
            )}
            {data.manual_configuration_required && (
              <p className="sp-warning">
                No variable passes this port to the application. Change the port
                in the application as well. StackPilot does not edit your source
                files.
              </p>
            )}
            {data.restart_required && (
              <p className="sp-warning">
                {name} is running and keeps the old port until it restarts.
              </p>
            )}
            {!!data.consumers?.length && (
              <div className="flow-card">
                <strong>Services with a new address</strong>
                {data.consumers.map((c) => (
                  <p key={c.service_id}>
                    {c.name} · {c.variables.join(", ")}
                    {c.restart_required && " · Restart required"}
                  </p>
                ))}
              </div>
            )}
          </>
        )}
        {problem && (
          <p role="alert" className="red">
            {problem.message}
          </p>
        )}
      </div>
      <footer>
        <Button variant="outline" onClick={close} disabled={apply.isPending}>
          Cancel
        </Button>
        <Button
          disabled={
            !port || !!data?.profile_override || apply.isPending || isFetching
          }
          onClick={() => apply.mutate()}
        >
          Use Port {port}
        </Button>
      </footer>
    </Modal>
  );
}

export function ConflictNote({
  item: c,
  refresh,
  edit,
}: {
  item: Conflict;
  refresh?: () => void;
  edit?: () => void;
}) {
  const [suggesting, suggest] = useState(false);
  const here = "/workspaces/" + c.workspace_id;
  return (
    <div className="port-conflict" role="group" aria-label={"Port " + c.port}>
      <strong>
        {c.certain ? "Port conflict" : "Possible port conflict"} · {c.port}/
        {c.transport}
      </strong>
      <p>{c.message}</p>
      {c.other.ownership === "restricted" && (
        <small>
          Your account cannot inspect the owner of this port. StackPilot does
          not ask for more permissions.
        </small>
      )}
      <div className="chips">
        <Link to={here + "/ports?search=" + c.port}>View Port Details</Link>
        <Link to={here} state={{ service: c.service_id, tab: "view" }}>
          Inspect Service
        </Link>
        {edit ? (
          <button onClick={edit}>Edit Configuration</button>
        ) : (
          <Link to={here} state={{ service: c.service_id, tab: "edit" }}>
            Edit Configuration
          </Link>
        )}
        <button onClick={() => suggest(true)}>Suggest Available Port</button>
        {refresh && <button onClick={refresh}>Refresh</button>}
      </div>
      {suggesting && (
        <SuggestPort
          service={c.service_id}
          endpoint={c.endpoint_id}
          name={c.service_name}
          close={() => suggest(false)}
        />
      )}
    </div>
  );
}
