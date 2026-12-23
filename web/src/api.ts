import { key } from "./session";

// Typed fetch layer for the loadout API. Server state lives entirely in
// TanStack Query — no client store needed.

export type Agent = {
  id: string;
  name: string;
  installed: boolean;
  home: string;
};

/** An item left out because its files in the store are missing or can't be used. */
export type BrokenItem = {
  artifact: string;
  kind: string;
  reason: string;
  /** Copies agents still use; unsure says why loadout can't tell what is its part. */
  active: { agent: string; path: string; edited?: boolean; unsure?: string }[];
};

/** One thing a change lets run ("runs"), loosens ("allows"), stops protecting ("removes") or sets. Values of secrets are never in it. */
export type ReviewNotice = {
  artifact: string;
  kind: string;
  agents?: string[];
  does: "runs" | "allows" | "removes" | "sets";
  what: string;
  /** Where a script that is only named in `what` can be read. */
  read?: string;
  /** Applies only when the person also chooses to replace something of theirs. */
  onlyIfReplaced?: boolean;
};

export type Overview = {
  store: { name: string; root: string; artifacts: number };
  agents: Agent[];
  pending: number;
  conflicts: number;
  states: Record<string, number>;
  broken: BrokenItem[];
};

export type StatusRow = {
  artifact: string;
  kind: string;
  agent: string;
  state: string;
};

export type StatusResponse = {
  rows: StatusRow[];
  skips: { agent: string; reason: string }[];
  broken: BrokenItem[];
};

export type Artifact = {
  id: string;
  kind: string;
  path: string;
  origin?: string;
  targets?: string[];
  tags?: string[];
};

export type ArtifactDetail = { artifact: Artifact; files: Record<string, string> };

export type Change = {
  op: string;
  agent: string;
  artifact: string;
  relPath: string;
  /** Settings on disk this write would change. Names only — values can be secrets. */
  changedKeys?: string[];
  /** Why a file was left alone at apply time (only on `held` entries). */
  reason?: string;
};
/** `held`: files left alone because they changed after the plan was made. */
export type SyncResult = { applied: number; held?: Change[] };
export type SyncPlan = { token: string; changes: Change[]; conflicts: Change[]; broken: BrokenItem[]; review: ReviewNotice[] };

export type Diff = { agent: string; artifact: string; relPath: string; diff: string; held?: boolean; shared?: boolean };

export type Source = { name: string; url: string; ref?: string; commit: string; subdir?: string };
export type SourceCheck = { name: string; pinned: string; remote: string; hasUpdate: boolean; error?: string };
/** A skill name several folders of a source share: neither is imported or updated. */
export type AmbiguousSkill = { name: string; paths: string[] };
/** A skill of a source that can't be used: it leaves out only itself. */
export type LeftOut = { kind: string; name: string; reason: string; problem: string };
/** A skill of yours whose version in the source can't be used: your copy stays. */
export type BrokenUpstream = { kind: string; name: string; id: string; state: string; problem: string };
export type SourceAddResult = {
  ref: Source;
  added: string[];
  skipped: string[];
  ambiguous: AmbiguousSkill[];
  leftOut: LeftOut[];
  review: ReviewNotice[];
};

export type SourceUpdatePlan = {
  source: string;
  from: string;
  to: string;
  upToDate: boolean;
  log: string[];
  changed: string[];
  added: string[];
  locallyEdited: string[];
  conflicts: string[];
  ownedElsewhere: string[];
  legacyBaseline: string[];
  removed: string[];
  ambiguous: AmbiguousSkill[];
  leftOut: LeftOut[];
  items: BrokenUpstream[];
  review: ReviewNotice[];
};
export type SourceUpdatePlanResponse = { plans: SourceUpdatePlan[]; token: string };

export type WizardOption = { value: string; label: string };
export type WizardQuestion = {
  id: string;
  prompt: string;
  type: "select" | "multi" | "text" | "bool" | "list";
  options?: WizardOption[];
  default?: unknown;
  /** Name question whose default gets the namespace prefix prepended (an explicit rename wins verbatim). */
  namespaced?: boolean;
};
export type WizardSection = { id: string; title: string; questions: WizardQuestion[] };
export type WizardSchema = {
  sections: WizardSection[];
  namespacePrefixQuestionId: string;
  reservedCommandNames: string[];
};
export type Answers = Record<string, unknown>;

export type MCPSpec = {
  transport: "stdio" | "http" | "sse";
  command?: string;
  args?: string[];
  env?: Record<string, string>;
  url?: string;
  headers?: Record<string, string>;
  scope: "user" | "project";
};
export type MCPServer = {
  id: string;
  path: string;
  origin: string;
  spec?: MCPSpec;
  error?: string;
};
export type UnmanagedMCP = {
  agent: string;
  name: string;
  storeName: string;
  spec: MCPSpec;
  file: string;
  maskedKeys?: string[];
};

export type LibraryEntry = { id: string; text: string; createdAt: string };
export type LibraryGroup = { name: string; entryIds: string[]; createdAt: string };

export type BundleMeta = { name: string; createdBy: string; createdAt: string; artifacts: number };
export type BundleImportPlan = {
  token: string;
  meta: BundleMeta;
  new: Artifact[];
  conflicts: Artifact[];
  identical: string[];
  sources: Source[];
  warnings: string[];
  review: ReviewNotice[];
};
export type BundleImportResult = { applied: string[]; sourcesAdded: number };

export type ExportSelection = {
  artifactIds: string[];
  profileNames: string[];
  libraryEntryIds: string[];
  sources: boolean;
};

async function handleResponse<T>(res: Response): Promise<T> {
  if (!res.ok) {
    let message = `${res.status}`;
    try {
      const body = (await res.json()) as { error?: string };
      if (body.error) message = body.error;
    } catch {
      /* keep status text */
    }
    throw new Error(message);
  }
  return res.json() as Promise<T>;
}

// Every call goes through here: the key is a header, never part of an address.
function send(path: string, init: RequestInit = {}): Promise<Response> {
  return fetch(path, { ...init, headers: { ...init.headers, Authorization: `Bearer ${key()}` } });
}

const json = { "Content-Type": "application/json" };

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  return handleResponse<T>(await send(path, { headers: json, ...init }));
}

// Without the JSON header — the browser must set its own multipart boundary
// in Content-Type for a FormData body.
async function requestUpload<T>(path: string, form: FormData): Promise<T> {
  return handleResponse<T>(await send(path, { method: "POST", body: form }));
}

// For endpoints that stream a file back instead of JSON.
async function requestBlob(path: string, init?: RequestInit): Promise<Blob> {
  const res = await send(path, { headers: json, ...init });
  return res.ok ? res.blob() : handleResponse<Blob>(res);
}

export const api = {
  overview: () => request<Overview>("/api/overview"),
  status: () => request<StatusResponse>("/api/status"),
  artifacts: () => request<Artifact[]>("/api/artifacts"),
  artifact: (id: string) => request<ArtifactDetail>(`/api/artifacts/${id}`),
  diff: (params: { artifact?: string; agent?: string }) => {
    const q = new URLSearchParams();
    if (params.artifact) q.set("artifact", params.artifact);
    if (params.agent) q.set("agent", params.agent);
    return request<Diff[]>(`/api/diff?${q}`);
  },
  syncPlan: () => request<SyncPlan>("/api/sync/plan", { method: "POST", body: "{}" }),
  syncApply: (token: string, overwriteConflicts = false) =>
    request<SyncResult>("/api/sync/apply", {
      method: "POST",
      body: JSON.stringify({ token, overwriteConflicts }),
    }),
  sources: () => request<Source[]>("/api/sources"),
  sourcesAdd: (input: { name?: string; url: string; ref?: string; subdir?: string }) =>
    request<SourceAddResult>("/api/sources/add", { method: "POST", body: JSON.stringify(input) }),
  sourcesCheck: () => request<SourceCheck[]>("/api/sources/check", { method: "POST", body: "{}" }),
  sourcesUpdatePlan: () =>
    request<SourceUpdatePlanResponse>("/api/sources/update/plan", { method: "POST", body: "{}" }),
  sourcesUpdateApply: (token: string, forceDiscard: boolean) =>
    request<{ applied: number }>("/api/sources/update/apply", {
      method: "POST",
      body: JSON.stringify({ token, forceDiscard }),
    }),
  wizardSchema: () => request<WizardSchema>("/api/wizard/schema"),
  wizardPresets: () => request<string[]>("/api/wizard/presets"),
  wizardPlan: (answers: Answers, preset?: string) =>
    request<{ create: string[]; skip: string[]; warnings: string[] }>("/api/wizard/plan", {
      method: "POST",
      body: JSON.stringify({ answers, preset }),
    }),
  wizardGenerate: (answers: Answers, preset?: string) =>
    request<{ created: string[]; skipped: string[] }>("/api/wizard/generate", {
      method: "POST",
      body: JSON.stringify({ answers, preset }),
    }),
  profiles: () => request<string[]>("/api/profiles"),
  profile: (name: string) => request<Answers>(`/api/profiles/${name}`),
  saveProfile: (name: string, answers: Answers) =>
    request<{ name: string }>("/api/profiles", {
      method: "POST",
      body: JSON.stringify({ name, answers }),
    }),
  deleteProfile: (name: string) =>
    request<{ removed: boolean }>(`/api/profiles/${name}`, { method: "DELETE" }),
  mcpList: () => request<MCPServer[]>("/api/mcp"),
  mcpCreate: (input: { name: string } & Partial<MCPSpec>) =>
    request<{ id: string; path: string }>("/api/mcp", {
      method: "POST",
      body: JSON.stringify(input),
    }),
  mcpAgents: () => request<UnmanagedMCP[]>("/api/mcp/agents"),
  mcpAdopt: (agent: string, name: string) =>
    request<{ id: string; path: string; maskedKeys?: string[] }>("/api/mcp/adopt", {
      method: "POST",
      body: JSON.stringify({ agent, name }),
    }),
  libraryInstructions: () => request<LibraryEntry[]>("/api/library/instructions"),
  libraryAdd: (text: string) =>
    request<LibraryEntry>("/api/library/instructions", {
      method: "POST",
      body: JSON.stringify({ text }),
    }),
  libraryRemove: (id: string) =>
    request<{ removed: boolean }>(`/api/library/instructions/${id}`, { method: "DELETE" }),
  libraryGroups: () => request<LibraryGroup[]>("/api/library/groups"),
  libraryGroupSave: (name: string, entryIds: string[]) =>
    request<LibraryGroup>("/api/library/groups", {
      method: "POST",
      body: JSON.stringify({ name, entryIds }),
    }),
  libraryGroupRemove: (name: string) =>
    request<{ removed: boolean }>(`/api/library/groups/${name}`, { method: "DELETE" }),
  bundleExportSelected: (sel: ExportSelection) =>
    requestBlob("/api/bundle/export", { method: "POST", body: JSON.stringify(sel) }),
  bundleExportFlat: (sel: ExportSelection) =>
    request<{ yaml: string }>("/api/bundle/export/flat", { method: "POST", body: JSON.stringify(sel) }),
  bundleImportPlan: (file: File) => {
    const form = new FormData();
    form.set("bundle", file);
    return requestUpload<BundleImportPlan>("/api/bundle/import/plan", form);
  },
  bundleImportPlanYAML: (yaml: string) =>
    request<BundleImportPlan>("/api/bundle/import/plan", {
      method: "POST",
      body: JSON.stringify({ yaml }),
    }),
  bundleImportApply: (token: string, overwrite: boolean) =>
    request<BundleImportResult>("/api/bundle/import/apply", {
      method: "POST",
      body: JSON.stringify({ token, overwrite }),
    }),
};
