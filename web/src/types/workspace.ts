export type Fields = {
  name: string;
  description: string;
  root_directory: string;
  icon: string;
  color: string;
  is_pinned: boolean;
};
export type Workspace = Fields & {
  id: string;
  service_count: number;
  created_at: string;
  updated_at: string;
  last_opened_at: string | null;
};
export type Health = { status: "ok"; os: string; version: string };
export type View = "grid" | "list";
export type Theme = "dark" | "light" | "system";
