import { useState, useEffect, type ReactNode } from "react";
import { LockKeyhole } from "lucide-react";
import { Button } from "../components/ui/button";
import { useQueryClient } from "@tanstack/react-query";
export function Unlock({ children }: { children: ReactNode }) {
  const [locked, setLocked] = useState(
    !sessionStorage.getItem("stackpilot-token"),
  );
  const [error, setError] = useState("");
  const client = useQueryClient();
  useEffect(() => {
    function lock() {
      sessionStorage.removeItem("stackpilot-token");
      setLocked(true);
      setError("Check the token and try again.");
    }
    window.addEventListener("stackpilot-locked", lock);
    return () => window.removeEventListener("stackpilot-locked", lock);
  }, []);
  if (!locked) return children;
  return (
    <main className="grid min-h-screen place-items-center">
      <form
        className="grid w-full max-w-md gap-4 rounded-xl border border-[var(--border)] bg-[var(--surface)] p-7"
        onSubmit={async (e) => {
          e.preventDefault();
          const token = String(
            new FormData(e.currentTarget).get("token"),
          ).trim();
          try {
            const res = await fetch("/api/v1/workspaces", {
              headers: { Authorization: "Bearer " + token },
              redirect: "error",
            });
            if (!res.ok) {
              setError(
                res.status === 401
                  ? "Check the token and try again."
                  : "Backend unavailable",
              );
              return;
            }
            client.clear();
            sessionStorage.setItem("stackpilot-token", token);
            setLocked(false);
          } catch {
            setError("Backend unavailable");
          }
        }}
      >
        <LockKeyhole className="text-[var(--active)]" />
        <h1>Unlock StackPilot</h1>
        <p>
          Paste your local API token to allow this tab to manage projects and
          run commands. Read it from your terminal with
        </p>
        <code className="select-all break-all rounded bg-[var(--bg)] p-3 text-xs">
          {'cat "${XDG_CONFIG_HOME:-$HOME/.config}/stackpilot/api-token"'}
        </code>
        <label>
          Local API token
          <input
            className="mt-2 w-full rounded border border-[var(--line)] p-2"
            required
            type="password"
            name="token"
            autoComplete="off"
          />
        </label>
        {error && (
          <p role="alert" className="red">
            {error}
          </p>
        )}
        <Button>Unlock</Button>
      </form>
    </main>
  );
}
