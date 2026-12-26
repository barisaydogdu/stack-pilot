import { runtime } from "../services/runtime";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../services/api";
import type { Workspace } from "../../types/workspace";

const keys = {
  lists: ["workspaces", "list"],
  detail: (id: string) => ["workspaces", "detail", id],
  list: (search: string, sort: string) => ["workspaces", "list", search, sort],
};
export function useWorkspaces(search = "", sort = "recent") {
  return useQuery({
    queryKey: keys.list(search, sort),
    queryFn: ({ signal }) => api.list(search, sort, signal),
    refetchInterval: (query) => (query.state.status === "error" ? 5000 : false),
  });
}
export function useWorkspace(id: string) {
  return useQuery({
    queryKey: keys.detail(id),
    queryFn: ({ signal }) => api.get(id, signal),
    enabled: !!id,
    gcTime: 0,
  });
}
export function useWorkspaceMutation<T>(
  mutationFn: (input: T) => Promise<Workspace>,
) {
  const client = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: (workspace) => {
      client.setQueryData(keys.detail(workspace.id), workspace);
      void client.invalidateQueries({ queryKey: keys.lists });
    },
  });
}
export function useDeleteWorkspace(stop = false) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (id: string) => {
      if (stop) await runtime.bulk(id, "stop");
      return api.remove(id);
    },
    onSuccess: (_, id) => {
      // An open detail is discarded on unmount after navigation.
      client.removeQueries({ queryKey: keys.detail(id), type: "inactive" });
      void client.invalidateQueries({ queryKey: keys.lists });
    },
  });
}
export function useHealth() {
  return useQuery({
    queryKey: ["health"],
    queryFn: ({ signal }) => api.health(signal),
    refetchInterval: 5000,
    retry: false,
    networkMode: "always",
  });
}
