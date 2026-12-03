import { timestampDate } from "@bufbuild/protobuf/wkt";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Bot, ChevronRight, KeyRound, Plus } from "lucide-react";
import * as React from "react";
import { Link, useNavigate } from "react-router";
import { toast } from "sonner";
import { PageHeader } from "@/components/layout/AppShell";
import { Button } from "@/components/ui/button";
import { Snippet } from "@/components/ui/snippet";
import { Badge, Card, EmptyState, ErrorState, Field, Input, SectionLabel, Skeleton, StaleNote } from "@/components/ui/primitives";
import { Select } from "@/components/ui/select";
import type { Agent, ExplainedAgent, Token } from "@/gen/mandate/v1/agents_pb";
import { api } from "@/lib/api";
import { errorText } from "@/lib/errors";
import { cn, singleClick, useFocusBack } from "@/lib/utils";
import { countOf, formatDateTime, formatRelative } from "@/lib/format";
import { agentLabels } from "@/lib/names";
import { useSession } from "@/lib/session";

/** The agent token, shown once, with ready-made configuration for common agents. */
function NewToken({ secret, onDone }: { secret: string; onDone: () => void }) {
  const url = `${window.location.origin}/mcp`;
  const claudeCode = `claude mcp add --transport http pgmandate ${url} \\\n  --header "Authorization: Bearer ${secret}"`;
  const json = JSON.stringify({ mcpServers: { pgmandate: { type: "http", url, headers: { Authorization: `Bearer ${secret}` } } } }, null, 2);
  // The card shows at the top of the section, often far from the card the
  // token was issued from: focus moves to it, which also scrolls it into
  // view and has a screen reader read it, so nobody issues a second one.
  const heading = React.useRef<HTMLHeadingElement>(null);
  React.useEffect(() => {
    heading.current?.focus({ preventScroll: true });
    heading.current?.scrollIntoView({ block: "start" });
  }, [secret]);
  return (
    <Card className="border-accent/60 p-6">
      <div className="flex items-start gap-3">
        <KeyRound className="mt-0.5 size-5 shrink-0 text-accent" aria-hidden />
        <div className="min-w-0 flex-1">
          <h2 ref={heading} tabIndex={-1} className="font-serif text-[20px] outline-none">
            The token is ready
          </h2>
          <p className="mt-1 text-[14px] text-muted">Copy it now. It is shown this once; pgmandate keeps only its hash.</p>
        </div>
      </div>
      <div className="mt-5 flex flex-col gap-5">
        <Snippet title="Token" text={secret} />
        <Snippet title="Claude Code" text={claudeCode} />
        <Snippet title="Other agents (MCP configuration)" text={json} />
      </div>
      <div className="mt-6 flex justify-end">
        <Button onClick={onDone}>I have saved it</Button>
      </div>
    </Card>
  );
}

// Revoking an agent leaves its tokens' own revoked_at alone: the agent row is
// what stops them. A token of a revoked agent is therefore never Active,
// whatever the token says by itself.
function tokenState(token: Token, agent: Agent): { label: string; tone: "success" | "neutral" | "warning" } {
  if (token.revokedAt) return { label: "Revoked", tone: "neutral" };
  if (agent.revokedAt) return { label: "Ended with the agent", tone: "neutral" };
  if (token.expiresAt && timestampDate(token.expiresAt) < new Date()) return { label: "Expired", tone: "warning" };
  return { label: "Active", tone: "success" };
}

function AgentCard({
  agent,
  label,
  isOwner,
  onToken,
  explained,
}: {
  agent: Agent;
  /** Its name, told apart from a namesake (lib/names.ts). */
  label: string;
  isOwner: boolean;
  onToken: (secret: string, focusBack: () => void) => void;
  explained?: ExplainedAgent;
}) {
  const queryClient = useQueryClient();
  // The card shows what the agent is and may do; its tokens, limits and
  // the buttons that change them open on demand.
  const [managing, setManaging] = React.useState(false);
  const issueButton = React.useRef<HTMLButtonElement>(null);
  const tokens = useQuery({ queryKey: ["tokens", agent.id], queryFn: () => api.agents.listTokens({ agentId: agent.id }) });
  const [days, setDays] = React.useState("90");
  const issue = useMutation({
    mutationFn: () => api.agents.issueToken({ agentId: agent.id, days: Number(days) }),
    gcTime: 0,
    onSuccess: (response) => {
      queryClient.invalidateQueries({ queryKey: ["tokens", agent.id] });
      onToken(response.secret, () => issueButton.current?.focus());
    },
    onError: (error) => toast.error("Could not issue a token", { description: errorText(error) }),
  });
  const [revoking, setRevoking] = React.useState<string | null>(null);
  const tokenTrigger = useFocusBack(revoking);
  const revokeToken = useMutation({
    mutationFn: (id: string) => api.agents.revokeToken({ id }),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["tokens", agent.id] }),
    onError: (error) => toast.error("Could not revoke", { description: errorText(error) }),
    onSettled: () => setRevoking(null),
  });
  const revokeAgent = useMutation({
    mutationFn: () => api.agents.revokeAgent({ id: agent.id }),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["agents"] });
      toast.success(`${agent.name} is revoked`);
      // Its controls go; focus goes to its name, not to the top of the page.
      document.getElementById(`agent-${agent.id}`)?.focus();
    },
    onError: (error) => toast.error("Could not revoke", { description: errorText(error) }),
  });
  const [confirming, setConfirming] = React.useState(false);
  const revokeTrigger = useFocusBack(confirming);
  // Making an agent live lets its mandates carry out actions without a
  // person: it asks once more, as revoking does.
  const [goingLive, setGoingLive] = React.useState(false);
  const liveTrigger = useFocusBack(goingLive);
  const [editingLimits, setEditingLimits] = React.useState(false);
  const limitsTrigger = useFocusBack(editingLimits);
  const [perMinute, setPerMinute] = React.useState(String(agent.maxPerMinute));
  const [perHour, setPerHour] = React.useState(String(agent.maxPerHour));
  const minute = Number(perMinute);
  const hour = Number(perHour);
  const limitsProblem =
    !perMinute.trim() || !perHour.trim() || !Number.isInteger(minute) || !Number.isInteger(hour)
      ? "Give whole numbers."
      : minute < 1 || minute > 10000
        ? "A minute takes 1 to 10000."
        : hour < minute || hour > 100000
          ? "An hour takes at least the minute's number, and at most 100000."
          : "";
  const setLimits = useMutation({
    mutationFn: () => api.agents.setAgentLimits({ id: agent.id, maxPerMinute: Number(perMinute), maxPerHour: Number(perHour) }),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["agents"] });
      setEditingLimits(false);
      toast.success("Limits set");
    },
    onError: (error) => toast.error("Could not set the limits", { description: errorText(error) }),
  });
  const setMode = useMutation({
    mutationFn: ({ mode, onlyProposes }: { mode: string; onlyProposes?: boolean }) => api.agents.setAgentMode({ id: agent.id, mode, onlyProposes }),
    onSuccess: (response) => {
      queryClient.invalidateQueries({ queryKey: ["agents"] });
      toast.success(
        response.agent?.mode === "live"
          ? `${agent.name} is live`
          : response.agent?.onlyProposes
            ? `${agent.name} is in dry run, only proposing`
            : `${agent.name} is in dry run`,
      );
    },
    onError: (error) => toast.error("Could not change the mode", { description: errorText(error) }),
  });
  const live = !agent.revokedAt;
  const dryRun = agent.mode === "dry_run";
  // Last seen: the newest use of any of its tokens.
  const lastSeen = (tokens.data?.tokens ?? [])
    .map((t) => t.lastUsedAt)
    .filter((t) => !!t)
    .sort((a, b) => Number((b?.seconds ?? 0n) - (a?.seconds ?? 0n)))[0];
  return (
    <Card className="p-4 sm:p-5">
      <div className="flex flex-wrap items-center gap-2">
        <Bot className="size-4 text-accent" aria-hidden />
        <h3 id={`agent-${agent.id}`} tabIndex={-1} className="font-medium outline-none">
          {label}
        </h3>
        {agent.department ? <Badge tone="neutral">{agent.department}</Badge> : null}
        {!live ? <Badge tone="neutral">revoked</Badge> : dryRun ? <Badge tone="accent">dry run</Badge> : <Badge tone="success">live</Badge>}
        {live && dryRun && agent.onlyProposes ? <Badge tone="neutral">only proposes</Badge> : null}
        <span className="ml-auto text-[12px] text-muted">{lastSeen ? `seen ${formatRelative(lastSeen)}` : "never seen"}</span>
      </div>
      {live && explained ? <WithoutAPerson explained={explained} isOwner={isOwner} /> : null}
      <div className="mt-2 flex flex-wrap items-center gap-x-4 gap-y-1 text-[13px]">
        <Link to={`/inbox?view=history&agent=${agent.id}`} className="inline-flex min-h-10 items-center sm:min-h-0 underline underline-offset-2">
          Its proposals
        </Link>
        <Link to={`/evidence?who=agent:${agent.id}`} className="inline-flex min-h-10 items-center sm:min-h-0 underline underline-offset-2">
          What it did
        </Link>
        <button
          type="button"
          aria-expanded={managing}
          aria-controls={`manage-${agent.id}`}
          onClick={() => setManaging(!managing)}
          className="ml-auto inline-flex min-h-10 items-center gap-1 text-muted hover:text-foreground"
        >
          <ChevronRight className={cn("size-3.5 transition-transform", managing && "rotate-90")} aria-hidden />
          {isOwner ? "Mode, limits and tokens" : "Limits and tokens"}
        </button>
      </div>
      {managing ? (
        <div id={`manage-${agent.id}`} className="mt-3 border-t border-border pt-3">
          <p className="font-mono text-[11px] text-muted">
            {agent.id} · registered {formatDateTime(agent.createdAt)}
          </p>
          {live ? (
            <div className="mt-2 flex flex-wrap items-center gap-2 text-[12.5px] text-muted">
              <span>
                {!dryRun
                  ? "Live: what it proposes is carried out once a person or a mandate allows it."
                  : agent.onlyProposes
                    ? "In dry run, only proposing: what it proposes is recorded and never carried out, and it is told to do nothing more, as in an evaluation."
                    : "In dry run: what it proposes is recorded and never carried out, while it acts with its own credential."}
              </span>
              {isOwner ? (
                <>
                  {!dryRun ? (
                    <Button variant="ghost" size="sm" onClick={() => setMode.mutate({ mode: "dry_run" })} loading={setMode.isPending}>
                      Back to dry run
                    </Button>
                  ) : goingLive ? (
                    <>
                      <Button
                        size="sm"
                        onClick={singleClick(() => setMode.mutate({ mode: "live" }, { onSettled: () => setGoingLive(false) }))}
                        loading={setMode.isPending && setMode.variables?.mode === "live"}
                      >
                        Make live now
                      </Button>
                      <Button variant="ghost" size="sm" autoFocus onClick={() => setGoingLive(false)}>
                        Cancel
                      </Button>
                      <span className="basis-full text-danger-ink" role="status">
                        From now on its mandates carry out what they allow without a person, and what a person approves is carried out.
                      </span>
                    </>
                  ) : (
                    <Button variant="secondary" size="sm" ref={liveTrigger()} onClick={() => setGoingLive(true)}>
                      Make live
                    </Button>
                  )}
                  {dryRun && !goingLive ? (
                    <Button variant="ghost" size="sm" onClick={() => setMode.mutate({ mode: "dry_run", onlyProposes: !agent.onlyProposes })} loading={setMode.isPending && setMode.variables?.onlyProposes !== undefined}>
                      {agent.onlyProposes ? "Let it act itself" : "Only propose"}
                    </Button>
                  ) : null}
                </>
              ) : null}
            </div>
          ) : null}
          {editingLimits ? (
            <form
              className="mt-3 flex flex-wrap items-end gap-2"
              onSubmit={(e) => {
                e.preventDefault();
                setLimits.mutate();
              }}
            >
              <Field label="Proposals a minute" htmlFor={`per-minute-${agent.id}`} className="w-40">
                <Input
                  id={`per-minute-${agent.id}`}
                  autoFocus
                  type="number"
                  min={1}
                  max={10000}
                  value={perMinute}
                  onChange={(e) => setPerMinute(e.target.value)}
                  aria-invalid={!!limitsProblem || undefined}
                  aria-describedby={limitsProblem ? `limits-problem-${agent.id}` : undefined}
                />
              </Field>
              <Field label="Proposals an hour" htmlFor={`per-hour-${agent.id}`} className="w-40">
                <Input
                  id={`per-hour-${agent.id}`}
                  type="number"
                  min={1}
                  max={100000}
                  value={perHour}
                  onChange={(e) => setPerHour(e.target.value)}
                  aria-invalid={!!limitsProblem || undefined}
                  aria-describedby={limitsProblem ? `limits-problem-${agent.id}` : undefined}
                />
              </Field>
              <Button type="submit" variant="secondary" loading={setLimits.isPending} disabled={!!limitsProblem} aria-describedby={limitsProblem ? `limits-problem-${agent.id}` : undefined}>
                Set limits
              </Button>
              <Button type="button" variant="ghost" onClick={() => setEditingLimits(false)}>
                Cancel
              </Button>
              {limitsProblem ? (
                <p id={`limits-problem-${agent.id}`} className="w-full text-[12px] text-danger-ink">
                  {limitsProblem}
                </p>
              ) : null}
            </form>
          ) : (
            <p className="mt-1 text-[12.5px] text-muted">
              Up to {countOf(agent.maxPerMinute, "proposal", "proposals")} a minute and {agent.maxPerHour} an hour; the database refuses more.
              {isOwner && live ? (
                <Button
                  variant="ghost"
                  size="sm"
                  className="ml-1"
                  ref={limitsTrigger()}
                  onClick={() => {
                    setPerMinute(String(agent.maxPerMinute));
                    setPerHour(String(agent.maxPerHour));
                    setEditingLimits(true);
                  }}
                >
                  Change
                </Button>
              ) : null}
            </p>
          )}
          {tokens.isPending ? (
            <Skeleton className="mt-3 h-6" />
          ) : !tokens.data ? (
            <ErrorState className="mt-3 py-4" title="Could not load the tokens" error={tokens.error} onRetry={() => tokens.refetch()} />
          ) : (
            <ul className="mt-3 flex flex-col gap-1 text-[13px]">
              {tokens.data.tokens.map((token) => {
                const state = tokenState(token, agent);
                return (
                  <li key={token.id} className="flex flex-wrap items-center gap-2">
                    <span className="font-mono">…{token.hint}</span>
                    <Badge tone={state.tone}>{state.label}</Badge>
                    <span className="text-muted">
                      {state.label === "Active" ? `until ${formatDateTime(token.expiresAt)}` : ""} ·{" "}
                      {token.lastUsedAt ? `used ${formatRelative(token.lastUsedAt)}` : "never used"}
                    </span>
                    {isOwner && state.label === "Active" ? (
                      revoking === token.id ? (
                        // Cancel takes the trigger's place, so the click that armed this never lands on the danger button.
                        <div className="ml-auto flex gap-2">
                          <Button
                            variant="danger"
                            size="sm"
                            onClick={singleClick(() => revokeToken.mutate(token.id))}
                            loading={revokeToken.isPending && revokeToken.variables === token.id}
                          >
                            Revoke now, cutting the agent off
                          </Button>
                          <Button variant="ghost" size="sm" autoFocus onClick={() => setRevoking(null)}>
                            Cancel
                          </Button>
                        </div>
                      ) : (
                        <Button variant="ghost" size="sm" className="ml-auto" ref={tokenTrigger(token.id)} onClick={() => setRevoking(token.id)}>
                          Revoke token
                        </Button>
                      )
                    ) : null}
                  </li>
                );
              })}
            </ul>
          )}
          {tokens.isError && tokens.data ? <StaleNote error={tokens.error} className="mt-1.5" /> : null}
          {isOwner && live ? (
            <div className="mt-4 flex flex-wrap items-end gap-2 border-t border-border pt-4">
              <Field label="Token valid for" htmlFor={`days-${agent.id}`} className="w-40">
                <Select
                  id={`days-${agent.id}`}
                  value={days}
                  onValueChange={setDays}
                  options={[
                    { value: "30", label: "30 days" },
                    { value: "90", label: "90 days" },
                    { value: "365", label: "One year" },
                  ]}
                />
              </Field>
              <Button variant="secondary" ref={issueButton} onClick={() => issue.mutate()} loading={issue.isPending}>
                <KeyRound /> Issue a token
              </Button>
              <div className="ml-auto flex gap-2">
                {confirming ? (
                  <>
                    {/* Cancel takes the trigger's place, so the click that armed this never lands on the danger button. */}
                    <Button variant="danger" size="sm" onClick={singleClick(() => revokeAgent.mutate())} loading={revokeAgent.isPending}>
                      Revoke the agent
                    </Button>
                    <Button variant="ghost" size="sm" autoFocus onClick={() => setConfirming(false)}>
                      Cancel
                    </Button>
                  </>
                ) : (
                  <Button variant="secondary" size="sm" ref={revokeTrigger()} onClick={() => setConfirming(true)}>
                    Revoke agent
                  </Button>
                )}
              </div>
              {confirming ? (
                <p className="basis-full text-[13px] text-danger-ink" role="status">
                  Its tokens stop working at once, and it can no longer propose. What it proposed stays in the record; its proposals that wait stay for a
                  person to decide.
                </p>
              ) : null}
            </div>
          ) : null}
        </div>
      ) : null}
    </Card>
  );
}

/**
 * What the agent may do without a person, action by action, as its mandates
 * stand now: what its own list_actions says, worded for the people who decide.
 */
function WithoutAPerson({ explained, isOwner }: { explained: ExplainedAgent; isOwner: boolean }) {
  const runs = explained.actions.filter((a) => a.autonomous && !a.budgetSpent);
  return (
    <details className="group mt-3 rounded-md border border-border p-3 text-[13px]">
      <summary className="flex min-h-10 cursor-pointer list-none items-center gap-1.5 font-medium">
        <ChevronRight className="size-3.5 shrink-0 text-muted transition-transform group-open:rotate-90" aria-hidden />
        Without a person:{" "}
        {runs.length === 0
          ? explained.actions.some((a) => a.autonomous && a.budgetSpent && !a.windowFull)
            ? "nothing runs: the budget is spent this month"
            : explained.actions.some((a) => a.autonomous && a.windowFull)
              ? "nothing runs until a mandate’s window has room again"
              : "nothing runs"
          : `${runs.length} of ${explained.actions.length} actions run`}
        {explained.dryRun ? " once it is live" : ""}
      </summary>
      {explained.dryRun ? <p className="mt-2 text-[12.5px] text-muted">In dry run nothing it proposes is carried out. This is what would run once it is live.</p> : null}
      <ul className="mt-2 flex flex-col gap-2">
        {explained.actions.map((a) => (
          <li key={a.action} className="flex flex-col gap-0.5">
            <span className="flex flex-wrap items-center gap-2">
              <span className="font-mono text-[12.5px] text-accent">{a.action}</span>
              <Badge tone={a.autonomous && !a.budgetSpent ? "success" : "neutral"}>{a.autonomous && !a.budgetSpent ? "runs" : "a person decides"}</Badge>
            </span>
            <span className="text-[12.5px] text-muted">{a.text}</span>
            {isOwner && a.why === "no_mandate" && a.risk !== "high" ? (
              <Link
                to={`/mandates?grant=1&agent=${explained.agent?.id ?? ""}&action=${encodeURIComponent(a.action)}&risk=${a.risk}`}
                className="inline-flex min-h-10 items-center text-[12.5px] font-medium underline underline-offset-2 sm:min-h-0"
              >
                Grant a mandate for {a.action}
              </Link>
            ) : null}
            {a.mandates.map((m) => (
              <span key={m.id} className="text-[12px] text-muted">
                Mandate {m.policyRef}: up to {m.maxRisk} risk, {String(m.budgetCount - m.remaining)} of {String(m.budgetCount)} used this month
                {m.everyAgent ? ", shared by every agent" : ""}
                {m.condition ? `, when ${m.condition}` : ""}
              </span>
            ))}
          </li>
        ))}
      </ul>
    </details>
  );
}

/** How long the token issued with a new agent holds; another is issued on its card. */
const firstTokenDays = 90;

function NewAgent({ onCreated, onCancel }: { onCreated: (secret: string) => void; onCancel: () => void }) {
  const [name, setName] = React.useState("");
  const [live, setLive] = React.useState(false);
  const [onlyProposes, setOnlyProposes] = React.useState(false);
  // Registering gives the agent its token too: an agent without one can do
  // nothing, and the token is shown once, here.
  const create = useMutation({
    mutationFn: async () => {
      const created = await api.agents.createAgent({ name: name.trim(), mode: live ? "live" : "dry_run", onlyProposes: !live && onlyProposes });
      // The agent exists from here: a token that fails is reported as such,
      // never as a registration that failed, which would invite a second.
      try {
        const issued = await api.agents.issueToken({ agentId: created.agent?.id ?? "", days: firstTokenDays });
        return { name: created.agent?.name ?? "", secret: issued.secret, tokenError: "" };
      } catch (error) {
        return { name: created.agent?.name ?? "", secret: "", tokenError: errorText(error) };
      }
    },
    gcTime: 0,
    onSuccess: ({ name: registered, secret, tokenError }) => {
      setName("");
      setLive(false);
      setOnlyProposes(false);
      if (tokenError) toast.warning(`${registered} is registered, without a token`, { description: `Issue one on its card. ${tokenError}` });
      onCreated(secret);
    },
    onError: (error) => toast.error("Could not register", { description: errorText(error) }),
  });
  return (
    <Card className="p-5">
      <SectionLabel>New agent</SectionLabel>
      <form
        className="mt-3 grid gap-3 sm:grid-cols-[1fr_auto] sm:items-end"
        onSubmit={(e) => {
          e.preventDefault();
          create.mutate();
        }}
      >
        <Field label="Name" htmlFor="agent-name">
          <Input id="agent-name" autoFocus value={name} onChange={(e) => setName(e.target.value)} placeholder="support-bot" maxLength={80} />
        </Field>
        <div className="flex gap-2">
          <Button type="submit" disabled={!name.trim()} loading={create.isPending}>
            <Plus /> Register
          </Button>
          <Button type="button" variant="ghost" onClick={onCancel}>
            Cancel
          </Button>
        </div>
        <p className="text-xs text-muted sm:col-span-2">Registering issues its token, for {firstTokenDays} days, shown once.</p>
        <label className="flex items-start gap-2 text-[13px] sm:col-span-2">
          <input type="checkbox" className="mt-0.5" checked={live} onChange={(e) => setLive(e.target.checked)} />
          <span>
            Live from the start. Without it the agent starts in dry run: it keeps its own credential, and pgmandate only records what it proposes,
            until you make it live.
          </span>
        </label>
        <label className={cn("flex items-start gap-2 text-[13px] sm:col-span-2", live && "text-muted")}>
          <input type="checkbox" className="mt-0.5" checked={!live && onlyProposes} disabled={live} onChange={(e) => setOnlyProposes(e.target.checked)} />
          <span>
            Only proposes, as in an evaluation. In its dry run the agent is told that nothing is carried out and to do nothing more, instead of doing
            the work itself.
          </span>
        </label>
      </form>
    </Card>
  );
}

export function AgentsPage() {
  // Keyed on the tenant, so a token shown once never stays on screen for
  // the next tenant.
  const tenantId = useSession().tenant?.tenantId;
  return <TenantAgentsPage key={tenantId} />;
}

function TenantAgentsPage() {
  const session = useSession();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const agents = useQuery({ queryKey: ["agents"], queryFn: () => api.agents.listAgents({}) });
  // Under "agents", so whatever refreshes the agents refreshes this too.
  const explained = useQuery({ queryKey: ["agents", "explain"], queryFn: () => api.agents.explainAgents({}) });
  const [secret, setSecret] = React.useState<string | null>(null);
  // Actions had their own page from December 2026: a link kept from before
  // (/agents#action-<key>) goes on to it.
  React.useEffect(() => {
    if (window.location.hash.startsWith("#action-")) navigate(`/actions${window.location.hash}`, { replace: true });
  }, [navigate]);
  // The form for a new agent opens from its button, as a new action does.
  const [adding, setAdding] = React.useState(false);
  const labels = agentLabels(agents.data?.agents ?? []);
  // Where focus goes once the token card is closed: the Issue button it came from.
  const tokenFocusBack = React.useRef<() => void>(undefined);
  return (
    <div>
      <PageHeader
        eyebrow={
          <>
            <Bot className="size-3.5" /> Who proposes
          </>
        }
        title="Agents"
      />
      <div className="flex max-w-4xl flex-col gap-4 px-6 py-6 lg:px-8">
        <section className="flex flex-col gap-4">
          <div className="flex items-center justify-between">
            <SectionLabel as="h2">Agents{agents.data ? ` · ${agents.data.agents.length}` : ""}</SectionLabel>
            {session.isOwner && !adding ? (
              <Button onClick={() => setAdding(true)}>
                <Plus /> New agent
              </Button>
            ) : null}
          </div>
          <p className="text-[14px] text-muted">
            An agent connects over MCP with its token and proposes in its own name. Any MCP client works: Claude Code, an SDK, a cron job.
          </p>
          {secret ? (
            <NewToken
              secret={secret}
              onDone={() => {
                tokenFocusBack.current?.();
                setSecret(null);
              }}
            />
          ) : null}
          {session.isOwner ? (
            adding ? (
              <NewAgent
                onCreated={(issued) => {
                  queryClient.invalidateQueries({ queryKey: ["agents"] });
                  setAdding(false);
                  if (issued) setSecret(issued);
                }}
                onCancel={() => setAdding(false)}
              />
            ) : null
          ) : (
            <p className="text-[13.5px] text-muted">You are a reviewer here. Owners register agents and define actions.</p>
          )}
          {/* A failed refetch keeps the data it had, so a card's open edit
              or armed revoke survives; only a first load that fails shows
              the error. */}
          {agents.isError && agents.data ? <StaleNote error={agents.error} /> : null}
          {agents.isPending ? (
            <Skeleton className="h-24" />
          ) : !agents.data ? (
            <ErrorState error={agents.error} onRetry={() => agents.refetch()} />
          ) : agents.data.agents.length === 0 ? (
            <EmptyState icon={<Bot />} title="No agents yet">
              {session.isOwner ? "Register one with New agent; it gets a token to connect with." : "An owner registers them."}
            </EmptyState>
          ) : (
            agents.data.agents.map((agent) => (
              <AgentCard
                key={agent.id}
                agent={agent}
                label={labels.get(agent.id) ?? agent.name}
                isOwner={session.isOwner}
                explained={explained.data?.agents.find((e) => e.agent?.id === agent.id)}
                onToken={(issued, focusBack) => {
                  tokenFocusBack.current = focusBack;
                  setSecret(issued);
                }}
              />
            ))
          )}
        </section>
      </div>
    </div>
  );
}
