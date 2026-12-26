import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { ArrowLeft } from "lucide-react";

export function Card({
  label,
  value,
  note,
  alert,
}: {
  label: string;
  value: string | number;
  note?: string;
  alert?: boolean;
}) {
  return (
    <div className="metric-card">
      <span>{label}</span>
      <strong className={alert ? "red" : ""}>{value}</strong>
      {note && <small>{note}</small>}
    </div>
  );
}

export function PageTitle({
  workspace,
  name,
  title,
  children,
}: {
  workspace: string;
  name?: string;
  title: string;
  children?: ReactNode;
}) {
  return (
    <div className="page-head">
      <div className="sp-row">
        {workspace && (
          <Link
            className="accent"
            title="Back to overview"
            to={"/workspaces/" + workspace}
          >
            <ArrowLeft />
          </Link>
        )}
        <h1>{workspace ? (name ?? "Workspace") + " " + title : title}</h1>
      </div>
      {children}
    </div>
  );
}
