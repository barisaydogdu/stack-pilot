import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Copy, Download } from "lucide-react";
import { Button } from "../../components/ui/button";
import { request } from "../../services/api";
import { Modal, useCopy } from "../services/common";
import "../services/services.css";

type Export = { filename: string; content: string; warnings: string[] };
export function ExportDialog({
  path,
  withoutRoot,
  close,
}: {
  path: string;
  withoutRoot?: boolean;
  close: () => void;
}) {
  const [hidden, hide] = useState(false);
  const { data, error } = useQuery({
    queryKey: ["export", path, hidden],
    queryFn: () =>
      request<Export>(path + (hidden ? "?remote=placeholder" : "")),
    gcTime: 0,
    staleTime: 0,
    retry: false,
  });
  const copy = useCopy();
  function download() {
    const url = URL.createObjectURL(
      new Blob([data!.content], { type: "application/yaml" }),
    );
    const link = document.createElement("a");
    link.href = url;
    link.download = data!.filename;
    link.click();
    URL.revokeObjectURL(url);
  }
  return (
    <Modal title="Export configuration" close={close}>
      <div className="sp-body">
        <p>
          Review the document before sharing it. It contains configuration, not
          secret values, process state, command approvals or container
          permissions.
        </p>
        {withoutRoot && (
          <p className="sp-warning">
            No workspace root is set. Choose a common root in Edit Workspace
            before exporting to keep relative paths, or select local project
            folders during import.
          </p>
        )}
        {error && (
          <p className="red" role="alert">
            {error.message}
          </p>
        )}
        {data?.warnings.map((w) => (
          <p className="sp-warning" key={w}>
            {w}
          </p>
        ))}
        {(hidden || data?.content.includes("\nremote_environments:")) && (
          <label className="sp-check">
            <input
              type="checkbox"
              checked={hidden}
              onChange={(e) => hide(e.target.checked)}
            />
            Replace remote host names with placeholders
          </label>
        )}
        {data && (
          <textarea
            readOnly
            className="mono"
            rows={16}
            aria-label={data.filename}
            value={data.content}
          />
        )}
      </div>
      <footer>
        <Button
          variant="outline"
          disabled={!data}
          onClick={() => copy(data!.content)}
        >
          <Copy />
          Copy
        </Button>
        <Button disabled={!data} onClick={download}>
          <Download />
          Download
        </Button>
      </footer>
    </Modal>
  );
}
