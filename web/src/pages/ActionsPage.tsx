import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ChevronRight, Info, KeyRound, Plus, ShieldCheck, Webhook } from "lucide-react";
import * as React from "react";
import { Link, useLocation } from "react-router";
import { toast } from "sonner";
import { PageHeader } from "@/components/layout/AppShell";
import { RiskBadge } from "@/components/ui/badges";
import { Button } from "@/components/ui/button";
import { Snippet } from "@/components/ui/snippet";
import { Dialog, DialogContent, DialogTrigger } from "@/components/ui/dialog";
import { Badge, Card, EmptyState, ErrorState, Field, Input, SectionLabel, Skeleton, StaleNote, Textarea } from "@/components/ui/primitives";
import { Select } from "@/components/ui/select";
import type { Action } from "@/gen/mandate/v1/actions_pb";
import { api } from "@/lib/api";
import { errorText } from "@/lib/errors";
import { cn, singleClick, useFocusBack } from "@/lib/utils";
import { durationLabel, hostOf, prettyJson } from "@/lib/format";
import { type AtMostRow, atMostOf, atMostRow, keyFieldCandidates, perKeyText, wholeCount, windowLabel, windowSecondsOf, windowUnits } from "@/lib/limits";
import { useSession } from "@/lib/session";

/** A field of an action as the form holds it. */
type FieldRow = { path: string; label: string; link: string };

/** A path in a payload: dotted keys, such as order.id. */
const dottedPath = /^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*$/;

/** The cap a new one starts from: the design's own example, one in 90 days. */
const startCap: AtMostRow = { count: "1", amount: "90", unit: "days" };

/** What is wrong with a field before it is sent, and which of its inputs it is about; the server holds the full rules. */
function fieldProblem(f: FieldRow, all: FieldRow[]): { text: string; input: keyof FieldRow } | null {
  if (!dottedPath.test(f.path.trim())) return { text: "A path is dotted keys, such as order.id.", input: "path" };
  if (all.filter((o) => o.path.trim() === f.path.trim()).length > 1) return { text: "This path is shown twice.", input: "path" };
  if (!f.label.trim()) return { text: "Give it a label.", input: "label" };
  if (f.link.trim() && !/^https?:\/\/[^/{}]+\/.*\{value\}/.test(f.link.trim())) return { text: "A link is an http(s) URL with {value} after the host.", input: "link" };
  return null;
}

/**
 * The fields a reviewer is shown of a proposal: where the value is in the
 * payload, what a person calls it, and where they look it up. The value
 * fills one encoded part of the link; the host is the owner's.
 */
function FieldsEditor({ fields, onChange }: { fields: FieldRow[]; onChange: (fields: FieldRow[]) => void }) {
  const set = (i: number, change: Partial<FieldRow>) => onChange(fields.map((f, j) => (j === i ? { ...f, ...change } : f)));
  // A row says what is wrong once it has been left, not while it is new.
  const [left, setLeft] = React.useState<Set<number>>(() => new Set());
  const leave = (i: number) => setLeft((before) => new Set(before).add(i));
  const input = (i: number, f: FieldRow, problem: ReturnType<typeof fieldProblem>, name: keyof FieldRow, label: string, placeholder: string, mono: boolean) => {
    const shown = problem && left.has(i) && problem.input === name;
    return (
      <label className="flex min-w-0 flex-col gap-1">
        {/* Each input says what it is: above it on a phone, in the header row from md. */}
        <span className="text-[12px] text-muted md:sr-only">{label}</span>
        <Input
          value={f[name]}
          onChange={(e) => set(i, { [name]: e.target.value })}
          onBlur={() => leave(i)}
          placeholder={placeholder}
          className={mono ? "font-mono text-[12px]" : undefined}
          aria-invalid={shown || undefined}
          aria-describedby={shown ? `field-problem-${i}` : undefined}
        />
      </label>
    );
  };
  return (
    <fieldset className="flex flex-col gap-2">
      <legend className="text-[13.5px] font-medium">Fields a reviewer is shown</legend>
      <p className="text-[12px] text-muted">
        Values from the payload, with a label and optionally a link where a person looks them up, such as https://shop.example/orders/{"{value}"}. Nothing that decides
        reads them.
      </p>
      {fields.length > 0 ? (
        <div className="hidden gap-2 text-[12px] text-muted md:grid md:grid-cols-[1fr_1fr_2fr_auto]" aria-hidden>
          <span>Path in the payload</span>
          <span>Label</span>
          <span>Link, optional</span>
          <span className="w-[4.5rem]" />
        </div>
      ) : null}
      {fields.map((f, i) => {
        const problem = fieldProblem(f, fields);
        return (
          <div key={i} className="grid gap-2 md:grid-cols-[1fr_1fr_2fr_auto] md:items-end">
            {input(i, f, problem, "path", `Field ${i + 1}: path in the payload`, "order.id", true)}
            {input(i, f, problem, "label", `Field ${i + 1}: label`, "Order", false)}
            {input(i, f, problem, "link", `Field ${i + 1}: link, optional`, "https://shop.example/orders/{value}", true)}
            <Button
              type="button"
              variant="ghost"
              size="sm"
              aria-label={`Remove field ${i + 1}`}
              onClick={() => {
                onChange(fields.filter((_, j) => j !== i));
                setLeft(new Set());
              }}
            >
              Remove
            </Button>
            {problem && left.has(i) ? (
              <p id={`field-problem-${i}`} className="text-[12px] text-danger-ink md:col-span-4">
                {problem.text}
              </p>
            ) : null}
          </div>
        );
      })}
      <div>
        <Button type="button" variant="secondary" size="sm" onClick={() => onChange([...fields, { path: "", label: "", link: "" }])} disabled={fields.length >= 50}>
          <Plus /> Add a field
        </Button>
      </div>
    </fieldset>
  );
}

function DefineActionDialog({ existing, allowBuiltin, onDone }: { existing?: Action; allowBuiltin: boolean; onDone: (defined?: Action, before?: Action, notes?: string[]) => void }) {
  const [open, setOpen] = React.useState(false);
  const [key, setKey] = React.useState("");
  const [description, setDescription] = React.useState("");
  const [risk, setRisk] = React.useState("low");
  const [waitHours, setWaitHours] = React.useState("168");
  const [deliverMinutes, setDeliverMinutes] = React.useState("60");
  const [mayExecute, setMayExecute] = React.useState(false);
  const [connector, setConnector] = React.useState("webhook");
  const [url, setUrl] = React.useState("");
  const [schema, setSchema] = React.useState("");
  const [department, setDepartment] = React.useState("");
  const [fields, setFields] = React.useState<FieldRow[]>([]);
  // Facts a checker attests (docs/design-facts.md).
  const [factsSchema, setFactsSchema] = React.useState("");
  const [checkUrl, setCheckUrl] = React.useState("");
  const [factKeys, setFactKeys] = React.useState("");
  const [factPairs, setFactPairs] = React.useState("");
  const [factsMinutes, setFactsMinutes] = React.useState("15");
  const [checkSeconds, setCheckSeconds] = React.useState("300");
  const [factsOnly, setFactsOnly] = React.useState(false);
  const [claimFields, setClaimFields] = React.useState("");
  const [factsFromRecord, setFactsFromRecord] = React.useState(false);
  // Whom or what a proposal is for, and the cap per key
  // (docs/design-limits-per-key.md).
  const [keyField, setKeyField] = React.useState("");
  const [capOn, setCapOn] = React.useState(false);
  const [cap, setCap] = React.useState<AtMostRow>(startCap);
  // The schema's error shows once the field has been left or a save tried,
  // not on a dialog that has only just opened.
  const [schemaTouched, setSchemaTouched] = React.useState(false);
  // Every opening starts from the action as it is saved, so edits that
  // were cancelled never come back to be saved by accident.
  const reset = () => {
    setKey(existing?.key ?? "");
    setDescription(existing?.description ?? "");
    setRisk(existing?.risk ?? "low");
    setWaitHours(String(existing?.waitSeconds ? Number(existing.waitSeconds) / 3600 : 168));
    setDeliverMinutes(String(existing?.deliverSeconds ? Number(existing.deliverSeconds) / 60 : 60));
    setMayExecute(existing?.mayExecute ?? false);
    setConnector(existing?.connector ?? "webhook");
    setUrl(existing?.connectorUrl ?? "");
    setSchema(existing?.schemaJson ? prettyJson(existing.schemaJson) : "");
    setDepartment(existing?.department ?? "");
    setFields((existing?.fields ?? []).map((f) => ({ path: f.path, label: f.label, link: f.link })));
    setFactsSchema(existing?.factsSchemaJson ? prettyJson(existing.factsSchemaJson) : "");
    setCheckUrl(existing?.checkUrl ?? "");
    setFactKeys((existing?.factKeys ?? []).map((k) => k.public).join("\n"));
    setFactPairs((existing?.factPairs ?? []).map((p) => `${p.claim}=${p.fact}`).join("\n"));
    setFactsMinutes(String(existing?.factsValidSeconds ? Number(existing.factsValidSeconds) / 60 : 15));
    setCheckSeconds(String(existing?.checkWithinSeconds ? Number(existing.checkWithinSeconds) : 300));
    setFactsOnly(existing?.factsOnly ?? false);
    setClaimFields((existing?.claimFields ?? []).join("\n"));
    setFactsFromRecord(existing?.factsFromRecord ?? false);
    // The key field and the cap it has: a save sends them back, or they are lost.
    setKeyField(existing?.keyField ?? "");
    setCapOn(!!existing?.perKey);
    setCap(existing?.perKey ? atMostRow(existing.perKey) : startCap);
    setSchemaTouched(false);
  };
  const onOpenChange = (next: boolean) => {
    if (next) reset();
    setOpen(next);
  };
  const schemaError = (() => {
    if (!schema.trim()) return connector === "webhook" ? "Required for a webhook." : "";
    try {
      const parsed: unknown = JSON.parse(schema);
      return parsed && typeof parsed === "object" && !Array.isArray(parsed) ? "" : "A schema is a JSON object.";
    } catch {
      return "Not valid JSON.";
    }
  })();
  // A high risk action defined as data is never one a mandate may allow.
  const highWebhook = connector !== "builtin" && risk === "high";
  // A time of 0 seconds, as an empty field would give, reads to the server as
  // "not given" and is replaced by its default, so a save waits for both times.
  const seconds = (value: string, unit: number) => (value.trim() === "" ? NaN : Math.round(Number(value) * unit));
  const waitSeconds = seconds(waitHours, 3600);
  const deliverSeconds = seconds(deliverMinutes, 60);
  const fieldsProblem = fields.some((f) => fieldProblem(f, fields));
  const lines = (text: string) =>
    text
      .split(/[\n,]/)
      .map((l) => l.trim())
      .filter(Boolean);
  const pairs = lines(factPairs).map((l) => {
    const at = l.indexOf("=");
    return at < 0 ? null : { claim: l.slice(0, at).trim(), fact: l.slice(at + 1).trim() };
  });
  const factsValidSeconds = seconds(factsMinutes, 60);
  const checkWithinSeconds = seconds(checkSeconds, 1);
  const factsProblem = (() => {
    if (!factsSchema.trim()) {
      // No facts: the times are not read, and are sent as not given.
      return checkUrl.trim() || pairs.length ? "A checker and pairs need a facts schema." : "";
    }
    try {
      const parsed: unknown = JSON.parse(factsSchema);
      if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return "The facts schema is a JSON object.";
    } catch {
      return "The facts schema is not valid JSON.";
    }
    if (checkUrl.trim() && lines(factKeys).length === 0) return "A checker needs its public key.";
    if (pairs.some((p) => !p || !p.claim || !p.fact)) return "Write each pair as claim=fact, such as amount=amount_paid.";
    if (!(Number.isSafeInteger(factsValidSeconds) && factsValidSeconds > 0) || !(Number.isSafeInteger(checkWithinSeconds) && checkWithinSeconds > 0))
      return "Give how long facts hold and how long a check may take.";
    if (checkWithinSeconds > factsValidSeconds) return "A check may not take longer than its facts hold.";
    return "";
  })();
  const keyPath = keyField.trim();
  // What the schema would let a key field be, to pick from.
  const keyCandidates = keyFieldCandidates(schema);
  // The cap as it is sent: only with a key field, and only when asked for.
  const capValue = keyPath && capOn ? atMostOf(cap) : null;
  const capCountBad = wholeCount(cap.count) === null;
  const capWindowBad = windowSecondsOf(cap.amount, cap.unit) === null;
  // What is wrong with the key field itself, and then with its cap.
  const keyFieldProblem = !keyPath
    ? ""
    : !dottedPath.test(keyPath)
      ? "A key field is a path of dotted keys, such as customer_id."
      : !schema.trim()
        ? "A key field needs a payload schema that requires it."
        : "";
  const capProblem = !keyPath || !capOn ? "" : capCountBad ? "A cap is a whole number, 1 or more." : capWindowBad ? "A window is in whole minutes, from 1 minute to 366 days." : "";
  const keyProblem = keyFieldProblem || capProblem;
  const timesProblem = !(Number.isSafeInteger(waitSeconds) && waitSeconds > 0) || !(Number.isSafeInteger(deliverSeconds) && deliverSeconds > 0) ? "Give how long it waits and how soon it is carried out." : "";
  const define = useMutation({
    mutationFn: () =>
      api.actions.defineAction({
        key: key.trim(),
        description,
        risk,
        waitSeconds: BigInt(waitSeconds),
        deliverSeconds: BigInt(deliverSeconds),
        mayExecute: mayExecute && !highWebhook,
        connector,
        connectorUrl: connector === "webhook" ? url.trim() : "",
        schemaJson: schema.trim(),
        department,
        // Every save sends the fields: defining replaces them, so a save
        // without them would clear them.
        fields: fields.map((f) => ({ path: f.path.trim(), label: f.label.trim(), link: f.link.trim() })),
        // The same for facts.
        factsSchemaJson: factsSchema.trim(),
        checkUrl: checkUrl.trim(),
        factKeys: lines(factKeys),
        factPairs: pairs.flatMap((p) => (p ? [p] : [])),
        // A time is sent only with facts, after factsProblem has held it to a
        // whole positive number; without facts, 0 is "not given".
        factsValidSeconds: factsSchema.trim() ? BigInt(factsValidSeconds) : 0n,
        checkWithinSeconds: factsSchema.trim() ? BigInt(checkWithinSeconds) : 0n,
        factsOnly: !!factsSchema.trim() && factsOnly,
        claimFields: factsSchema.trim() && factsOnly ? lines(claimFields) : [],
        factsFromRecord: !!factsSchema.trim() && factsFromRecord,
        // And for the key field and its cap: both are replaced on every
        // define, so a save without them would leave the action with neither.
        keyField: keyPath,
        perKey: capValue ?? undefined,
      }),
    onSuccess: (response) => {
      toast.success(existing ? "Action updated" : "Action defined");
      setOpen(false);
      onDone(response.action, existing, response.notes);
    },
    onError: (error) => toast.error("Could not define", { description: errorText(error) }),
  });
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogTrigger asChild>
        {existing ? (
          <Button variant="secondary" size="sm">
            Edit
          </Button>
        ) : (
          <Button>
            <Plus /> Define an action
          </Button>
        )}
      </DialogTrigger>
      <DialogContent
        keepOnOutsideClick
        className="w-[min(820px,calc(100vw-32px))]"
        title={existing ? `Edit ${existing.key}` : "Define an action"}
        description="What an agent may propose, and the connector that carries a decision out."
      >
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault();
            // A save shows what is wrong with the schema instead of sending it.
            setSchemaTouched(true);
            if (schemaError || timesProblem || fieldsProblem || factsProblem || keyProblem) return;
            define.mutate();
          }}
        >
          <div className="grid gap-x-6 gap-y-4 md:grid-cols-2">
            <div className="flex flex-col gap-4">
              <Field label="Key" htmlFor="action-key" hint="Dotted lower case, such as tickets.create.">
                <Input id="action-key" value={key} onChange={(e) => setKey(e.target.value)} disabled={!!existing} />
              </Field>
              <Field label="Description" htmlFor="action-description" hint="Heads each proposal in the inbox and is shown to agents. Say what happens, such as “Open a ticket in the helpdesk.”">
                <Input id="action-description" value={description} onChange={(e) => setDescription(e.target.value)} />
              </Field>
              <div className="grid grid-cols-2 gap-4">
                <Field label="Risk" htmlFor="action-risk" hint="High always waits for a person.">
                  <Select
                    id="action-risk"
                    value={risk}
                    onValueChange={setRisk}
                    options={[
                      { value: "low", label: "Low" },
                      { value: "medium", label: "Medium" },
                      { value: "high", label: "High" },
                    ]}
                  />
                </Field>
                <Field
                  label="Without a person?"
                  htmlFor="action-delegable"
                  hint={highWebhook ? "Not for high risk: a person always decides." : "Yes: a mandate may let it run without a person."}
                >
                  <Select
                    id="action-delegable"
                    value={mayExecute && !highWebhook ? "yes" : "no"}
                    onValueChange={(v) => setMayExecute(v === "yes")}
                    disabled={highWebhook}
                    options={[
                      { value: "no", label: "No, a person decides" },
                      { value: "yes", label: "Yes, under a mandate" },
                    ]}
                  />
                </Field>
                <Field label="Waits up to, hours" htmlFor="action-wait" hint="Then the proposal expires. 1 minute to 720 hours.">
                  <Input id="action-wait" type="number" required min={1 / 60} max={720} step="any" value={waitHours} onChange={(e) => setWaitHours(e.target.value)} />
                </Field>
                <Field label="Carried out within, minutes" htmlFor="action-deliver" hint="After a decision. 2 to 10080.">
                  <Input id="action-deliver" type="number" required min={2} max={10080} step="any" value={deliverMinutes} onChange={(e) => setDeliverMinutes(e.target.value)} />
                </Field>
              </div>
              {timesProblem ? (
                <p id="action-times-problem" className="-mt-2 text-[12px] text-danger-ink">
                  {timesProblem}
                </p>
              ) : null}
            </div>
            <div className="flex flex-col gap-4">
              <Field label="Connector" htmlFor="action-connector">
                <Select
                  id="action-connector"
                  value={connector}
                  onValueChange={setConnector}
                  options={[
                    { value: "webhook", label: "Webhook (signed delivery)" },
                    { value: "none", label: "Not connected yet (dry runs only)" },
                  ].concat(
                    allowBuiltin || connector === "builtin" ? [{ value: "builtin", label: "Built-in code of this server" }] : [],
                  )}
                />
              </Field>
              {connector === "none" ? (
                <p className="-mt-2 text-[12px] text-muted">
                  Only an agent in dry run may propose it, and what a mandate would allow is recorded. Nothing of it is approved or carried out until you
                  define it again with a webhook.
                </p>
              ) : null}
              {connector === "webhook" ? (
                <Field label="Webhook URL" htmlFor="action-url">
                  <Input id="action-url" type="url" inputMode="url" value={url} onChange={(e) => setUrl(e.target.value)} placeholder="https://helpdesk.example/hooks/mandate" />
                </Field>
              ) : null}
              <Field
                label="Payload schema (JSON Schema)"
                htmlFor="action-schema"
                hint={
                  <>
                    {connector === "webhook" ? "Required for a webhook. " : "Optional. "}Agents see it; proposals and edits are held to it.
                    {schemaTouched && schemaError ? <span className="mt-1 block text-danger-ink">{schemaError}</span> : null}
                  </>
                }
              >
                <Textarea
                  id="action-schema"
                  value={schema}
                  onChange={(e) => setSchema(e.target.value)}
                  onBlur={() => setSchemaTouched(true)}
                  aria-invalid={schemaTouched && !!schemaError}
                  className="font-mono text-[12px]"
                  rows={5}
                  placeholder={'{\n  "type": "object",\n  "required": ["subject"],\n  "properties": { "subject": { "type": "string" } }\n}'}
                />
              </Field>
              {/* The department limits nothing yet: it is kept, and shown only where one was set. */}
              {existing?.department ? (
                <Field label="Department" htmlFor="action-department" hint="A label; it limits nothing.">
                  <Input id="action-department" value={department} onChange={(e) => setDepartment(e.target.value)} placeholder="optional" />
                </Field>
              ) : null}
            </div>
          </div>
          <fieldset className="flex flex-col gap-3">
            <legend className="text-[13.5px] font-medium">What a proposal is for</legend>
            <Field
              label="Key field, optional"
              htmlFor="action-key-field"
              hint="The payload field that says whom or what a proposal is for, such as customer_id: an id the receiver acts on, in one fixed form. The schema must require it, as a string or an integer."
            >
              <Input
                id="action-key-field"
                value={keyField}
                onChange={(e) => setKeyField(e.target.value)}
                placeholder="customer_id"
                className="font-mono text-[12px]"
                spellCheck={false}
                aria-invalid={!!keyFieldProblem}
                aria-describedby={keyFieldProblem ? "action-key-problem" : undefined}
              />
            </Field>
            {keyCandidates.length > 0 ? (
              <div className="-mt-1 flex flex-col gap-1.5 text-[12.5px]">
                <p className="text-muted">Fields the schema requires as a string or an integer. Click one to use it.</p>
                <ul className="flex flex-wrap gap-1.5" aria-label="Fields the key field can be">
                  {keyCandidates.map((c) => (
                    <li key={c.path}>
                      <button
                        type="button"
                        onClick={() => setKeyField(c.path)}
                        className="inline-flex min-h-10 items-center gap-1.5 rounded-[var(--radius-control)] border border-border bg-surface px-2 py-0.5 hover:bg-sunken focus-visible:outline-2 focus-visible:outline-accent sm:min-h-8"
                      >
                        <span className="font-mono text-[12px]">{c.path}</span>
                        <span className="text-muted">{c.type}</span>
                      </button>
                    </li>
                  ))}
                </ul>
              </div>
            ) : null}
            {keyPath && !keyFieldProblem && !schemaError && !keyCandidates.some((c) => c.path === keyPath) ? (
              <p className="-mt-1 text-[12.5px] text-muted">
                This schema does not seem to require {keyPath} as a string or an integer. A save is refused if it does not.
              </p>
            ) : null}
            {existing?.keyField && keyPath !== existing.keyField ? (
              <p className="-mt-1 text-[12.5px] text-muted">
                {keyPath
                  ? `A new key field starts the counts per key again: what was carried out before is named by ${existing.keyField}.`
                  : "Without a key field the action has no cap per key, and its proposals are no longer counted per key."}
              </p>
            ) : null}
            {/* The cap is asked for only once there is a key to count by. */}
            {keyPath ? (
              <div className="flex flex-col gap-3">
                <label className="flex items-start gap-2 text-[13.5px]">
                  <input type="checkbox" className="mt-0.5" checked={capOn} onChange={(e) => setCapOn(e.target.checked)} />
                  <span>
                    <span className="font-medium">Cap how many are carried out per key without a person.</span> One cap for the action: it holds every
                    mandate that covers it.
                  </span>
                </label>
                {capOn ? (
                  <>
                    <div className="grid grid-cols-2 gap-4 sm:grid-cols-3">
                      <Field label="At most, per key" htmlFor="action-cap-count" className="col-span-2 sm:col-span-1">
                        <Input
                          id="action-cap-count"
                          type="number"
                          min={1}
                          step={1}
                          value={cap.count}
                          onChange={(e) => setCap({ ...cap, count: e.target.value })}
                          aria-invalid={capCountBad}
                          aria-describedby={capProblem ? "action-key-problem action-cap-meaning" : "action-cap-meaning"}
                        />
                      </Field>
                      <Field label="Within" htmlFor="action-cap-window">
                        <Input
                          id="action-cap-window"
                          type="number"
                          min={1}
                          step="any"
                          value={cap.amount}
                          onChange={(e) => setCap({ ...cap, amount: e.target.value })}
                          aria-invalid={capWindowBad}
                          aria-describedby={capProblem ? "action-key-problem action-cap-meaning" : "action-cap-meaning"}
                        />
                      </Field>
                      <Field label="Unit of the window" htmlFor="action-cap-unit">
                        <Select id="action-cap-unit" value={cap.unit} onValueChange={(unit) => setCap({ ...cap, unit: unit as AtMostRow["unit"] })} options={windowUnits} />
                      </Field>
                    </div>
                    <p id="action-cap-meaning" className="-mt-1 text-[12.5px] text-muted">
                      {capValue
                        ? `No mandate lets more than ${String(capValue.count)} through for one ${keyPath} within ${windowLabel(capValue.windowSeconds)}; a person can still approve.`
                        : "No mandate lets more than that through for one key within the window; a person can still approve."}
                    </p>
                  </>
                ) : null}
              </div>
            ) : null}
            {keyProblem ? (
              <p id="action-key-problem" className="-mt-1 text-[12px] text-danger-ink">
                {keyProblem}
              </p>
            ) : null}
          </fieldset>
          <FieldsEditor fields={fields} onChange={setFields} />
          <details open={!!existing?.factsSchemaJson} className="rounded-md border border-border p-3">
            <summary className="cursor-pointer text-[13.5px] font-medium">Facts a system attests</summary>
            <p className="mt-1 text-[12.5px] text-muted">
              Before a mandate decides, pgmandate asks a checker, which reads the system's own records and signs what it finds with its key. A claim in the
              payload that disagrees with the fact it is paired with leaves the proposal to a person. The checker is read-only and need not be the
              connector.
            </p>
            <div className="mt-3 grid gap-x-6 gap-y-4 md:grid-cols-2">
              <div className="flex flex-col gap-4">
                <Field label="Facts schema (JSON Schema)" htmlFor="action-facts-schema" hint="The facts the checker answers with. Empty: no facts, no check.">
                  <Textarea
                    id="action-facts-schema"
                    value={factsSchema}
                    onChange={(e) => setFactsSchema(e.target.value)}
                    className="font-mono text-[12px]"
                    rows={4}
                    placeholder={'{\n  "type": "object",\n  "properties": { "amount_paid": { "type": "number" } }\n}'}
                  />
                </Field>
                <Field label="Checker URL" htmlFor="action-check-url" hint="Where checks go. Empty with a facts schema: every proposal waits for a person.">
                  <Input id="action-check-url" type="url" inputMode="url" value={checkUrl} onChange={(e) => setCheckUrl(e.target.value)} placeholder="https://orders.example/check" />
                </Field>
              </div>
              <div className="flex flex-col gap-4">
                <Field label="Checker's public keys" htmlFor="action-fact-keys" hint="Ed25519, standard base64, one a line. Two at once for a rotation.">
                  <Textarea id="action-fact-keys" value={factKeys} onChange={(e) => setFactKeys(e.target.value)} className="font-mono text-[12px]" rows={2} />
                </Field>
                <Field label="Claims paired with facts" htmlFor="action-fact-pairs" hint="claim=fact, one a line, such as amount=amount_paid. Pair a field only where the agent always claims it.">
                  <Textarea id="action-fact-pairs" value={factPairs} onChange={(e) => setFactPairs(e.target.value)} className="font-mono text-[12px]" rows={2} />
                </Field>
                <div className="grid grid-cols-2 gap-4">
                  <Field label="Facts hold, minutes" htmlFor="action-facts-valid" hint="For a mandate. 1 to 1440.">
                    <Input id="action-facts-valid" type="number" min={1} max={1440} step="any" value={factsMinutes} onChange={(e) => setFactsMinutes(e.target.value)} />
                  </Field>
                  <Field label="A check takes at most, seconds" htmlFor="action-check-within" hint="Retries included. 15 to 3600.">
                    <Input id="action-check-within" type="number" min={15} max={3600} step="1" value={checkSeconds} onChange={(e) => setCheckSeconds(e.target.value)} />
                  </Field>
                </div>
              </div>
            </div>
            <div className="mt-3 flex flex-col gap-2 text-[13.5px]">
              <label className="flex items-start gap-2">
                <input type="checkbox" className="mt-0.5" checked={factsOnly} onChange={(e) => setFactsOnly(e.target.checked)} />
                <span>
                  <span className="font-medium">Decide on facts only.</span> Conditions of mandates covering it read facts and the action, and of the
                  payload only the fields below.
                </span>
              </label>
              {factsOnly ? (
                <Field label="Payload fields a condition may still read" htmlFor="action-claim-fields" hint="One a line, such as category. Empty: none.">
                  <Textarea id="action-claim-fields" value={claimFields} onChange={(e) => setClaimFields(e.target.value)} className="font-mono text-[12px]" rows={2} />
                </Field>
              ) : null}
              <label className="flex items-start gap-2">
                <input type="checkbox" className="mt-0.5" checked={factsFromRecord} onChange={(e) => setFactsFromRecord(e.target.checked)} />
                <span>
                  <span className="font-medium">Facts from the system of record.</span> A live proposal is allowed without a person only on facts read
                  from the system of record, not from a copy. Dry runs may use a copy.
                </span>
              </label>
            </div>
            {existing?.checkAudience ? (
              <p className="mt-3 text-[12.5px] text-muted">
                Check audience <code className="font-mono">{existing.checkAudience}</code>: configure the checker with it and the tenant id. A new URL gives a new one.
              </p>
            ) : null}
            {factsProblem ? (
              <p id="action-facts-problem" className="mt-2 text-[12px] text-danger-ink">
                {factsProblem}
              </p>
            ) : null}
          </details>
          {existing?.connector === "webhook" && connector === "none" ? (
            <p className="text-[13px] text-danger-ink">
              Not connected, every live proposal of it that waits can only be rejected. A decision still waiting to be delivered ends without being sent
              (or unknown, if an attempt may have reached the receiver) when it is tried while the action is not connected; connected again first, it goes
              to the new webhook.
            </p>
          ) : null}
          {existing?.connector === "webhook" && connector === "webhook" && url.trim() !== existing.connectorUrl ? (
            <p className="text-[13px] text-muted">
              A new URL gives the action a new audience: the receiver at the old one accepts nothing more, and the new one must be told the new audience.
            </p>
          ) : null}
          <div className="flex flex-wrap items-center justify-end gap-2">
            {/* What holds Save back, when it is not said at its field already. */}
            {!key.trim() || fieldsProblem ? (
              <p id="action-save-reason" className="mr-auto text-[12.5px] text-muted">
                {!key.trim() ? "Give the action a key." : "Finish or remove the field that is not complete."}
              </p>
            ) : null}
            <Button type="button" variant="ghost" onClick={() => setOpen(false)}>
              Cancel
            </Button>
            <Button
              type="submit"
              loading={define.isPending}
              disabled={!key.trim() || !!timesProblem || fieldsProblem || !!factsProblem || !!keyProblem || (schemaTouched && !!schemaError)}
              aria-describedby={!key.trim() || fieldsProblem ? "action-save-reason" : timesProblem ? "action-times-problem" : keyProblem ? "action-key-problem" : factsProblem ? "action-facts-problem" : undefined}
            >
              Save
            </Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function ActionRow({
  action,
  isOwner,
  allowBuiltin,
  savedNotes,
  onChanged,
}: {
  action: Action;
  isOwner: boolean;
  allowBuiltin: boolean;
  /** What the last save of this action said that did not stop it, until the next save. */
  savedNotes: string[];
  onChanged: (defined?: Action, before?: Action, notes?: string[]) => void;
}) {
  // Marked when a link names it (#action-<key>); :target misses a link
  // followed inside the app.
  const linked = useLocation().hash === `#action-${action.key}`;
  const [confirming, setConfirming] = React.useState(false);
  const removeTrigger = useFocusBack(confirming);
  const queryClient = useQueryClient();
  const remove = useMutation({
    mutationFn: () => api.actions.removeAction({ key: action.key }),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["actions"] });
      toast.success(`${action.key} removed`);
      // The row goes from the list: focus goes to the list's heading.
      document.getElementById("actions-heading")?.focus();
    },
    onError: (error) => toast.error("Could not remove", { description: errorText(error) }),
  });
  return (
    <li
      id={`action-${action.key}`}
      className={cn("scroll-mt-4 border-t border-border px-5 py-4 first:border-t-0", linked && "bg-selected")}
      aria-current={linked || undefined}
    >
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="flex min-w-0 basis-full flex-wrap items-center gap-2 sm:basis-0 sm:flex-1">
          <h3 className="font-mono text-[13px] text-accent">{action.key}</h3>
          <RiskBadge risk={action.risk} />
          <Badge tone="neutral">waits up to {durationLabel(action.waitSeconds)}</Badge>
          <Badge tone={action.mayExecute ? "success" : "neutral"}>{action.mayExecute ? "may run without a person" : "a person always decides"}</Badge>
          {action.builtinOnly ? <Badge tone="neutral">built in</Badge> : null}
          {action.connector === "none" ? <Badge tone="neutral">not connected</Badge> : null}
          {action.removedAt ? <Badge tone="neutral">removed</Badge> : null}
        </div>
        {isOwner && !action.removedAt ? (
          <div className="flex gap-2 sm:shrink-0">
            <DefineActionDialog existing={action} allowBuiltin={allowBuiltin} onDone={onChanged} />
            {action.builtinOnly ? null : confirming ? (
              <>
                {/* Cancel takes the trigger's place, so the click that armed this never lands on the danger button. */}
                <Button variant="danger" size="sm" onClick={singleClick(() => remove.mutate())} loading={remove.isPending}>
                  Remove now
                </Button>
                <Button variant="ghost" size="sm" autoFocus onClick={() => setConfirming(false)}>
                  Cancel
                </Button>
              </>
            ) : (
              <Button variant="secondary" size="sm" ref={removeTrigger()} onClick={() => setConfirming(true)}>
                Remove
              </Button>
            )}
          </div>
        ) : null}
      </div>
      {confirming ? (
        <p className="mt-2 text-[13px] text-danger-ink" role="status">
          Agents can no longer propose {action.key}, from now on. Its proposals that wait can then only be rejected; its record stays.
        </p>
      ) : null}
      {action.description ? <p className="mt-1 text-[13.5px]">{action.description}</p> : null}
      <p className="mt-1 flex flex-wrap items-center gap-x-1.5 text-[12.5px] text-muted">
        <Webhook className="size-3.5" aria-hidden />
        {action.connector === "webhook" ? `delivered to ${hostOf(action.connectorUrl)}` : action.connector === "none" ? "not connected yet: dry runs only" : "builtin code"}
        {action.checkUrl ? (
          <>
            <span aria-hidden>·</span>
            <ShieldCheck className="size-3.5" aria-hidden />
            facts checked at {hostOf(action.checkUrl)}
          </>
        ) : null}
        {action.department ? ` · ${action.department}` : ""}
      </p>
      {/* Whom or what a proposal is for, and the cap that holds every mandate. */}
      {action.keyField ? (
        <p className="mt-1 flex items-start gap-x-1.5 text-[12.5px] text-muted">
          <KeyRound className="mt-0.5 size-3.5 shrink-0" aria-hidden />
          <span className="min-w-0 [overflow-wrap:anywhere]">
            {action.perKey ? perKeyText(action.keyField, action.perKey) : `A proposal is for its ${action.keyField}; no cap per key`}
          </span>
        </p>
      ) : null}
      {action.keyNotes.length > 0 ? (
        <ul className="mt-1 flex flex-col gap-0.5 text-[12.5px] text-warning-ink" aria-label={`Notes on the key field of ${action.key}`}>
          {action.keyNotes.map((note) => (
            <li key={note} className="flex items-start gap-1.5">
              <Info className="mt-0.5 size-3.5 shrink-0" aria-hidden />
              <span>
                <span className="font-medium">Note:</span> {note}
              </span>
            </li>
          ))}
        </ul>
      ) : null}
      {savedNotes.length > 0 ? (
        <div className="mt-1 flex flex-col gap-0.5 text-[12.5px]" role="status">
          {savedNotes.map((note) => (
            <p key={note} className="flex items-start gap-1.5">
              <Info className="mt-0.5 size-3.5 shrink-0 text-muted" aria-hidden />
              <span className="min-w-0 [overflow-wrap:anywhere]">
                <span className="font-medium">Saved.</span> {note}
                {/* A stricter action leaves a mandate's example that must be allowed waiting: the mandate is where it is changed. */}
                {/ has an example that no longer holds: /.test(note) ? (
                  <>
                    {" "}
                    <Link to="/mandates" className="underline underline-offset-2">
                      See the mandates
                    </Link>
                  </>
                ) : null}
              </span>
            </p>
          ))}
        </div>
      ) : null}
      <div className="mt-1 flex flex-wrap items-center gap-x-4 text-[13px]">
        <Link to={`/inbox?view=history&action=${encodeURIComponent(action.key)}`} className="inline-flex min-h-10 items-center sm:min-h-0 underline underline-offset-2">
          Its proposals
        </Link>
        {action.connectorUrl || action.audience || action.checkUrl ? (
          <details className="group min-w-0 max-w-full basis-full sm:basis-auto sm:open:basis-full">
            <summary className="flex min-h-10 cursor-pointer list-none items-center gap-1 text-muted hover:text-foreground">
              <ChevronRight className="size-3.5 transition-transform group-open:rotate-90" aria-hidden />
              Technical details
            </summary>
            <div className="mt-1 flex flex-col gap-2 pb-1">
              {action.connectorUrl ? <Snippet title="Delivered to" text={action.connectorUrl} /> : null}
              {action.audience ? <Snippet title="Receiver audience" text={action.audience} /> : null}
              {action.checkUrl ? <Snippet title="Checker" text={action.checkUrl} /> : null}
              {action.checkAudience ? <Snippet title="Check audience" text={action.checkAudience} /> : null}
            </div>
          </details>
        ) : null}
      </div>
    </li>
  );
}

export function ActionsPage() {
  // Keyed on the tenant, so a receiver's details never stay on screen for
  // the next tenant.
  const tenantId = useSession().tenant?.tenantId;
  return <TenantActionsPage key={tenantId} />;
}

function TenantActionsPage() {
  const session = useSession();
  const queryClient = useQueryClient();
  const actions = useQuery({ queryKey: ["actions"], queryFn: () => api.actions.listActions({}) });
  // A link to one action (#action-<key>) scrolls to it once it is there.
  const scrolledTo = React.useRef("");
  React.useEffect(() => {
    const target = window.location.hash.slice(1);
    if (!target.startsWith("action-") || scrolledTo.current === target || !actions.data) return;
    const row = document.getElementById(target);
    if (!row) return;
    row.scrollIntoView({ block: "center" });
    scrolledTo.current = target;
  }, [actions.data]);
  // A webhook defined, or moved to a new audience: its receiver must be told.
  const [receiverFor, setReceiverFor] = React.useState<Action | null>(null);
  // The built-in connector is offered only where this server has built-in actions.
  const allowBuiltin = (actions.data?.actions ?? []).some((a) => a.builtinOnly || a.connector === "builtin");
  // What the last save said that did not stop it, such as a key field that
  // changed starting the counts per key again: on the action's card, until
  // the next save.
  const [saved, setSaved] = React.useState<{ key: string; notes: string[] } | null>(null);
  const onActionChanged = (defined?: Action, before?: Action, notes?: string[]) => {
    setSaved(defined && notes?.length ? { key: defined.key, notes } : null);
    queryClient.invalidateQueries({ queryKey: ["actions"] });
    queryClient.invalidateQueries({ queryKey: ["agents", "explain"] });
    // A mandate's examples are judged against the actions as they are now.
    queryClient.invalidateQueries({ queryKey: ["mandates"] });
    queryClient.invalidateQueries({ queryKey: ["overview"] });
    // A new audience, for the receiver or the checker, is shown at once: it
    // is what they are configured with.
    if ((defined?.audience && defined.audience !== before?.audience) || (defined?.checkAudience && defined.checkAudience !== before?.checkAudience)) {
      setReceiverFor(defined);
    }
  };
  return (
    <div>
      <PageHeader
        eyebrow={
          <>
            <Webhook className="size-3.5" /> What can be carried out
          </>
        }
        title="Actions"
      />
      <div className="flex max-w-4xl flex-col gap-4 px-6 py-6 lg:px-8">
        <section className="flex flex-col gap-4">
          <div className="flex items-center justify-between">
            <SectionLabel as="h2" id="actions-heading">
              Actions{actions.data ? ` · ${actions.data.actions.length}` : ""}
            </SectionLabel>
            {session.isOwner ? <DefineActionDialog allowBuiltin={allowBuiltin} onDone={onActionChanged} /> : null}
          </div>
          <p className="text-[14px] text-muted">
            What agents may propose. A decision on a webhook action is delivered to its URL, signed with this server's key and addressed to the
            action's audience.
          </p>
          {receiverFor ? (
            <Card className="border-accent/60 p-5">
              <p className="font-serif text-[18px]">{receiverFor.checkAudience && !receiverFor.audience ? "Tell the checker" : receiverFor.checkAudience ? "Tell the receiver and the checker" : "Tell the receiver"}</p>
              <p className="mt-1 text-[13.5px] text-muted">
                {receiverFor.audience ? `The receiver at ${receiverFor.connectorUrl} accepts only deliveries for this tenant and its audience. ` : ""}
                {receiverFor.checkAudience ? `The checker at ${receiverFor.checkUrl} answers only checks for this tenant and its audience. ` : ""}
                Each verifies what pgmandate sends with the published keys. None of them is a secret.
              </p>
              <div className="mt-3 flex flex-col gap-3">
                {session.tenant ? <Snippet title="Tenant" text={session.tenant.tenantId} /> : null}
                {receiverFor.audience ? <Snippet title="Receiver audience" text={receiverFor.audience} /> : null}
                {receiverFor.checkAudience ? <Snippet title="Check audience" text={receiverFor.checkAudience} /> : null}
                <Snippet title="Keys" text={`${window.location.origin}/.well-known/pgmandate-keys`} />
                {/* A checker can be tried before one exists (docs/design-checker-standin.md). */}
                {receiverFor.checkAudience && session.tenant ? (
                  <div>
                    <Snippet
                      title="To try it before a checker exists"
                      text={`pgmandate checker -tenant ${session.tenant.tenantId} -audience ${receiverFor.checkAudience} -facts facts.json`}
                    />
                    <p className="mt-1.5 text-[12.5px] text-muted">
                      A stand-in that answers from a file of records you write. It signs with the key <code className="font-mono text-[12px]">pgmandate checker key</code>{" "}
                      made, which is the key to give this action. Not for production.
                    </p>
                  </div>
                ) : null}
              </div>
              <div className="mt-4 flex justify-end">
                <Button size="sm" onClick={() => setReceiverFor(null)}>
                  Done
                </Button>
              </div>
            </Card>
          ) : null}
          {actions.isError && actions.data ? <StaleNote error={actions.error} /> : null}
          {actions.isPending ? (
            <Skeleton className="h-24" />
          ) : !actions.data ? (
            <ErrorState error={actions.error} onRetry={() => actions.refetch()} />
          ) : actions.data.actions.length === 0 ? (
            <EmptyState icon={<Webhook />} title="No actions yet">
              Define what agents may propose, and where a decision is delivered.
            </EmptyState>
          ) : (
            <Card>
              <ul>
                {actions.data.actions.map((action) => (
                  <ActionRow
                    key={action.key}
                    action={action}
                    isOwner={session.isOwner}
                    allowBuiltin={allowBuiltin}
                    savedNotes={saved?.key === action.key ? saved.notes : []}
                    onChanged={onActionChanged}
                  />
                ))}
              </ul>
            </Card>
          )}
        </section>
      </div>
    </div>
  );
}
