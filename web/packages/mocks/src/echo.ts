import type { DescMessage, Message } from "@bufbuild/protobuf";
import { reflect } from "@bufbuild/protobuf/reflect";

/** Top-level non-empty string fields of the request, e.g. project_id -> "abc". */
export function requestStrings(desc: DescMessage, msg: Message): Map<string, string> {
  const out = new Map<string, string>();
  const r = reflect(desc, msg);
  for (const field of desc.fields) {
    if (field.fieldKind !== "scalar") continue;
    const value = r.get(field);
    if (typeof value === "string" && value !== "") out.set(field.name, value);
  }
  return out;
}

function idFromRequest(request: Map<string, string>, own: Map<string, string>, parentName: string): string | undefined {
  if (parentName) return request.get(`${parentName}_id`);
  // Top-level `id` (e.g. GetProject returns the Project itself): only
  // unambiguous when the request carries a single *_id.
  const ids = [...own].filter(([name]) => name.endsWith("_id"));
  return ids.length === 1 ? ids[0]![1] : undefined;
}

/**
 * Copies request ids into the response so that navigating list -> detail
 * shows the entity that was asked for:
 *  - a response field named like a request field (`project_id`) gets its value;
 *  - the `id` of a singular message field named `foo` gets the request's `foo_id`;
 *  - a top-level `id` gets the request's only `*_id`.
 * Lists are left alone: their items are distinct entities.
 */
/**
 * `request` is every id to echo (this request plus remembered ones); `own` is
 * only what this request carried, which decides the ambiguous top-level `id`.
 */
export function echoRequestIds(
  desc: DescMessage,
  response: Message,
  request: Map<string, string>,
  own: Map<string, string> = request,
  parentName = "",
): void {
  if (request.size === 0) return;
  const r = reflect(desc, response);
  for (const field of desc.fields) {
    if (field.fieldKind === "scalar") {
      const direct = request.get(field.name);
      const value = direct ?? (field.name === "id" ? idFromRequest(request, own, parentName) : undefined);
      if (value !== undefined && typeof r.get(field) === "string") r.set(field, value);
    } else if (field.fieldKind === "message" && r.isSet(field)) {
      const child = r.get(field);
      echoRequestIds(field.message, child.message, request, own, field.name);
    }
  }
}
