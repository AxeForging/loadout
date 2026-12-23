import { cameFrom } from "../word";
import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, type SharePlan, type ShareRequest } from "../api";
import { DiffView } from "./DiffView";
import { LoadError } from "./LoadError";

const states: Record<string, string> = {
  new: "new",
  changed: "changed",
  removed: "goes out of the repo",
  same: "the repo has it like this already",
};

// Puts chosen items into a git repo others follow. Three steps, each its own
// click: look at everything that would go out, commit it here, send it.
export function ShareRepo() {
  const artifacts = useQuery({ queryKey: ["artifacts"], queryFn: api.artifacts });
  const shares = useQuery({ queryKey: ["shares"], queryFn: api.shares });
  const [url, setUrl] = useState("");
  const [ticked, setTicked] = useState<string[]>([]);
  const look = useMutation({ mutationFn: (req: ShareRequest) => api.sharePlan(req) });

  const items = artifacts.data ?? [];
  const tick = (name: string) =>
    setTicked((was) => (was.includes(name) ? was.filter((n) => n !== name) : [...was, name]));
  const start = () => look.mutate({ url: url.trim(), items: ticked, remove: [], notSecret: [], force: false });

  return (
    <section aria-labelledby="share-repo" className="rise brk rounded-lg border border-line p-5" data-active="false">
      <h2 id="share-repo" className="font-display text-lg font-semibold text-ink">
        Share with a git repo
      </h2>
      <p className="mt-1.5 max-w-[65ch] text-sm leading-relaxed text-ink-dim">
        Others follow it under Sources and see what is new. Only what you tick goes there, and you see all of it before
        anything is sent.
      </p>

      <label className="mt-4 flex flex-col gap-1 text-xs text-ink-dim">
        Address of the repo
        <input
          type="text"
          list="shared-repos"
          value={url}
          onChange={(e) => {
            setUrl(e.target.value);
            look.reset();
          }}
          placeholder="git@github.com:team/kit.git"
          className="field w-full sm:max-w-md"
        />
      </label>
      <datalist id="shared-repos">
        {(shares.data?.addresses ?? []).map((a) => (
          <option key={a} value={a} />
        ))}
      </datalist>

      {artifacts.isError ? (
        <LoadError what="your store" error={artifacts.error} onRetry={() => void artifacts.refetch()} />
      ) : (
        <fieldset className="mt-4">
          <legend className="text-xs text-ink-dim">
            Items to share. Tick none to bring the ones the repo has already up to date.
          </legend>
          <div className="mt-2 flex flex-wrap gap-x-5 gap-y-2">
            {items.map((a) => {
              const name = `${a.kind}/${a.id}`;
              const from = cameFrom(a.origin);
              return (
                <label key={name} className="flex max-w-full items-baseline gap-2 text-sm text-ink">
                  <input
                    type="checkbox"
                    checked={ticked.includes(name)}
                    onChange={() => {
                      tick(name);
                      look.reset();
                    }}
                  />
                  <span className="min-w-0 break-words">
                    {a.id} <span className="text-xs text-ink-faint">{a.kind}</span>
                    {from ? <span className="text-xs text-warn"> from {from}</span> : null}
                  </span>
                </label>
              );
            })}
          </div>
          {artifacts.data && items.length === 0 ? (
            <p className="text-sm text-ink-faint">Your store has no items yet.</p>
          ) : null}
        </fieldset>
      )}

      <button
        type="button"
        onClick={start}
        disabled={url.trim() === "" || look.isPending}
        className="btn-ember mt-4"
      >
        {look.isPending ? "Reading the repo…" : "Show what goes out"}
      </button>
      {look.isError ? (
        <p role="alert" className="mt-3 whitespace-pre-wrap break-words text-sm text-danger">
          {look.error.message}
        </p>
      ) : null}

      {look.isSuccess && look.variables ? (
        // Another look is another decision: nothing carries over.
        <ShareReview
          key={look.data.token}
          plan={look.data.plan}
          token={look.data.token}
          request={look.variables}
          onLook={(req) => look.mutate(req)}
        />
      ) : null}
    </section>
  );
}

function ShareReview(props: {
  plan: SharePlan;
  token: string;
  request: ShareRequest;
  onLook: (req: ShareRequest) => void;
}) {
  const { plan, request, onLook } = props;
  const queryClient = useQueryClient();
  const [message, setMessage] = useState(plan.message);
  const commit = useMutation({ mutationFn: () => api.shareCommit(props.token, message) });
  const push = useMutation({
    mutationFn: (token: string) => api.sharePush(token),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["shares"] }),
  });
  const changes = plan.items.filter((i) => i.state !== "same");
  const secrets = [...new Set(plan.leftOut.filter((l) => l.secret).map((l) => `${l.kind}/${l.id}`))];
  const shown = [
    ...new Set([
      ...plan.items.filter((i) => i.yours).map((i) => `${i.kind}/${i.yours}`),
      ...plan.leftOut.map((l) => `${l.kind}/${l.id}`).filter((name) => !request.remove.includes(name)),
    ]),
  ];
  const theirs = plan.leftOut.some((l) => l.theirs);
  const open = !commit.isPending && !commit.isSuccess;

  return (
    <div className="mt-6 border-t border-line pt-5 text-sm">
      <ul className="space-y-1 break-words font-mono text-xs">
        {plan.items.map((i) => (
          <li key={`${i.kind}/${i.id}`} className={i.state === "removed" ? "text-danger" : "text-ink"}>
            {i.kind} {i.id}
            {i.yours && i.yours !== i.id ? ` (your ${i.yours})` : ""}: <span className="text-ink-dim">{states[i.state]}</span>
            {i.from && i.state !== "same" ? (
              <span className="text-warn">, from someone else's repo: {i.from}</span>
            ) : null}
          </li>
        ))}
      </ul>

      {plan.leftOut.length > 0 ? (
        <div className="mt-4">
          <h3 className="font-semibold text-warn">Not shared</h3>
          <ul className="mt-1.5 space-y-1 break-words font-mono text-xs text-ink-dim">
            {plan.leftOut.map((l, i) => (
              <li key={i}>
                <span className="text-ink">
                  {l.kind} {l.id}
                </span>
                {l.setting ? `, setting ${l.setting}` : ""}: {l.file ? `${l.file} ` : ""}
                {l.line > 0 ? `line ${l.line} ` : ""}
                {l.why}
                {l.take?.length ? (
                  <div className="mt-1 mb-2 border-l border-line pl-3">
                    <p>{l.thenShare ? "To take theirs, next to yours, run:" : "To take theirs, run:"}</p>
                    {l.take.map((c) => (
                      <code key={c} className="block break-all text-ink">
                        {c}
                      </code>
                    ))}
                    {l.thenShare ? (
                      <>
                        <p>Put into it what you want of yours, then:</p>
                        <code className="block break-all text-ink">{l.thenShare}</code>
                      </>
                    ) : null}
                  </div>
                ) : l.thenShare ? (
                  <div className="mt-1 mb-2 border-l border-line pl-3">
                    <p>To share this one, tick only it, or run:</p>
                    <code className="block break-all text-ink">{l.thenShare}</code>
                  </div>
                ) : null}
              </li>
            ))}
          </ul>
          {open ? (
            <div className="mt-2 flex flex-wrap gap-2">
              {secrets.map((name) => (
                <button
                  key={name}
                  type="button"
                  className="btn-ghost !py-1 text-xs"
                  onClick={() => onLook({ ...request, notSecret: [...request.notSecret, name] })}
                >
                  There is no secret in {name.slice(name.indexOf("/") + 1)}
                </button>
              ))}
              {theirs ? (
                <button
                  type="button"
                  className="btn-ghost !py-1 text-xs"
                  onClick={() => onLook({ ...request, force: true })}
                >
                  Show it with mine in place of theirs
                </button>
              ) : null}
            </div>
          ) : null}
        </div>
      ) : null}

      {plan.stays.length > 0 ? (
        <div className="mt-4 text-xs text-ink-dim">
          <p>Also in the repo, stays as it is:</p>
          <ul className="mt-1 flex flex-wrap gap-x-4 gap-y-1">
            {plan.stays.map((i) => (
              <li key={`${i.kind}/${i.id}`} className="break-words font-mono">
                {i.id}{" "}
                {open ? (
                  <button
                    type="button"
                    aria-label={`Take ${i.id} out of the repo`}
                    className="text-ink-dim underline underline-offset-2 hover:text-ink"
                    onClick={() =>
                      // The items on show stay: with a removal, none named means none.
                      // What goes out can't also be shared.
                      onLook({
                        ...request,
                        items: (request.items.length > 0 ? request.items : shown).filter((n) => n !== `${i.kind}/${i.id}`),
                        remove: [...request.remove, `${i.kind}/${i.id}`],
                      })
                    }
                  >
                    take out
                  </button>
                ) : null}
              </li>
            ))}
          </ul>
        </div>
      ) : null}

      {changes.length === 0 ? (
        <p role="status" className="mt-4 text-ink-dim">
          {plan.leftOut.length > 0
            ? "Nothing to commit: only what is named above is different in the repo, and it was held back."
            : "Nothing to share: the repo has it all like this already."}
        </p>
      ) : (
        <>
          <h3 className="mt-5 font-semibold text-ink">All that changes in the repo</h3>
          {plan.listAnew ? (
            <p className="mt-1.5 text-warn">
              The loadout.yaml of the repo is written anew: comments in it go
              {plan.listLoses?.length ? `, and what loadout doesn't know: ${plan.listLoses.join(", ")}` : ""}.
            </p>
          ) : null}
          <div className="mt-2 space-y-3">
            {plan.files.map((f) => (
              <div key={f.path} role="group" aria-label={f.path}>
                <p className="mb-1 break-all font-mono text-xs text-ink">
                  {f.path}
                  {f.executable ? <span className="text-warn"> can be run</span> : null}
                </p>
                {f.diff ? (
                  <DiffView diff={f.diff.replace(/\n$/, "")} legend={{ minus: "in the repo now", plus: "yours" }} />
                ) : (
                  <p className="text-xs text-ink-dim">
                    {f.state === "removed" ? "goes" : f.state}, {f.bytes} bytes
                  </p>
                )}
              </div>
            ))}
          </div>

          <dl className="mt-5 grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-xs">
            <dt className="text-ink-faint">To</dt>
            <dd className="break-all font-mono text-ink">
              {plan.address}, branch {plan.branch}
            </dd>
            {plan.public ? (
              <>
                <dt className="text-ink-faint">Readers</dt>
                <dd className={plan.public === "no" ? "text-ink" : "text-warn"}>
                  {plan.public === "yes"
                    ? "Anyone can read this repo"
                    : plan.public === "no"
                      ? "Only people with access to this repo"
                      : "Can't tell whether anyone can read this repo"}
                </dd>
              </>
            ) : null}
            {plan.author ? (
              <>
                <dt className="text-ink-faint">As</dt>
                <dd className="break-words text-ink">{plan.author}</dd>
              </>
            ) : null}
          </dl>

          <label className="mt-4 flex flex-col gap-1 text-xs text-ink-dim">
            Message
            <input
              type="text"
              value={message}
              disabled={!open}
              onChange={(e) => setMessage(e.target.value)}
              className="field w-full sm:max-w-md"
            />
          </label>

          {commit.isSuccess ? (
            <div role="status" className="mt-4 space-y-3">
              <p className="break-words text-ink-dim">
                Committed <span className="font-mono text-ink">{commit.data.commit.slice(0, 10)}</span> on this machine,
                in <span className="break-all font-mono">{commit.data.folder}</span>.
                {push.isIdle ? " Nothing is sent yet." : ""}
              </p>
              {push.isIdle || push.isPending ? (
                <button
                  type="button"
                  disabled={push.isPending}
                  onClick={() => push.mutate(commit.data.token)}
                  className="btn-ember max-w-full break-all"
                >
                  {push.isPending ? "Sending…" : `Send it to ${plan.address}`}
                </button>
              ) : null}
              {push.data?.sent ? (
                <p className="break-words text-sync">
                  ■ Sent. Others take it under Sources with <span className="break-all font-mono">{plan.address}</span>
                </p>
              ) : null}
              {push.data && !push.data.sent ? (
                <div className="text-ink-dim">
                  <p className="text-warn">You can't write to this repo, so nothing was sent.</p>
                  <ul className="mt-1.5 list-disc space-y-1 pl-5">
                    <li>Ask its owner to let you write there, then share again.</li>
                    <li>Or share with a repo of your own. On GitHub, “Fork” makes you one.</li>
                    <li>Or send a file: pick the items in the bundle below.</li>
                  </ul>
                  <p className="mt-1.5 whitespace-pre-wrap break-words font-mono text-xs text-ink-faint">{push.data.cantWrite}</p>
                </div>
              ) : null}
            </div>
          ) : (
            <div className="mt-4 flex flex-wrap items-center gap-3">
              <button type="button" disabled={!open} onClick={() => commit.mutate()} className="btn-ember">
                {commit.isPending ? "Committing…" : "Make the commit"}
              </button>
              <span className="text-xs text-ink-dim">It stays on this machine. Sending it is the next step.</span>
            </div>
          )}
          {commit.isError || push.isError ? (
            <p role="alert" className="mt-3 whitespace-pre-wrap break-words text-sm text-danger">
              {(commit.error ?? push.error)?.message}
            </p>
          ) : null}
        </>
      )}
    </div>
  );
}
