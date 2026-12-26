import { Links } from "../orchestration/Dependencies";
import type { Edge } from "../orchestration/useFlow";
import { Suggestions, Endpoints } from "./Fields";
import { useState, useEffect, useRef } from "react";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import {
  Check,
  FolderOpen,
  ScanSearch,
  ArrowRight,
  LoaderCircle,
  Terminal,
  TriangleAlert,
  Network,
  Container,
  Globe,
} from "lucide-react";
import type { Workspace } from "../../types/workspace";
import { ApiError } from "../../services/api";
import { Button } from "../../components/ui/button";
import {
  categories,
  types,
  services,
  defaults,
  command,
  configOf,
  conflicts,
  endpointProblem,
  mapping,
  type Config,
  type Service,
} from "./model";
import { modes } from "../remote/api";
import { Modal, Options, OrderedValues } from "./common";
import { DirectoryBrowser } from "./DirectoryBrowser";

const steps = [
  "Project Source",
  "Configuration",
  "Network & Environment",
  "Review",
];
type Props = {
  workspace: Workspace;
  items: Service[];
  item?: Service;
  close: () => void;
  save: (config: Config) => Promise<void>;
  containers?: () => void;
  remote?: () => void;
};

export default function Wizard({
  workspace,
  items,
  item,
  close,
  save,
  containers,
  remote,
}: Props) {
  const [links, setLinks] = useState<Edge[]>([]);
  const [step, setStep] = useState(0);
  const body = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const first = body.current?.querySelector<HTMLElement>(
      'button[aria-pressed="true"],input,button',
    );
    first?.focus({ preventScroll: true });
  }, [step]);
  const [edits, setEdits] = useState<Partial<Config>>(() =>
    item ? configOf(item) : {},
  );
  const [source, setSource] = useState("");
  const [browsing, browse] = useState(false);
  const [advanced, setAdvanced] = useState(false);
  const [line, setLine] = useState(item ? command(item) : "");
  const [tags, setTags] = useState(item?.tags.join(", ") || "");
  const [problem, setProblem] = useState("");
  const [pending, setPending] = useState(false);
  const detection = useQuery({
    queryKey: ["detect", source],
    enabled: !!source,
    queryFn: ({ signal }) => services.detect(source, signal),
    gcTime: 0,
    staleTime: Infinity,
  });
  const found = source ? detection.data : undefined;
  const suggestions = found
    ? {
        name: found.name,
        category: found.category,
        project_type: found.project_type,
      }
    : {};
  const data: Config = {
    ...defaults,
    ...suggestions,
    ...edits,
    tags: tags
      .split(",")
      .map((v) => v.trim())
      .filter(Boolean),
  };
  const local = data.execution_mode === "local";
  function patch(change: Partial<Config>) {
    setEdits((old) => ({ ...old, ...change }));
    setProblem("");
  }
  function detect(path: string) {
    if (path === source && path) void detection.refetch();
    setSource(path);
  }
  function directory(value: string) {
    patch({ working_directory: value });
    setSource("");
  }
  const parse = useQuery({
    queryKey: ["parse", line],
    queryFn: ({ signal }) => services.parse(line, signal),
    enabled: !advanced && !!line.trim(),
    placeholderData: keepPreviousData,
    gcTime: 0,
    staleTime: Infinity,
  });
  // The previous result is for display only while the current line is parsed.
  const preview = line.trim() ? parse.data : undefined;
  const previewArgs = preview && JSON.stringify(preview.arguments);
  const parsed = advanced
    ? { executable: data.executable, arguments: data.arguments }
    : parse.isPlaceholderData
      ? undefined
      : preview;
  const config: Config = {
    ...data,
    ...(parsed || { executable: "", arguments: [] }),
    required_environment_files: data.required_environment_files?.filter((f) =>
      data.environment_files.includes(f),
    ),
  };
  const check = useQuery({
    queryKey: ["references", data.working_directory, data.environment_files],
    queryFn: ({ signal }) =>
      services.references(
        data.working_directory,
        data.environment_files.filter(Boolean),
        signal,
      ),
    enabled:
      step >= 2 &&
      !!data.working_directory &&
      data.environment_files.some(Boolean),
    staleTime: 0,
  });
  const warnings = conflicts(data, items, item?.id);
  if (
    item?.directory_missing &&
    item.working_directory === data.working_directory
  )
    warnings.push(
      "Working directory unavailable. Update it to restore access.",
    );
  if (check.error) warnings.push(check.error.message);
  for (const file of data.environment_files)
    if (check.data?.[file] === false) warnings.push(file + " is missing.");
  function move(n: number) {
    setStep(n);
    setProblem("");
  }
  function next() {
    if (
      step === 0 &&
      ((local && !data.working_directory) ||
        (data.working_directory && !data.working_directory.startsWith("/")))
    )
      return setProblem("Enter an absolute working directory.");
    if (step === 1) {
      if (!data.name.trim() || [...data.name.trim()].length > 80)
        return setProblem("Enter a service name of 1–80 characters.");
      if ([...data.description].length > 500)
        return setProblem("Use up to 500 characters for the description.");
      if (!advanced && line.trim() && !parsed)
        return setProblem(
          parse.error?.message || "Waiting for the command preview.",
        );
      if (!config.executable.trim() && (local || config.arguments.length))
        return setProblem("Enter a start command for this project.");
    }
    if (step === 2) {
      const issue = endpointProblem(data.endpoints);
      if (issue) return setProblem(issue);
      if (
        data.environment_files.some(
          (v) => !v || v.startsWith("/") || v.split("/").includes(".."),
        ) ||
        new Set(data.environment_files).size !== data.environment_files.length
      )
        return setProblem("Use unique relative file paths without traversal.");
      if (data.environment_files.length && !data.working_directory)
        return setProblem(
          "Set a working directory before adding environment references.",
        );
    }
    move(step + 1);
  }
  async function submit() {
    if (pending) return;
    setPending(true);
    try {
      await save(links.length ? { ...config, dependencies: links } : config);
    } catch (err) {
      if (err instanceof ApiError && err.fields) {
        const [key, message] = Object.entries(err.fields)[0];
        setStep(
          ["execution_mode", "working_directory"].includes(key)
            ? 0
            : /^(dependencies|endpoints|(required_)?environment_files|browser_url)/.test(
                  key,
                )
              ? 2
              : 1,
        );
        setProblem(message);
      } else
        setProblem(
          err instanceof Error ? err.message : "Could not save service.",
        );
    } finally {
      setPending(false);
    }
  }
  const chooseCommand = (cmd: string) => {
    setAdvanced(false);
    setLine(cmd);
    setProblem("");
  };
  const input = (
    <div>
      <label htmlFor="service-directory">Working directory</label>
      <div className="sp-row">
        <input
          id="service-directory"
          className="mono"
          placeholder="/home/user/projects/my-app"
          value={data.working_directory}
          onChange={(e) => directory(e.target.value)}
          onBlur={() => {
            if (data.working_directory && source !== data.working_directory)
              detect(data.working_directory);
          }}
        />
        <Button
          variant="outline"
          onClick={(e) => {
            e.preventDefault();
            browse(true);
          }}
        >
          <FolderOpen />
          Browse
        </Button>
      </div>
    </div>
  );
  return (
    <Modal
      title={item ? "Edit Service" : "Add Service"}
      close={close}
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
      <div className="sp-body" key={step} ref={body}>
        {step === 0 && (
          <>
            <div className="sp-field">Execution mode</div>
            <div className="mode-cards">
              {(item
                ? (["local", "external", "remote"] as const)
                : (["local", "external"] as const)
              ).map((mode) => (
                <button
                  key={mode}
                  aria-pressed={mode === data.execution_mode}
                  onClick={() => patch({ execution_mode: mode })}
                >
                  {mode === "local" ? (
                    <Terminal />
                  ) : mode === "remote" ? (
                    <Globe />
                  ) : (
                    <Network />
                  )}
                  <span>
                    <strong>
                      {mode === "local"
                        ? "Local Project"
                        : mode === "remote"
                          ? "Remote Service"
                          : "External Service"}
                    </strong>
                    <small>
                      {mode === "local"
                        ? "Configure a local start command."
                        : mode === "remote"
                          ? "Use the endpoint of a remote environment."
                          : "Managed by an IDE or terminal."}
                    </small>
                  </span>
                </button>
              ))}
              {!item && (
                <button aria-pressed={false} onClick={containers}>
                  <Container />
                  <span>
                    <strong>Docker Container</strong>
                    <small>Register existing local containers.</small>
                  </span>
                </button>
              )}
              {!item && (
                <button aria-pressed={false} onClick={remote}>
                  <Globe />
                  <span>
                    <strong>Remote Service</strong>
                    <small>Use an already deployed service.</small>
                  </span>
                </button>
              )}
            </div>
            {input}
            <div className="sp-row">
              <Button
                variant="outline"
                disabled={!data.working_directory || detection.isFetching}
                onClick={() => detect(data.working_directory)}
              >
                {detection.isFetching ? (
                  <LoaderCircle className="animate-spin" />
                ) : (
                  <ScanSearch />
                )}
                {detection.isFetching ? "Detecting…" : "Detect Project"}
              </Button>
              <small>
                {local
                  ? "Reads project metadata only. No commands are run."
                  : "Directory and start command are optional."}
              </small>
            </div>
            {found && (
              <div className="detection">
                <strong>
                  <Check />
                  {types[found.project_type]} project detected
                </strong>
                <p>
                  {[
                    found.module,
                    found.package_manager,
                    found.files.find((f) => /makefile/i.test(f)),
                    found.commands.length +
                      (found.commands.length === 1
                        ? " suggested command"
                        : " suggested commands"),
                    found.environment_files.length +
                      (found.environment_files.length === 1
                        ? " environment file"
                        : " environment files"),
                  ]
                    .filter(Boolean)
                    .join(" · ")}
                </p>
                <details>
                  <summary>Project metadata</summary>
                  <p>
                    {found.project_types.map((v) => types[v]).join(", ")} ·{" "}
                    {found.files.join(", ") || "No known project files"}
                  </p>
                </details>
                {found.warnings.map((w) => (
                  <p key={w}>{w}</p>
                ))}
              </div>
            )}
            {detection.error && source && (
              <p className="sp-warning">
                {detection.error.message}. You can configure the project
                manually.
              </p>
            )}
            {item?.directory_missing &&
              item.working_directory === data.working_directory && (
                <p className="sp-warning">
                  Working directory unavailable. Select its new location.
                </p>
              )}
          </>
        )}
        {step === 1 && (
          <>
            <div className="sp-pair">
              <label>
                Service name
                <input
                  value={data.name}
                  placeholder="Main API"
                  onChange={(e) => patch({ name: e.target.value })}
                />
              </label>
              <label>
                Tags
                <input
                  placeholder="backend, core"
                  value={tags}
                  onChange={(e) => setTags(e.target.value)}
                />
              </label>
            </div>
            <label>
              Description
              <textarea
                rows={2}
                value={data.description}
                placeholder="What does this service do?"
                onChange={(e) => patch({ description: e.target.value })}
              />
            </label>
            <div className="sp-pair">
              <label>
                Category
                <select
                  value={data.category}
                  onChange={(e) => patch({ category: e.target.value })}
                >
                  <Options values={categories} />
                </select>
              </label>
              <label>
                Project type
                <select
                  value={data.project_type}
                  onChange={(e) => patch({ project_type: e.target.value })}
                >
                  <Options values={types} />
                </select>
              </label>
            </div>
            <div className="sp-row justify-between">
              <strong>Start command{!local && " (optional)"}</strong>
              <div className="segmented">
                <button
                  aria-pressed={!advanced}
                  onClick={() => {
                    if (advanced) chooseCommand(command(data));
                  }}
                >
                  Simple
                </button>
                <button
                  aria-pressed={advanced}
                  disabled={!advanced && !!line.trim() && !parsed}
                  onClick={() => {
                    patch({
                      executable: config.executable,
                      arguments: config.arguments,
                    });
                    setAdvanced(true);
                  }}
                >
                  Advanced
                </button>
              </div>
            </div>
            {advanced ? (
              <>
                {input}
                <label>
                  Executable
                  <input
                    className="mono"
                    value={data.executable}
                    onChange={(e) => patch({ executable: e.target.value })}
                  />
                </label>
                <OrderedValues
                  label="Argument"
                  values={data.arguments}
                  set={(v) => patch({ arguments: v })}
                />
                <code>{command(data)}</code>
              </>
            ) : (
              <>
                <input
                  className="mono"
                  aria-label="Start command"
                  value={line}
                  onChange={(e) => chooseCommand(e.target.value)}
                  placeholder={local ? "make run dev" : "Managed externally"}
                />
                <div className="parse-preview" aria-busy={parse.isFetching}>
                  {parse.error && line.trim() ? (
                    <p role="alert" className="red">
                      {parse.error.message}
                    </p>
                  ) : (
                    <>
                      Executable
                      <code title={preview?.executable}>
                        {preview?.executable ?? "—"}
                      </code>
                      Arguments
                      <code title={previewArgs}>{previewArgs ?? "—"}</code>
                    </>
                  )}
                </div>
              </>
            )}
            {found && <Suggestions result={found} pick={chooseCommand} />}
            <label className="sp-check">
              <input
                type="checkbox"
                checked={data.enabled}
                onChange={(e) => patch({ enabled: e.target.checked })}
              />{" "}
              Enabled
            </label>
          </>
        )}
        {step === 2 && (
          <>
            {!item && (
              <details>
                <summary>Dependencies · {links.length}</summary>
                <Links initial={links} update={setLinks} />
              </details>
            )}
            <Endpoints
              values={data.endpoints}
              set={(endpoints) => patch({ endpoints })}
              ports={found?.ports || []}
            />
            <label>
              Browser URL
              <input
                placeholder="http://localhost:3000"
                className="mono"
                value={data.browser_url}
                onKeyDown={(e) => {
                  if (
                    e.key === "Tab" &&
                    !e.shiftKey &&
                    !e.ctrlKey &&
                    !e.altKey &&
                    !e.metaKey &&
                    !e.currentTarget.value
                  ) {
                    e.preventDefault();
                    patch({ browser_url: "http://localhost:" });
                  }
                }}
                onChange={(e) => patch({ browser_url: e.target.value })}
              />
            </label>
            <div>
              <strong>Environment files</strong>
              <p>
                Files are read again at every start. Later files override
                earlier ones. StackPilot saves only the paths.
              </p>
            </div>
            {found && found.environment_files.length > 0 && (
              <div className="chips">
                {found.environment_files.map((file) => (
                  <label key={file} className="sp-check mono">
                    <input
                      type="checkbox"
                      checked={data.environment_files.includes(file)}
                      onChange={(e) =>
                        patch({
                          environment_files: e.target.checked
                            ? [...data.environment_files, file]
                            : data.environment_files.filter((f) => f !== file),
                        })
                      }
                    />
                    {file}
                  </label>
                ))}
              </div>
            )}
            <OrderedValues
              label="File Reference"
              values={data.environment_files}
              status={check.data}
              set={(v) => patch({ environment_files: v })}
            />
            {data.environment_files.some(Boolean) && (
              <div className="chips">
                {data.environment_files.filter(Boolean).map((file) => (
                  <label key={file} className="sp-check">
                    <input
                      type="checkbox"
                      checked={
                        !!data.required_environment_files?.includes(file)
                      }
                      onChange={(e) =>
                        patch({
                          required_environment_files: [
                            ...(data.required_environment_files ?? []).filter(
                              (f) => f !== file,
                            ),
                            ...(e.target.checked ? [file] : []),
                          ],
                        })
                      }
                    />
                    Require {file}
                  </label>
                ))}
              </div>
            )}
          </>
        )}
        {step === 3 && (
          <>
            <div>
              <h2>{data.name}</h2>
              <p>
                {categories[data.category]} · {types[data.project_type]} ·{" "}
                {data.enabled ? "Enabled" : "Disabled"}
              </p>
            </div>
            <div className="review">
              {[
                [
                  "Dependencies",
                  links
                    .map(
                      (d) =>
                        items.find((n) => n.id === d.target_service_id)?.name,
                    )
                    .join(", ") ||
                    (item ? "Manage in Service Details" : "None"),
                ],
                ["Execution mode", modes[data.execution_mode]],
                ["Working directory", data.working_directory || "None"],
                ["Start command", command(config) || "Managed externally"],
                [
                  "Endpoints",
                  data.endpoints
                    .map(
                      (e) =>
                        e.name +
                        " · " +
                        mapping(e) +
                        (e.is_primary ? " (primary)" : ""),
                    )
                    .join("\n") || "No endpoints",
                ],
                ["Browser URL", data.browser_url || "None"],
                [
                  "Environment files",
                  data.environment_files.join("\n") || "None",
                ],
              ].map(([name, value]) => (
                <div key={name}>
                  <span>{name}</span>
                  <code>{value}</code>
                </div>
              ))}
            </div>
            <p>Saving stores configuration only. No process will start.</p>
          </>
        )}
        {step >= 2 &&
          warnings.map((w) => (
            <p className="sp-warning" key={w}>
              <TriangleAlert />
              {w}
            </p>
          ))}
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
          onClick={close}
        >
          Cancel
        </Button>
        {step > 0 && (
          <Button
            variant="outline"
            disabled={pending}
            onClick={() => move(step - 1)}
          >
            Back
          </Button>
        )}
        {step < 3 ? (
          <Button
            onClick={next}
            disabled={
              step === 1 && !advanced && !!line.trim() && parse.isFetching
            }
          >
            Next <ArrowRight />
          </Button>
        ) : (
          <Button disabled={pending} onClick={submit}>
            {pending ? <LoaderCircle className="animate-spin" /> : <Check />}
            Save Service
          </Button>
        )}
      </footer>
      {browsing && (
        <DirectoryBrowser
          root={workspace.root_directory}
          close={() => browse(false)}
          select={(path) => {
            browse(false);
            directory(path);
            detect(path);
          }}
        />
      )}
    </Modal>
  );
}
