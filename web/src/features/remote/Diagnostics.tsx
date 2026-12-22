import { failing, states, type Result } from "./api";

export const tone = (state = "unknown") =>
  state === "available"
    ? "healthy"
    : failing(state)
      ? "failed"
      : ["degraded", "checking", "not_approved"].includes(state)
        ? "checking"
        : "unknown";
export function State({ value }: { value?: Result }) {
  const state = value?.availability ?? "unknown";
  return (
    <span className={"flow-" + tone(state)} title={value?.error}>
      {states[state] ?? state}
    </span>
  );
}
export const checkedAt = (r?: Result) =>
  r && Date.parse(r.checked_at) > 0
    ? new Date(r.checked_at).toLocaleTimeString()
    : "";

export function Diagnostics({ result: r }: { result: Result }) {
  const checked = checkedAt(r);
  const rows = [
    ["Connection", states[r.availability ?? "unknown"]],
    [
      "DNS",
      { resolved: "Resolved", failed: "Failed", not_needed: "Not needed" }[
        r.dns ?? ""
      ],
    ],
    ["TLS", { verified: "Verified", failed: "Not verified" }[r.tls ?? ""]],
    ["HTTP status", r.http_status || undefined],
    ["Response time", checked && r.duration_ms.toFixed(0) + " ms"],
    ["Last check", checked],
  ].filter(([, v]) => v);
  return (
    <div className="diagnostics" role="status" aria-label="Connection result">
      <div className="review">
        {rows.map(([k, v]) => (
          <div key={k}>
            <span>{k}</span>
            {v}
          </div>
        ))}
      </div>
      {r.error && <p className="red">{r.error}</p>}
      {r.advice && <p>{r.advice}</p>}
    </div>
  );
}
