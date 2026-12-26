import { useState } from "react";
import { ArrowRight, Check, LoaderCircle, Plus, Trash2 } from "lucide-react";
import { Button } from "../../components/ui/button";
import { ApiError } from "../../services/api";
import type { Workspace } from "../../types/workspace";
import { Modal, Options } from "../services/common";
import {
  categories,
  defaults,
  services,
  type Service,
} from "../services/model";
import {
  addressOf,
  networks,
  protocols,
  remote,
  useRemote,
  type RemoteInput,
  type Result,
} from "./api";
import { Diagnostics } from "./Diagnostics";
import {
  AddressFields,
  Approval,
  AvailabilityFields,
  blankEndpoint,
  strategy,
  withReview,
  type Errors,
} from "./EndpointFields";
import { EnvironmentDialog } from "./EnvironmentDialog";

const steps = ["Service", "Endpoints", "Availability", "Review"];
export default function RemoteWizard({
  workspace,
  items,
  back,
  close,
  done,
}: {
  workspace: Workspace;
  items: Service[];
  back: () => void;
  close: () => void;
  done: (message: string) => Promise<void>;
}) {
  const id = workspace.id;
  const { data } = useRemote(id);
  const environments = data?.environments ?? [];
  const [step, setStep] = useState(0);
  const [form, setForm] = useState({
    name: "",
    category: "backend",
    description: "",
  });
  const [list, setList] = useState<RemoteInput[]>([blankEndpoint()]);
  const [creating, create] = useState(false);
  const [problem, setProblem] = useState("");
  const [errors, setErrors] = useState<Errors>({});
  const [pending, setPending] = useState(false);
  // Only a stored endpoint can be tested, so a test saves the service first.
  const [saved, setSaved] = useState<Service>();
  const [results, setResults] = useState<Record<string, Result>>({});
  const name = (env: string) =>
    environments.find((e) => e.id === env)?.name ?? "No environment";
  const set = (index: number, change: Partial<RemoteInput>) => {
    setProblem("");
    setList((old) =>
      old.map((e, i) =>
        i === index
          ? withReview(e, change)
          : change.is_primary && e.environment_id === old[index].environment_id
            ? { ...e, is_primary: false }
            : e,
      ),
    );
  };
  // Choose the obvious environment once the list has loaded.
  const chosen = environments.find((e) => e.is_default) ?? environments[0];
  if (chosen && list.some((e) => !e.environment_id))
    setList(
      list.map((e) =>
        e.environment_id ? e : { ...e, environment_id: chosen.id },
      ),
    );
  function move(n: number) {
    setProblem("");
    setStep(n);
  }
  function next() {
    if (step === 0) {
      const wanted = form.name.trim();
      if (!wanted || [...wanted].length > 80)
        return setProblem("Enter a service name of 1–80 characters.");
      if (items.some((s) => s.name.toLowerCase() === wanted.toLowerCase()))
        return setProblem("This name is already used in the workspace.");
    }
    if (step === 1)
      for (const e of list) {
        if (!e.environment_id)
          return setProblem("Create or choose a remote environment.");
        if (!e.host.trim()) return setProblem("Enter a host.");
        if (!Number.isInteger(e.port) || e.port < 1 || e.port > 65535)
          return setProblem("Use a port from 1 to 65535.");
      }
    move(step + 1);
  }
  async function store() {
    if (saved) return saved;
    const made = await services.create(id, {
      ...defaults,
      ...form,
      name: form.name.trim(),
      execution_mode: "remote",
      remote_endpoints: list,
    });
    setSaved(made);
    return made;
  }
  async function submit(testing: boolean) {
    setPending(true);
    setProblem("");
    setErrors({});
    try {
      const made = await store();
      if (!testing) return await done("Remote service added");
      const { environments: fresh } = await remote.list(id);
      for (const e of fresh.flatMap((env) => env.endpoints))
        if (e.service_id === made.id) {
          const r = await remote.test(e.id);
          setResults((old) => ({
            ...old,
            [name(e.environment_id) + " · " + e.name]: r,
          }));
        }
    } catch (e) {
      const fields = e instanceof ApiError ? e.fields : undefined;
      if (!fields) return setProblem((e as Error).message);
      const [key, message] = Object.entries(fields)[0];
      const remoteField = key.startsWith("remote_endpoints");
      setErrors(fields);
      setProblem(message);
      setStep(!remoteField ? 0 : /readiness|auth|secret/.test(key) ? 2 : 1);
    } finally {
      setPending(false);
    }
  }
  const errorsOf = (i: number): Errors =>
    Object.fromEntries(
      Object.entries(errors)
        .filter(([k]) => k.startsWith("remote_endpoints." + i + "."))
        .map(([k, v]) => [k.split(".").at(-1)!, v]),
    );
  const heading = (e: RemoteInput) =>
    (e.name || protocols[e.protocol]) + " · " + name(e.environment_id);
  const reviewed = list.every((e) => e.approved);
  const finish = saved ? () => void done("Remote service added") : close;
  return (
    <Modal
      title="Add Remote Service"
      close={finish}
      busy={pending}
      kind="wizard"
    >
      <ol className="steps">
        {steps.map((label, i) => (
          <li
            key={label}
            aria-current={step === i ? "step" : undefined}
            className={step > i ? "done" : ""}
          >
            <span>{step > i ? <Check size={13} /> : i + 1}</span>
            {label}
          </li>
        ))}
      </ol>
      <div className="sp-body" key={step}>
        {step === 0 && (
          <>
            <p>
              A remote service is managed outside StackPilot. It needs no
              project directory or start command.
            </p>
            <div className="sp-pair">
              <label>
                Service name
                <input
                  autoFocus
                  placeholder="Inventory API"
                  value={form.name}
                  onChange={(e) => {
                    setProblem("");
                    setForm({ ...form, name: e.target.value });
                  }}
                />
              </label>
              <label>
                Category
                <select
                  value={form.category}
                  onChange={(e) =>
                    setForm({ ...form, category: e.target.value })
                  }
                >
                  <Options values={categories} />
                </select>
              </label>
            </div>
            <label>
              Description
              <input
                value={form.description}
                onChange={(e) =>
                  setForm({ ...form, description: e.target.value })
                }
              />
            </label>
          </>
        )}
        {step === 1 && (
          <>
            {list.map((e, i) => (
              <section
                className="flow-card"
                key={i}
                aria-label={"Remote endpoint " + (i + 1)}
              >
                <AddressFields
                  value={e}
                  set={(change) => set(i, change)}
                  errors={errorsOf(i)}
                  environments={environments}
                />
                {list.length > 1 && (
                  <Button
                    className="self-start"
                    size="sm"
                    variant="ghost"
                    onClick={() => setList(list.filter((_, n) => n !== i))}
                  >
                    <Trash2 />
                    Remove endpoint {i + 1}
                  </Button>
                )}
              </section>
            ))}
            <div className="sp-row">
              <Button
                variant="outline"
                size="sm"
                onClick={() => {
                  const free = environments.find(
                    (env) => !list.some((e) => e.environment_id === env.id),
                  );
                  setList([
                    ...list,
                    {
                      ...blankEndpoint(free?.id ?? list[0].environment_id),
                      name: free ? list[0].name : "",
                      is_primary: !!free,
                    },
                  ]);
                }}
              >
                <Plus />
                Add another endpoint
              </Button>
              <Button variant="outline" size="sm" onClick={() => create(true)}>
                <Plus />
                New environment
              </Button>
            </div>
          </>
        )}
        {step === 2 &&
          list.map((e, i) => (
            <section
              className="flow-card"
              key={i}
              aria-label={"Availability of endpoint " + (i + 1)}
            >
              <strong>{heading(e)}</strong>
              <AvailabilityFields
                workspace={id}
                value={e}
                set={(change) => set(i, change)}
                errors={errorsOf(i)}
              />
            </section>
          ))}
        {step === 3 && (
          <>
            <div>
              <h2>{form.name}</h2>
              <p>{categories[form.category]} · Remote</p>
            </div>
            {list.map((e, i) => (
              <section className="flow-card" key={i}>
                <strong>{heading(e)}</strong>
                <div className="review">
                  {[
                    [
                      "Endpoint",
                      protocols[e.protocol] + " " + addressOf(e) + e.base_path,
                    ],
                    ["Network", networks[e.network_access]],
                    ["Availability", strategy(e.readiness)],
                    [
                      "Credential",
                      e.auth_type ? "Stored secret reference" : "None",
                    ],
                  ].map(([k, v]) => (
                    <div key={k}>
                      <span>{k}</span>
                      <code>{v}</code>
                    </div>
                  ))}
                </div>
                {!saved && (
                  <Approval value={e} set={(change) => set(i, change)} />
                )}
              </section>
            ))}
            {Object.entries(results).map(([label, r]) => (
              <section key={label} aria-label={"Result for " + label}>
                <strong>{label}</strong>
                <Diagnostics result={r} />
              </section>
            ))}
            <p>
              Saving does not start anything. A connection test saves the
              service first and contacts only the endpoints above.
            </p>
          </>
        )}
      </div>
      {problem && (
        <p className="sp-error red" role="alert">
          {problem}
        </p>
      )}
      <footer>
        <Button
          variant="ghost"
          className="mr-auto"
          disabled={pending}
          onClick={finish}
        >
          {saved ? "Close" : "Cancel"}
        </Button>
        {!saved && (
          <Button
            variant="outline"
            disabled={pending}
            onClick={() => (step ? move(step - 1) : back())}
          >
            Back
          </Button>
        )}
        {step < 3 ? (
          <Button onClick={next}>
            Next <ArrowRight />
          </Button>
        ) : (
          <>
            <Button
              variant="outline"
              disabled={pending || !reviewed}
              onClick={() => submit(true)}
            >
              {saved ? "Test again" : "Save and Test Connection"}
            </Button>
            <Button
              disabled={pending || !reviewed}
              onClick={() => submit(false)}
            >
              {pending ? <LoaderCircle className="animate-spin" /> : <Check />}
              {saved ? "Done" : "Save Service"}
            </Button>
          </>
        )}
      </footer>
      {creating && (
        <EnvironmentDialog
          workspace={id}
          first={!environments.length}
          close={() => create(false)}
        />
      )}
    </Modal>
  );
}
