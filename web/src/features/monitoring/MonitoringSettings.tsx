import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Button } from "../../components/ui/button";
import { ApiError, request } from "../../services/api";
import { ruleNames, type MonitoringSettings, type Rule } from "./api";
import "./monitoring.css";

type View = MonitoringSettings & { defaults: MonitoringSettings };
const path = "monitoring/settings";
const numbers = {
  native_interval_seconds: ["Local process interval", "seconds"],
  docker_interval_seconds: ["Docker interval", "seconds"],
  ports_interval_seconds: ["Port interval", "seconds"],
  git_interval_seconds: ["Git interval", "seconds"],
  retention_minutes: ["History retention", "minutes"],
  history_budget_mib: ["History memory limit", "MiB"],
  cooldown_seconds: ["Pause between equal warnings", "seconds"],
} as const;
const limits = {
  warning: "Warning",
  critical: "Critical",
  recovery: "Recovery",
  duration_seconds: "Sustained for (s)",
} as const;

function Form({ view }: { view: View }) {
  const client = useQueryClient();
  const { defaults, ...saved } = view;
  const [draft, edit] = useState<MonitoringSettings>(saved);
  const save = useMutation({
    mutationFn: () => request<View>(path, "PATCH", draft),
    onSuccess: (next) => {
      client.setQueryData(["monitoring-settings"], next);
      void client.invalidateQueries({ queryKey: ["metrics"] });
    },
  });
  const fields = save.error instanceof ApiError ? save.error.fields : undefined;
  const rule = (key: string, patch: Partial<Rule>) =>
    edit({
      ...draft,
      rules: { ...draft.rules, [key]: { ...draft.rules[key], ...patch } },
    });
  return (
    <form
      className="panel monitoring-settings"
      aria-label="Monitoring settings"
      noValidate
      onSubmit={(e) => {
        e.preventDefault();
        save.mutate();
      }}
    >
      <div>
        <label htmlFor="monitoring-enabled">
          Collect measurements
          <p>Values stay in memory on this computer and are never stored.</p>
        </label>
        <input
          id="monitoring-enabled"
          type="checkbox"
          checked={draft.enabled}
          onChange={(e) => edit({ ...draft, enabled: e.target.checked })}
        />
      </div>
      {(Object.keys(numbers) as (keyof typeof numbers)[]).map((k) => (
        <div key={k}>
          <label htmlFor={k}>
            {numbers[k][0]}
            {fields?.[k] && <p className="red">{fields[k]}</p>}
          </label>
          <span className="sp-row">
            <input
              id={k}
              type="number"
              value={draft[k]}
              aria-invalid={!!fields?.[k]}
              onChange={(e) => edit({ ...draft, [k]: Number(e.target.value) })}
            />
            {numbers[k][1]}
          </span>
        </div>
      ))}
      <div className="rules">
        <table>
          <caption>
            Warnings never stop or change a service. A value must stay over its
            limit for the given time.
          </caption>
          <thead>
            <tr>
              <th scope="col">Rule</th>
              {Object.values(limits).map((x) => (
                <th scope="col" key={x}>
                  {x}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {Object.keys(ruleNames).map((key) => {
              const r = draft.rules[key];
              const problem = Object.entries(fields ?? {}).find(([k]) =>
                k.startsWith("rules." + key),
              )?.[1];
              if (!r) return null;
              return (
                <tr key={key}>
                  <th scope="row">
                    <label className="sp-check">
                      <input
                        type="checkbox"
                        checked={r.enabled}
                        onChange={(e) =>
                          rule(key, { enabled: e.target.checked })
                        }
                      />
                      {ruleNames[key][0]}
                    </label>
                    <small>{ruleNames[key][1]}</small>
                    {problem && <p className="red">{problem}</p>}
                  </th>
                  {(Object.keys(limits) as (keyof typeof limits)[]).map((k) => (
                    <td key={k}>
                      <input
                        type="number"
                        aria-label={ruleNames[key][0] + " " + limits[k]}
                        aria-invalid={!!problem}
                        value={r[k]}
                        onChange={(e) =>
                          rule(key, { [k]: Number(e.target.value) })
                        }
                      />
                    </td>
                  ))}
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
      <div>
        <span role="status" className={save.isError ? "red" : ""}>
          {save.isError ? save.error.message : save.isSuccess ? "Saved" : ""}
        </span>
        <span className="sp-row">
          <Button
            type="button"
            variant="outline"
            onClick={() => edit(defaults)}
          >
            Use Defaults
          </Button>
          <Button type="submit" disabled={save.isPending}>
            Save
          </Button>
        </span>
      </div>
    </form>
  );
}

export function MonitoringPreferences() {
  const { data, isError } = useQuery({
    queryKey: ["monitoring-settings"],
    queryFn: ({ signal }) => request<View>(path, "GET", undefined, signal),
  });
  return (
    <>
      <h2>Monitoring</h2>
      {data ? (
        <Form view={data} />
      ) : (
        <div className="panel">
          <div>{isError ? "Backend unavailable" : "Loading settings…"}</div>
        </div>
      )}
    </>
  );
}
