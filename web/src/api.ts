import { confirmKey, key, refuseKey } from "./session";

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
  /** Set when not the item but this file of the agent is the problem. */
  agent?: string;
  file?: string;
  /** Copies agents still use; unsure says why loadout can't tell what is its part. */
  active: { agent: string; path: string; edited?: boolean; unsure?: string }[];
};

/** One thing a change lets run ("runs"), loosens ("allows"), stops protecting ("removes") or sets. Values of secrets are never in it. */
export type ReviewNotice = {
  artifact: string;
  kind: string;
  agents?: string[];
  does: "runs" | "allows" | "removes" | "unknown" | "sets";
  what: string;
  /** Applies only when the person also chooses to replace something of theirs. */
  onlyIfReplaced?: boolean;
  /** The files it is about that get run. */
  files?: RunFile[];
};

/** A file that gets run, to read before the yes. Without text it is long or no text at all: path says where it is. */
export type RunFile = { name: string; lines: number; bytes: number; sha256: string; text?: string; masked?: boolean; binary?: boolean; path?: string; agents?: string[] };

export type Overview = {
  store: { name: string; root: string; artifacts: number };
  agents: Agent[];
  pending: number;
  conflicts: number;
  /** Settings that items in the store disagree about, with no choice made. */
  undecided?: number;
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
  /** For a settings item: each setting's old and new value, made safe to show. */
  settings?: SettingChange[];
  /** Things to know before agreeing to it. */
  notes?: string[];
  /** Why a file was left alone at apply time (only on `held` entries). */
  reason?: string;
};
/** from and to are "" for nothing there; for a list they are the entries that go and come. */
export type SettingChange = { key: string; from: string; to: string; list?: boolean };
/** A setting that items in the store want different values for. */
export type Clash = {
  agent: string;
  setting: string;
  /** source is "" for an item of your own. */
  options: { item: string; source: string; value: string }[];
  chosen: string;
  /** It was chosen, and doesn't set this any more. */
  gone?: string;
  changed?: boolean;
};
/** `held`: files left alone because they changed after the plan was made. */
/** An agent that doesn't get something, or not all of it, and why. */
export type NotFor = { artifact: string; agent: string; reason: string; partly: boolean; active: boolean };
/** What is left to do in an agent itself, such as trusting a new hook. */
export type Todo = { agent: string; text: string };
export type SyncResult = { applied: number; held?: Change[]; waiting?: Ask[]; todos?: Todo[] };
export type SyncPlan = { token: string; changes: Change[]; conflicts: Change[]; broken: BrokenItem[]; review: ReviewNotice[]; asks: Ask[]; settings?: Clash[]; notFor?: NotFor[] };
/** An item that runs something or loosens permissions: it needs a yes of its own. */
export type Ask = {
  artifact: string;
  kind: string;
  agents: string[];
  /** It had a yes, and changed since. */
  again: boolean;
  review: ReviewNotice[];
  onlyIfReplaced?: boolean;
};

export type Diff = { agent: string; artifact: string; relPath: string; diff: string; held?: boolean; shared?: boolean };

export type Source = { name: string; url: string; ref?: string; commit: string; subdir?: string };
/** What the last check of the sources found, as far as it still holds. */
export type SourcesNews = {
  updates: number;
  new: number;
  unreachable: number;
  /** The oldest of the last checks, "" before any. */
  checkedAt: string;
  /** Not checked for a day. */
  due: boolean;
  /** Whether loadout may check without being asked, when it opens. */
  byItself: boolean;
};
/** One setting of an agent's file; refused says why it can't be shared or taken. */
export type Setting = { agent: string; name: string; value: string; runs: boolean; refused: string; taken: boolean };
/** What an agent on this machine has set itself; problem says why that can't be read. */
export type OwnSettings = { agent: string; file: string; sum: string; settings: Setting[]; problem: string };
/** Something a repo holds that is not in the store, and why. */
export type LeftOut = {
  kind: "skill" | "command" | "instruction" | "hook" | "mcp" | "settings";
  name: string;
  reason: "unreadable" | "bad-name" | "name-taken" | "same-name" | "new" | "not-taken" | "kept-back";
  paths: string[];
  /** What is wrong with an unreadable one. */
  problem: string;
  /** What a settings file has to choose from. */
  settings: Setting[];
  /** What a hook or an MCP server would run. */
  review: ReviewNotice[];
  needs: Need[];
};
/** A variable an MCP server is filled from; set: this machine has it. */
export type Need = { name: string; set: boolean };
/** How an item you have from a repo compares with it. */
export type SourceItem = {
  kind: LeftOut["kind"];
  /** Its name in the repo; id is its name in your store. */
  name: string;
  id: string;
  state: "up-to-date" | "update-ready" | "kept-back" | "removed" | "not-at-pin" | "unreadable";
  edited: boolean;
  commit: string;
  previous: string;
  refused: string;
  message: string;
  /** With another state than "unreadable" it is about your copy: agents may not load it. */
  problem: string;
  settings: Setting[];
  needs: Need[];
};
export type SourceCheck = {
  name: string;
  pinned: string;
  remote: string;
  hasUpdate: boolean;
  held: boolean;
  /** The repo moved, but nothing you have or could take changed. */
  nothingForYou: boolean;
  error?: string;
  items: SourceItem[];
  leftOut: LeftOut[];
};
/** A skill name several folders of a source share: neither is imported or updated. */
export type AmbiguousSkill = { name: string; paths: string[] };
export type SourceAddResult = {
  ref: Source;
  added: string[];
  skipped: string[];
  /** The added ones with their kinds. */
  items: { kind: LeftOut["kind"]; id: string; needs: Need[] }[];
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
  /** Yours whose version in the source can't be used: your copy stays. */
  items: SourceItem[];
  review: ReviewNotice[];
  /** The items the plan is about, when it isn't the whole repo. */
  only: string[];
  keptBack: string[];
  leftOut: LeftOut[];
  undo: boolean;
  /** What changes in each file; file is "" for an item that is a single one. */
  diffs: { item: string; file: string; diff: string }[];
};
/** errors: the repos no plan could be made for; the others can still be updated. */
export type SourceUpdatePlanResponse = { plans: SourceUpdatePlan[]; errors: { source: string; error: string }[]; token: string };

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

export type ShareItem = {
  kind: string;
  /** Its name in the repo; yours is the one in the store. */
  id: string;
  yours: string;
  state: "new" | "changed" | "removed" | "same" | "";
  from: string;
};

/** What one share would do. Nothing has left the machine yet. */
export type SharePlan = {
  address: string;
  branch: string;
  /** Anyone can read it; empty for a folder on this machine. */
  public: "yes" | "no" | "unknown" | "";
  author: string;
  message: string;
  items: ShareItem[];
  files: { path: string; state: string; executable: boolean; bytes: number; diff: string }[];
  leftOut: {
    kind: string;
    id: string;
    setting: string;
    file: string;
    line: number;
    why: string;
    secret: boolean;
    theirs: boolean;
    /** Commands that bring theirs into the store, and the one that then shares what came of it. */
    take?: string[];
    thenShare?: string;
  }[];
  stays: ShareItem[];
  /** The repo's loadout.yaml can't be changed in place, so comments in it go. */
  listAnew?: boolean;
  /** The fields loadout doesn't know, which go with them. */
  listLoses?: string[];
};

export type ShareRequest = {
  url: string;
  items: string[];
  remove: string[];
  notSecret: string[];
  force: boolean;
};

// Every call goes through here: the key is a header, never part of an address.
async function send(path: string, init: RequestInit = {}): Promise<Response> {
  const used = key();
  const res = await fetch(path, { ...init, headers: { ...init.headers, Authorization: `Bearer ${used}` } });
  // Refused means that nothing was done, so asking again does it once.
  if (res.status === 401) return refuseKey(used) ? send(path, init) : res;
  confirmKey(used);
  return res;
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
  diff: (params: { artifact?: string; agent?: string; use?: string[] }) => {
    const q = new URLSearchParams();
    if (params.artifact) q.set("artifact", params.artifact);
    if (params.agent) q.set("agent", params.agent);
    for (const u of params.use ?? []) q.append("use", u);
    return request<Diff[]>(`/api/diff?${q}`);
  },
  /** use: whose value counts, as "setting=item". */
  syncPlan: (use: string[] = []) =>
    request<SyncPlan>("/api/sync/plan", { method: "POST", body: JSON.stringify({ use }) }),
  syncApply: (token: string, overwriteConflicts = false, allow: string[] = []) =>
    request<SyncResult>("/api/sync/apply", {
      method: "POST",
      body: JSON.stringify({ token, overwriteConflicts, allow }),
    }),
  sources: () => request<Source[]>("/api/sources"),
  sourcesAdd: (input: { name?: string; url: string; ref?: string; subdir?: string; only?: string[] }) =>
    request<SourceAddResult>("/api/sources/add", { method: "POST", body: JSON.stringify(input) }),
  sourcesCheck: () => request<SourceCheck[]>("/api/sources/check", { method: "POST", body: "{}" }),
  sourcesNews: () => request<SourcesNews>("/api/sources/news"),
  sourcesCheckByItself: (byItself: boolean) =>
    request<SourcesNews>("/api/sources/news", { method: "POST", body: JSON.stringify({ byItself }) }),
  sourcesUpdatePlan: (only?: { sources: string[]; items: string[] }) =>
    request<SourceUpdatePlanResponse>("/api/sources/update/plan", { method: "POST", body: JSON.stringify(only ?? {}) }),
  sourcesUndoPlan: (source: string, item: string) =>
    request<SourceUpdatePlanResponse>("/api/sources/undo/plan", { method: "POST", body: JSON.stringify({ source, item }) }),
  sourcesKeepBack: (source: string, items: string[]) =>
    request<{ commit: string }>("/api/sources/keep-back", { method: "POST", body: JSON.stringify({ source, items }) }),
  /** Takes one item; of settings only the ones named. */
  sourcesImport: (input: { source: string; item: string; settings?: string[] }) =>
    request<{ id: string; review: ReviewNotice[] }>("/api/sources/import", { method: "POST", body: JSON.stringify(input) }),
  /** The repos this machine has shared with. */
  shares: () => request<{ addresses: string[] }>("/api/share"),
  sharePlan: (input: ShareRequest) =>
    request<{ plan: SharePlan; token: string }>("/api/share/plan", { method: "POST", body: JSON.stringify(input) }),
  /** Makes the commit on this machine; its token is for sending it. */
  shareCommit: (token: string, message: string) =>
    request<{ commit: string; folder: string; token: string }>("/api/share/commit", {
      method: "POST",
      body: JSON.stringify({ token, message }),
    }),
  sharePush: (token: string) =>
    request<{ sent: boolean; cantWrite: string }>("/api/share/push", { method: "POST", body: JSON.stringify({ token }) }),
  ownSettings: () => request<OwnSettings[]>("/api/settings/own"),
  /** When the item has other values, they come back in replaces and nothing is written without replace. */
  ownSettingsAdopt: (input: { agent: string; sum: string; item: string; settings: string[]; replace: boolean }) =>
    request<{ item: string; settings: Setting[]; replaces: Setting[] }>("/api/settings/own", {
      method: "POST",
      body: JSON.stringify(input),
    }),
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
