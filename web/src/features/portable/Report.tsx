export type Report = {
  valid: boolean;
  workspace_id?: string;
  name: string;
  services: {
    key: string;
    name: string;
    execution_mode: string;
    category: string;
    executable: string;
    arguments: string[];
    directory: string;
    resolved_directory: string;
    environment_files: string[];
    variables: string[];
    dependencies: string[];
    container?: { name: string; image: string };
    needs?: "directory" | "container";
  }[];
  remote_endpoints: {
    environment: string;
    service: string;
    name: string;
    protocol: string;
    host: string;
    port: number;
    network_access: string;
    auth_type?: string;
    placeholder: boolean;
  }[];
  profiles: { name: string; roots: string[]; excluded: string[] }[];
  secrets: string[];
  missing: { path: string; message: string }[];
  warnings: string[];
  errors: { path: string; message: string }[];
};

export function Findings({ report }: { report: Report }) {
  return (
    <>
      {report.errors.map((e, i) => (
        <p className="sp-warning blocking" role="alert" key={i}>
          <span>
            <code>{e.path}</code> {e.message}
          </span>
        </p>
      ))}
      {report.warnings.map((w) => (
        <p className="sp-warning" key={w}>
          {w}
        </p>
      ))}
      {report.missing.length > 0 && (
        <details open>
          <summary>Needs your input · {report.missing.length}</summary>
          {report.missing.map((m, i) => (
            <p key={i}>
              <code>{m.path}</code> {m.message}
            </p>
          ))}
        </details>
      )}
    </>
  );
}
export function Document({
  value,
  change,
}: {
  value: string;
  change: (text: string) => void;
}) {
  return (
    <>
      <label>
        Document
        <textarea
          className="mono"
          rows={12}
          spellCheck={false}
          placeholder={"version: 1\nworkspace:\n  name: Storefront"}
          value={value}
          onChange={(e) => change(e.target.value)}
        />
      </label>
      <label>
        Open a file
        <input
          type="file"
          accept=".yaml,.yml"
          onChange={async (e) => {
            const file = e.target.files?.[0];
            // The server reports the exact limit for a larger paste.
            if (file && file.size <= 512 * 1024) change(await file.text());
          }}
        />
      </label>
    </>
  );
}
