// JSON as the server wrote it, re-indented without ever becoming JS values.
// JSON.parse turns every number into a float64, so 9007199254740993 would
// show as 9007199254740992 and 1e400 as null, while the server keeps the
// agent's numbers exactly: the person would approve one value and the
// receiver be sent another. Here each token is copied through as written,
// and JSON.parse is used only to check that the text is JSON at all.

function isJson(text: string) {
  try {
    JSON.parse(text);
    return true;
  } catch {
    return false;
  }
}

function isSpace(c: string | undefined) {
  return c === " " || c === "\t" || c === "\n" || c === "\r";
}

/** Valid JSON text laid out with the given indent; "" gives it on one line with no spaces. */
function layout(text: string, indent: string) {
  let out = "";
  let depth = 0;
  const newline = () => (indent ? "\n" + indent.repeat(depth) : "");
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if (c === '"') {
      let end = i + 1;
      while (text[end] !== '"') end += text[end] === "\\" ? 2 : 1;
      out += text.slice(i, end + 1);
      i = end;
    } else if (c === "{" || c === "[") {
      const close = c === "{" ? "}" : "]";
      let next = i + 1;
      while (isSpace(text[next])) next++;
      if (text[next] === close) {
        out += c + close;
        i = next;
      } else {
        depth++;
        out += c + newline();
      }
    } else if (c === "}" || c === "]") {
      depth--;
      out += newline() + c;
    } else if (c === ",") {
      out += "," + newline();
    } else if (c === ":") {
      out += indent ? ": " : ":";
    } else if (!isSpace(c)) {
      out += c;
    }
  }
  return out;
}

/** Pretty JSON with every number and string exactly as written, or the text as is when it is not JSON. */
export function prettyJson(text: string) {
  return isJson(text) ? layout(text, "  ") : text;
}

/** JSON on one line with every number and string exactly as written, or the text as is when it is not JSON. */
export function compactJson(text: string) {
  return isJson(text) ? layout(text, "") : text;
}

/** Whether two JSON texts are the same JSON written with different whitespace; numbers are compared as written. */
export function sameJson(a: string, b: string) {
  return isJson(a) && isJson(b) && layout(a, "") === layout(b, "");
}

/**
 * The members of a JSON object as written: each key, and its value's text
 * exactly as it stands in the compact JSON, so a number keeps every digit;
 * null when the text is not an object.
 */
function membersOf(json: string): [string, string][] | null {
  const text = compactJson(json);
  if (!text.startsWith("{") || !text.endsWith("}")) return null;
  const members: [string, string][] = [];
  let depth = 0;
  let start = 1;
  const add = (member: string) => {
    if (!member) return;
    // A member is "key":value; the key is a JSON string, so its end is the
    // first unescaped quote after the opening one.
    let end = 1;
    while (member[end] !== '"') end += member[end] === "\\" ? 2 : 1;
    members.push([JSON.parse(member.slice(0, end + 1)) as string, member.slice(end + 2)]);
  };
  for (let i = 1; i < text.length - 1; i++) {
    const c = text[i];
    if (c === '"') {
      i++;
      while (text[i] !== '"') i += text[i] === "\\" ? 2 : 1;
    } else if (c === "{" || c === "[") depth++;
    else if (c === "}" || c === "]") depth--;
    else if (c === "," && depth === 0) {
      add(text.slice(start, i));
      start = i + 1;
    }
  }
  add(text.slice(start, text.length - 1));
  return members;
}

/**
 * The top-level members of a JSON object as "key value" pairs, each value as
 * written (a string unquoted, anything else as compact JSON), so a number
 * reads exactly as the server keeps it; null when the text is not an object.
 */
export function topLevelPairs(json: string): string[] | null {
  return topLevelMembers(json)?.map(([key, value]) => `${key} ${value}`) ?? null;
}

/** The top-level members of a JSON object as [key, value], the value as written (a string unquoted); null when not an object. */
export function topLevelMembers(json: string): [string, string][] | null {
  const members = membersOf(json);
  if (!members) return null;
  return members.map(([key, raw]) => [key, raw.startsWith('"') ? (JSON.parse(raw) as string) : raw]);
}

/**
 * The value at a dotted path of a JSON text, through objects only, as
 * written: compact JSON with every number exactly as the server keeps it,
 * so two values that differ in the seventeenth digit never print alike.
 * Undefined when there is none.
 */
export function rawValueAt(json: string, path: string): string | undefined {
  let current = compactJson(json);
  for (const key of path.split(".")) {
    const found = membersOf(current)?.find(([k]) => k === key);
    if (!found) return undefined;
    current = found[1];
  }
  return current;
}
