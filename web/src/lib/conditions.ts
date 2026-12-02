// What a condition on a mandate may name, read from the schemas of the
// actions it would cover: so a person writing one picks a field rather than
// guessing its path. The server checks the condition itself
// (MandateService.CheckCondition); this only lists and suggests.

export type ConditionField = {
  // The path as a condition names it: payload.amount, facts.amount_paid.
  path: string;
  // The JSON type a value is compared as: number, string or boolean.
  type: "number" | "string" | "boolean";
  // The values a string may take, when the schema lists them.
  values: string[];
  // The owner's label for the field, when an action shows it to reviewers.
  label: string;
  // The actions that have it; all of them when every covered action does.
  actions: string[];
};

type CoveredAction = {
  key: string;
  schemaJson: string;
  factsSchemaJson: string;
  fields: { path: string; label: string }[];
};

type Schema = { type?: string | string[]; properties?: Record<string, Schema>; enum?: unknown[] };

const maxDepth = 3;

function parse(json: string): Schema | null {
  if (!json.trim()) return null;
  try {
    const schema = JSON.parse(json) as unknown;
    return schema && typeof schema === "object" && !Array.isArray(schema) ? (schema as Schema) : null;
  } catch {
    return null;
  }
}

function typeOf(schema: Schema): ConditionField["type"] | "object" | null {
  const types = (Array.isArray(schema.type) ? schema.type : [schema.type]).filter((t) => t && t !== "null");
  if (types.length !== 1) return null;
  const t = types[0];
  if (t === "integer" || t === "number") return "number";
  if (t === "string" || t === "boolean" || t === "object") return t;
  return null;
}

// Every field a value can be compared at, nested objects walked a few
// levels down; arrays and fields of no single type are left out, since a
// condition cannot compare them with a value.
function walk(schema: Schema, prefix: string, depth: number, out: { path: string; type: ConditionField["type"]; values: string[] }[]) {
  for (const [name, sub] of Object.entries(schema.properties ?? {})) {
    if (!sub || typeof sub !== "object" || !/^[A-Za-z_][A-Za-z0-9_]*$/.test(name)) continue;
    const path = `${prefix}.${name}`;
    const type = typeOf(sub);
    if (type === "object") {
      if (depth < maxDepth) walk(sub, path, depth + 1, out);
    } else if (type) {
      const values = type === "string" && Array.isArray(sub.enum) ? sub.enum.filter((v): v is string => typeof v === "string") : [];
      out.push({ path, type, values });
    }
  }
}

// The fields of the covered actions, payload first, each once, with the
// actions that have it. Also the actions with no payload schema: any field
// may be named for them, and nothing can be listed or checked.
export function conditionFields(covered: CoveredAction[]): { fields: ConditionField[]; unschemed: string[] } {
  const byPath = new Map<string, ConditionField>();
  const unschemed: string[] = [];
  for (const action of covered) {
    const payload = parse(action.schemaJson);
    if (!payload?.properties) unschemed.push(action.key);
    const found: { path: string; type: ConditionField["type"]; values: string[] }[] = [];
    if (payload) walk(payload, "payload", 1, found);
    const facts = parse(action.factsSchemaJson);
    if (facts) walk(facts, "facts", 1, found);
    for (const f of found) {
      const label = action.fields.find((s) => `payload.${s.path}` === f.path)?.label ?? "";
      const known = byPath.get(f.path);
      if (known) {
        known.actions.push(action.key);
        if (!known.label) known.label = label;
        known.values = [...new Set(known.values.concat(f.values))];
      } else {
        byPath.set(f.path, { ...f, label, actions: [action.key] });
      }
    }
  }
  const fields = [...byPath.values()].sort((a, b) => {
    const facts = Number(a.path.startsWith("facts.")) - Number(b.path.startsWith("facts."));
    return facts || a.path.localeCompare(b.path);
  });
  return { fields, unschemed };
}

// A comparison to start from for a field, with a value of its type.
export function exampleFor(field: ConditionField): string {
  switch (field.type) {
    case "number":
      return `${field.path} <= 100`;
    case "boolean":
      return `${field.path} == false`;
    default:
      return field.values.length > 1
        ? `${field.path} in [${field.values.slice(0, 2).map((v) => JSON.stringify(v)).join(", ")}]`
        : `${field.path} == ${JSON.stringify(field.values[0] ?? "value")}`;
  }
}
