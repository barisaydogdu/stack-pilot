import { useState } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import { Check, LoaderCircle, X, Trash2 } from "lucide-react";
import { useForm } from "react-hook-form";
import { zodResolver } from "@hookform/resolvers/zod";
import { z } from "zod";
import { useMatch, useNavigate } from "react-router-dom";
import type { Fields, Workspace } from "../../types/workspace";
import { Button } from "../../components/ui/button";
import { api, ApiError } from "../../services/api";
import { icons, type DialogState, WorkspaceIcon, useActions } from "./actions";
import { useDeleteWorkspace, useWorkspaceMutation } from "./queries";

const schema = z.object({
  name: z
    .string()
    .trim()
    .min(1, "Workspace name is required")
    .refine((s) => [...s].length <= 80, "Use up to 80 characters"),
  description: z
    .string()
    .refine((s) => [...s].length <= 500, "Use up to 500 characters"),
  root_directory: z.string(),
  icon: z.string(),
  color: z.string(),
  is_pinned: z.boolean(),
});
const palette = [
  "#818CF8",
  "#AC89FA",
  "#F174B5",
  "#F87171",
  "#F5AC54",
  "#4DCE96",
  "#40C6D9",
  "#60A5FA",
];
const empty: Fields = {
  name: "",
  description: "",
  root_directory: "",
  icon: "layers",
  color: palette[0],
  is_pinned: false,
};
type Close = { close: () => void; busy: (state: boolean) => void };

function WorkspaceForm({ item, close, busy }: Close & { item?: Workspace }) {
  const {
    register,
    handleSubmit,
    setValue,
    watch,
    setError,
    formState: { errors, dirtyFields, isSubmitting },
  } = useForm<Fields>({
    resolver: zodResolver(schema),
    defaultValues: item || empty,
  });
  const data = watch();
  const { notify } = useActions();
  const navigate = useNavigate();
  const save = useWorkspaceMutation((input: Fields) => {
    if (!item) return api.create(input);
    const patch = Object.fromEntries(
      Object.entries(input).filter(([key]) => dirtyFields[key as keyof Fields]),
    );
    return api.update(item.id, patch);
  });
  const submit = handleSubmit(async (values) => {
    if (item && !Object.keys(dirtyFields).length) {
      close();
      return;
    }
    busy(true);
    try {
      const result = await save.mutateAsync(values);
      notify(item ? "Workspace updated" : "Workspace created");
      close();
      if (!item && result) navigate("/workspaces/" + result.id);
    } catch (error) {
      if (error instanceof ApiError && error.fields) {
        for (const [name, message] of Object.entries(error.fields))
          setError(name as keyof Fields, { message }, { shouldFocus: true });
      } else
        setError("root", {
          message: "Unable to save. Check your backend connection.",
        });
    } finally {
      busy(false);
    }
  });
  return (
    <form onSubmit={submit} noValidate>
      <div className="preview">
        <WorkspaceIcon item={data} />
        <strong className="truncate">
          {data.name.trim() || "My Workspace"}
        </strong>
      </div>
      <label>
        Workspace Name <span className="required">*</span>
        <input
          required
          placeholder="My Workspace"
          {...register("name")}
          aria-invalid={!!errors.name}
        />
      </label>
      <ErrorText message={errors.name?.message} />
      <label>
        Description <span>(optional)</span>
        <textarea
          rows={2}
          placeholder="Local development environment"
          {...register("description")}
        />
      </label>
      <ErrorText message={errors.description?.message} />
      <label>
        Root Directory <span>(optional)</span>
        <input
          className="mono"
          placeholder="/home/user/projects/my-workspace"
          {...register("root_directory")}
        />
      </label>
      <ErrorText message={errors.root_directory?.message} />
      <fieldset>
        <legend>Workspace Icon</legend>
        <div className="choices">
          {Object.entries(icons).map(([name, Icon]) => (
            <button
              type="button"
              key={name}
              aria-label={name}
              title={name}
              aria-pressed={data.icon === name}
              onClick={() => setValue("icon", name, { shouldDirty: true })}
            >
              <Icon size={18} />
            </button>
          ))}
        </div>
      </fieldset>
      <ErrorText message={errors.icon?.message} />
      <fieldset>
        <legend>Workspace Color</legend>
        <div className="choices colors">
          {palette.map((color) => (
            <button
              type="button"
              key={color}
              aria-label={color}
              title={color}
              aria-pressed={data.color === color}
              onClick={() => setValue("color", color, { shouldDirty: true })}
            >
              <span style={{ background: color }}>
                {color === data.color && <Check size={14} />}
              </span>
            </button>
          ))}
        </div>
      </fieldset>
      <ErrorText message={errors.color?.message} />
      <label className="pin-check">
        <input type="checkbox" {...register("is_pinned")} /> Pin Workspace
      </label>
      <ErrorText message={errors.root?.message} />
      <footer>
        <Button
          type="button"
          variant="outline"
          disabled={isSubmitting}
          onClick={close}
        >
          Cancel
        </Button>
        <Button disabled={isSubmitting}>
          {isSubmitting && <LoaderCircle className="animate-spin" />}
          {item ? "Save Changes" : "Create Workspace"}
        </Button>
      </footer>
    </form>
  );
}
function ErrorText({ message }: { message?: string }) {
  return message ? (
    <p className="red" role="alert">
      {message}
    </p>
  ) : null;
}

function ConfirmDialog({ item, busy, close }: Close & { item: Workspace }) {
  const [stop, setStop] = useState(false);
  const remove = useDeleteWorkspace(stop);
  const navigate = useNavigate();
  const match = useMatch("/workspaces/:id");
  const { notify } = useActions();
  function confirm() {
    busy(true);
    remove.mutate(item.id, {
      onSuccess: () => {
        if (match?.params.id === item.id)
          navigate("/workspaces", { replace: true });
        close();
        notify("Workspace deleted");
      },
      onError: (e) => {
        if (e instanceof ApiError && e.status === 409) setStop(true);
      },
      onSettled: () => busy(false),
    });
  }
  return (
    <>
      <Dialog.Description>
        Deleting this workspace will remove its configuration from StackPilot.
        Your local project files will not be deleted.
      </Dialog.Description>
      <ErrorText message={remove.error?.message} />
      <footer>
        <Button variant="outline" disabled={remove.isPending} onClick={close}>
          Cancel
        </Button>
        <Button
          variant="destructive"
          onClick={confirm}
          disabled={remove.isPending}
        >
          <Trash2 />
          {stop ? "Stop All and Delete" : "Delete Workspace"}
        </Button>
      </footer>
    </>
  );
}

export default function WorkspaceDialog({
  state,
  close,
}: {
  state: DialogState;
  close: () => void;
}) {
  const [pending, busy] = useState(false);
  const deleting = state.kind === "delete";
  return (
    <Dialog.Root
      open
      onOpenChange={(open) => {
        if (!open && !pending) close();
      }}
    >
      <Dialog.Portal>
        <Dialog.Overlay className="overlay" />
        <Dialog.Content
          className="dialog"
          onOpenAutoFocus={(e) => {
            const input = (e.target as HTMLElement).querySelector("input");
            if (input) {
              e.preventDefault();
              input.focus();
            }
          }}
        >
          <Dialog.Title>
            {deleting
              ? "Delete “" + state.workspace.name + "”?"
              : state.kind === "create"
                ? "New Workspace"
                : "Edit Workspace"}
          </Dialog.Title>
          {!deleting && (
            <Dialog.Description className="sr-only">
              Configure your workspace details and appearance.
            </Dialog.Description>
          )}
          {deleting ? (
            <ConfirmDialog item={state.workspace} busy={busy} close={close} />
          ) : (
            <WorkspaceForm
              item={state.kind === "edit" ? state.workspace : undefined}
              close={close}
              busy={busy}
            />
          )}
          <Dialog.Close asChild>
            <Button
              className="close"
              size="icon"
              variant="ghost"
              aria-label="Close"
              disabled={pending}
            >
              <X />
            </Button>
          </Dialog.Close>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
