import { useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { Eye, Play, RotateCw, Settings2, Square } from "lucide-react";
import { Button } from "../../components/ui/button";
import { useActions } from "../workspaces/actions";
import { profiles, useProfiles, type Action } from "./api";
import { Transition } from "./Transition";
import "./profiles.css";

const state = {
  "": "",
  applied: "Applied",
  applying: "Applying",
  partial: "Partly applied",
};
export function ProfileBar({ workspace }: { workspace: string }) {
  const { data, refetch } = useProfiles(workspace);
  const { notify } = useActions();
  const navigate = useNavigate();
  const [action, act] = useState<Action>();
  if (!data?.profiles.length) return null;
  const selected = data.selected_profile_id;
  const applied = data.applied_profile_id;
  const current = data.profiles.find((p) => p.id === applied);
  const active = selected === applied && !!selected;
  async function choose(id: string) {
    try {
      await profiles.select(workspace, id);
    } catch (e) {
      notify((e as Error).message);
    }
    await refetch();
  }
  // Switching between profiles changes running services, so it always goes
  // through the transition preview.
  const start: Action = !selected || (applied && !active) ? "apply" : "start";
  return (
    <div className="profile-bar" role="group" aria-label="Development profile">
      <select
        aria-label="Selected profile"
        value={selected}
        onChange={(e) => void choose(e.target.value)}
      >
        <option value="">Base workspace</option>
        {data.profiles.map((p) => (
          <option key={p.id} value={p.id}>
            {p.name}
          </option>
        ))}
      </select>
      <small
        className={"applied " + data.applied_state}
        title="The configuration used for new launches"
      >
        {active
          ? state[data.applied_state]
          : "Applied: " + (current?.name ?? "Base workspace")}
      </small>
      {selected && (
        <Button
          size="icon"
          variant="ghost"
          title="Start profile"
          aria-label="Start profile"
          onClick={() => act(start)}
        >
          <Play />
        </Button>
      )}
      {active && (
        <>
          <Button
            size="icon"
            variant="ghost"
            title="Stop profile"
            aria-label="Stop profile"
            onClick={() => act("stop")}
          >
            <Square />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            title="Restart profile"
            aria-label="Restart profile"
            onClick={() => act("restart")}
          >
            <RotateCw />
          </Button>
        </>
      )}
      <Button
        size="icon"
        variant="ghost"
        title="Preview and apply"
        aria-label="Preview profile changes"
        onClick={() => act("apply")}
      >
        <Eye />
      </Button>
      <Button size="icon" variant="ghost" asChild>
        <Link
          to={"/workspaces/" + workspace + "/profiles"}
          title="Manage profiles"
          aria-label="Manage profiles"
        >
          <Settings2 />
        </Link>
      </Button>
      {action && (
        <Transition
          workspace={workspace}
          id={selected}
          action={action}
          edit={
            selected
              ? () => {
                  act(undefined);
                  navigate("/workspaces/" + workspace + "/profiles", {
                    state: { edit: selected },
                  });
                }
              : undefined
          }
          close={() => act(undefined)}
        />
      )}
    </div>
  );
}
