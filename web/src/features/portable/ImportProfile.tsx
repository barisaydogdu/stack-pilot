import { useState } from "react";
import { Button } from "../../components/ui/button";
import { request } from "../../services/api";
import { Modal } from "../services/common";
import { Document, Findings, type Report } from "./Report";

export function ImportProfile({
  workspace,
  done,
  close,
}: {
  workspace: string;
  done: () => void;
  close: () => void;
}) {
  const [content, setContent] = useState("");
  const [report, setReport] = useState<Report>();
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  async function send(preview: boolean) {
    setBusy(true);
    setProblem("");
    try {
      const result = await request<Report>(
        "workspaces/" + workspace + "/profiles/import",
        "POST",
        { content, preview },
      );
      if (preview) setReport(result);
      else done();
    } catch (e) {
      setProblem((e as Error).message);
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Import profile" close={close} busy={busy}>
      <div className="sp-body">
        <p>
          Services are matched by their portable keys. Importing does not start
          anything.
        </p>
        <Document
          busy={busy}
          value={content}
          change={(text) => {
            setContent(text);
            setReport(undefined);
          }}
        />
        {report && <Findings report={report} />}
        {report?.valid && (
          <p>
            Ready to import <strong>{report.name}</strong> with{" "}
            {report.profiles[0].roots.length} roots.
          </p>
        )}
        {problem && (
          <p className="red" role="alert">
            {problem}
          </p>
        )}
      </div>
      <footer>
        <Button variant="outline" disabled={busy} onClick={close}>
          Cancel
        </Button>
        {report?.valid ? (
          <Button disabled={busy} onClick={() => send(false)}>
            Import Profile
          </Button>
        ) : (
          <Button disabled={busy || !content.trim()} onClick={() => send(true)}>
            Review
          </Button>
        )}
      </footer>
    </Modal>
  );
}
