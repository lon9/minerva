import {
  create,
  type DescField,
  type DescMessage,
  type Message,
  type MessageShape,
  ScalarType,
} from "@bufbuild/protobuf";
import { type ReflectMessage, reflect } from "@bufbuild/protobuf/reflect";
import { DurationSchema, TimestampSchema, ValueSchema } from "@bufbuild/protobuf/wkt";

export interface GenerateOptions {
  /** Same seed => same output. Typically the RPC name. */
  seed?: string;
  /** Messages nested deeper than this are left at their default (unset). */
  maxDepth?: number;
  /** Fixed length for every top-level list (the "many" state); default is 2-3 items. */
  listLength?: number;
}

// generateMessage is synchronous, so a module-level value scoped by try/finally
// is enough to reach listLength() without threading it through every fill call.
let forcedListLength: number | undefined;

const DEFAULT_MAX_DEPTH = 3;
// 2026-01-01T00:00:00Z. Fixed so screenshots and snapshots don't drift.
const FIXED_EPOCH_SECONDS = 1_767_225_600n;

/** FNV-1a. Small, dependency-free and stable across runs. */
function hash(input: string): number {
  let h = 0x811c9dc5;
  for (let i = 0; i < input.length; i++) {
    h ^= input.charCodeAt(i);
    h = Math.imul(h, 0x01000193) >>> 0;
  }
  return h >>> 0;
}

function uuidFrom(key: string): string {
  const hex = [hash(`${key}:a`), hash(`${key}:b`), hash(`${key}:c`), hash(`${key}:d`)]
    .map((n) => n.toString(16).padStart(8, "0"))
    .join("");
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-4${hex.slice(13, 16)}-8${hex.slice(17, 20)}-${hex.slice(20, 32)}`;
}

function snakeToCamel(name: string): string {
  return name.replace(/_([a-z0-9])/g, (_, c: string) => c.toUpperCase());
}

/** Picks a string that fits the field name so format-sensitive UI keeps working. */
function stringFor(field: DescField, key: string): string {
  const n = (hash(key) % 900) + 100;
  const name = field.name;
  if (name === "id" || name.endsWith("_id")) return uuidFrom(key);
  if (name === "email" || name.endsWith("_email")) return `user-${n}@example.com`;
  if (name === "hostname" || name.endsWith("_hostname")) return `app-${n}.example.com`;
  if (name === "url" || name.endsWith("_url")) return `https://example.com/${n}`;
  return `${snakeToCamel(name)}-${n}`;
}

function scalarFor(field: DescField, type: ScalarType, key: string): unknown {
  const n = (hash(key) % 9) + 1;
  switch (type) {
    case ScalarType.STRING:
      return stringFor(field, key);
    case ScalarType.BOOL:
      return true;
    case ScalarType.BYTES:
      return new TextEncoder().encode(`${field.name}-${n}`);
    case ScalarType.INT64:
    case ScalarType.SINT64:
    case ScalarType.SFIXED64:
    case ScalarType.UINT64:
    case ScalarType.FIXED64:
      return BigInt(n);
    case ScalarType.DOUBLE:
    case ScalarType.FLOAT:
      return n + 0.5;
    default:
      return n;
  }
}

function enumFor(field: DescField): number {
  const values = field.enum?.values ?? [];
  const nonZero = values.find((v) => v.number !== 0);
  return (nonZero ?? values[0])?.number ?? 0;
}

function wellKnown(desc: DescMessage): Message | undefined {
  switch (desc.typeName) {
    case "google.protobuf.Timestamp":
      return create(TimestampSchema, { seconds: FIXED_EPOCH_SECONDS });
    case "google.protobuf.Duration":
      return create(DurationSchema, { seconds: 60n });
    case "google.protobuf.Value":
      return create(ValueSchema, { kind: { case: "stringValue", value: "value" } });
    default:
      return undefined;
  }
}

// Types whose generic field-by-field fill would be wrong or meaningless; they
// are left at their default value.
const LEAVE_DEFAULT = new Set([
  "google.protobuf.Any",
  "google.protobuf.Struct",
  "google.protobuf.ListValue",
  "google.protobuf.FieldMask",
]);

function asReflect(desc: DescMessage, msg: Message): ReflectMessage {
  return reflect(desc, msg);
}

function fillMessage(desc: DescMessage, key: string, depth: number, max: number): Message {
  const known = wellKnown(desc);
  if (known) return known;
  const msg = create(desc);
  if (LEAVE_DEFAULT.has(desc.typeName)) return msg;
  const r = reflect(desc, msg);
  const seenOneofs = new Set<string>();
  for (const field of desc.fields) {
    if (field.oneof) {
      // Only the first member of each oneof, so exactly one case is set.
      if (seenOneofs.has(field.oneof.name)) continue;
      seenOneofs.add(field.oneof.name);
    }
    fillField(r, field, `${key}.${field.name}`, depth, max);
  }
  return msg;
}

function listLength(key: string): number {
  if (forcedListLength !== undefined) return forcedListLength;
  return 2 + (hash(key) % 2);
}

function fillField(r: ReflectMessage, field: DescField, key: string, depth: number, max: number): void {
  switch (field.fieldKind) {
    case "scalar":
      r.set(field, scalarFor(field, field.scalar, key));
      return;
    case "enum":
      r.set(field, enumFor(field));
      return;
    case "message":
      if (depth < max) r.set(field, asReflect(field.message, fillMessage(field.message, key, depth + 1, max)));
      return;
    case "list": {
      if (field.listKind === "message" && depth >= max) return;
      const list = r.get(field);
      for (let i = 0; i < listLength(key); i++) {
        const itemKey = `${key}[${i}]`;
        if (field.listKind === "scalar") list.add(scalarFor(field, field.scalar, itemKey));
        else if (field.listKind === "enum") list.add(enumFor(field));
        else list.add(asReflect(field.message, fillMessage(field.message, itemKey, depth + 1, max)));
      }
      return;
    }
    case "map": {
      if (field.mapKind === "message" && depth >= max) return;
      const map = r.get(field);
      for (let i = 0; i < 2; i++) {
        const itemKey = `${key}{${i}}`;
        const mapKey = mapKeyFor(field.mapKey, itemKey);
        if (field.mapKind === "scalar") map.set(mapKey, scalarFor(field, field.scalar, itemKey));
        else if (field.mapKind === "enum") map.set(mapKey, enumFor(field));
        else map.set(mapKey, asReflect(field.message, fillMessage(field.message, itemKey, depth + 1, max)));
      }
      return;
    }
  }
}

function mapKeyFor(type: ScalarType, key: string): string | number | bigint | boolean {
  if (type === ScalarType.STRING) return `key-${hash(key) % 100}`;
  if (type === ScalarType.BOOL) return hash(key) % 2 === 0;
  return (hash(key) % 100) + 1;
}

export function generateMessage<Desc extends DescMessage>(
  desc: Desc,
  options: GenerateOptions = {},
): MessageShape<Desc> {
  const seed = options.seed ?? "";
  forcedListLength = options.listLength;
  try {
    return fillMessage(
      desc,
      `${seed}:${desc.typeName}`,
      0,
      options.maxDepth ?? DEFAULT_MAX_DEPTH,
    ) as MessageShape<Desc>;
  } finally {
    forcedListLength = undefined;
  }
}
