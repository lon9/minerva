import type { DescField, DescMessage, DescMethod, JsonObject, JsonValue } from "@bufbuild/protobuf";

/**
 * Minimal in-memory persistence so Create/Delete show up in List/Get, derived
 * purely from naming conventions in the proto (no per-method handlers):
 *
 *  - `Create<X>` / `Get<X>` answer with X itself or with a single field of type X;
 *  - `List<...>` answers with a repeated field of some type T;
 *  - `Delete<X>` is keyed by `<x>_id` (snake case);
 *  - X's primary key is `<x>_id` or `id`; a request field with the same name as
 *    a `*_id` field of X is its parent scope (project_id, environment_id, ...).
 *
 * Resources are keyed by the simple message name. Validation, permissions and
 * quotas are deliberately not reproduced.
 */

const VERB = /^(Create|Get|List|Delete)(.+)$/;

export interface ResourceStore {
  /** Returns `output` adjusted for stored resources (the input is not mutated). */
  apply(method: DescMethod, request: JsonObject, output: JsonObject): JsonObject;
  clear(): void;
}

const snake = (name: string): string => name.replace(/([a-z0-9])([A-Z])/g, "$1_$2").toLowerCase();

const isObject = (v: JsonValue | undefined): v is JsonObject =>
  typeof v === "object" && v !== null && !Array.isArray(v);

function primaryKey(resource: DescMessage): DescField | undefined {
  const typed = resource.fields.find((f) => f.name === `${snake(resource.name)}_id`);
  return typed ?? resource.fields.find((f) => f.name === "id");
}

/** Where the X resource sits in a response: the response itself or one singular message field. */
function locate(output: DescMessage, typeName: string): { path?: string; desc: DescMessage } | undefined {
  if (output.name === typeName) return { desc: output };
  for (const f of output.fields) {
    if (f.fieldKind === "message" && f.message.name === typeName) return { path: f.jsonName, desc: f.message };
  }
  return undefined;
}

function sameShape(a: DescField, b: DescField): boolean {
  if (a.fieldKind !== b.fieldKind) return false;
  if (a.fieldKind === "scalar" && b.fieldKind === "scalar") return a.scalar === b.scalar;
  if (a.fieldKind === "enum" && b.fieldKind === "enum") return a.enum.typeName === b.enum.typeName;
  if (a.fieldKind === "message" && b.fieldKind === "message") return a.message.typeName === b.message.typeName;
  return false;
}

/** Request values for fields the resource also has (display_name, name, scaling, ...). */
function fromRequest(request: JsonObject, requestDesc: DescMessage, resource: DescMessage): JsonObject {
  const out: JsonObject = {};
  for (const rf of requestDesc.fields) {
    const target = resource.fields.find((f) => f.name === rf.name);
    const value = request[rf.jsonName];
    if (target && value !== undefined && sameShape(rf, target)) out[target.jsonName] = value;
  }
  return out;
}

function inScope(entry: JsonObject, request: JsonObject, requestDesc: DescMessage, resource: DescMessage): boolean {
  const key = primaryKey(resource);
  return resource.fields.every((f) => {
    if (f === key || !f.name.endsWith("_id")) return true;
    const asked = requestDesc.fields.find((rf) => rf.name === f.name);
    const wanted = asked ? request[asked.jsonName] : undefined;
    return typeof wanted !== "string" || wanted === "" || entry[f.jsonName] === wanted;
  });
}

export function createResourceStore(): ResourceStore {
  const byType = new Map<string, Map<string, JsonObject>>();
  const bucket = (typeName: string): Map<string, JsonObject> => {
    const existing = byType.get(typeName);
    if (existing) return existing;
    const created = new Map<string, JsonObject>();
    byType.set(typeName, created);
    return created;
  };

  function create(method: DescMethod, typeName: string, request: JsonObject, output: JsonObject): JsonObject {
    const at = locate(method.output, typeName);
    const key = at && primaryKey(at.desc);
    if (!at || !key) return output;
    const current = at.path ? output[at.path] : output;
    if (!isObject(current)) return output;
    // Generation is seeded per method, so every Create would share one id.
    const resource: JsonObject = {
      ...current,
      ...fromRequest(request, method.input, at.desc),
      [key.jsonName]: crypto.randomUUID(),
    };
    bucket(typeName).set(resource[key.jsonName] as string, resource);
    return at.path ? { ...output, [at.path]: resource } : resource;
  }

  function get(method: DescMethod, typeName: string, request: JsonObject, output: JsonObject): JsonObject {
    const at = locate(method.output, typeName);
    const idField = method.input.fields.find((f) => f.name === `${snake(typeName)}_id`);
    const stored = idField && bucket(typeName).get(String(request[idField.jsonName] ?? ""));
    if (!at || !stored) return output;
    return at.path ? { ...output, [at.path]: stored } : stored;
  }

  function list(method: DescMethod, request: JsonObject, output: JsonObject): JsonObject {
    const patch: JsonObject = {};
    for (const f of method.output.fields) {
      if (f.fieldKind !== "list" || f.listKind !== "message") continue;
      const entries = [...(byType.get(f.message.name)?.values() ?? [])].filter((e) =>
        inScope(e, request, method.input, f.message),
      );
      const generated = output[f.jsonName];
      if (entries.length > 0)
        patch[f.jsonName] = [...entries.reverse(), ...(Array.isArray(generated) ? generated : [])];
    }
    return { ...output, ...patch };
  }

  function remove(method: DescMethod, typeName: string, request: JsonObject): void {
    const idField = method.input.fields.find((f) => f.name === `${snake(typeName)}_id`);
    if (idField) bucket(typeName).delete(String(request[idField.jsonName] ?? ""));
  }

  return {
    apply(method, request, output) {
      const match = VERB.exec(method.name);
      if (!match) return output;
      const [, verb, typeName] = match as unknown as [string, string, string];
      if (verb === "Create") return create(method, typeName, request, output);
      if (verb === "Get") return get(method, typeName, request, output);
      if (verb === "List") return list(method, request, output);
      remove(method, typeName, request);
      return output;
    },
    clear: () => byType.clear(),
  };
}
