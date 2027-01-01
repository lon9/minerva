import { type DescMethod, fromJson, type JsonObject, type JsonValue, type Message, toJson } from "@bufbuild/protobuf";
import { reflect } from "@bufbuild/protobuf/reflect";
import { delay, type HttpHandler, HttpResponse, http } from "msw";
import { defaultOverrides, defaultStreams } from "./defaults";
import { echoRequestIds, requestStrings } from "./echo";
import { generateMessage } from "./generate";
import { allServices } from "./services";
import { createResourceStore } from "./store";

/** "<service typeName>/<method name>", e.g. "paas.project.v1.ProjectService/ListProjects". */
export type MethodKey = string;

/** "denied" answers PermissionDenied; "many" returns MANY_ITEMS entries per list. */
export type MockState = "ok" | "empty" | "error" | "loading" | "denied" | "many";

const MANY_ITEMS = 60;

/** A JSON patch deep-merged over the generated response (arrays are replaced). */
export type ResponsePatch = JsonObject;
export type Override = ResponsePatch | ((request: Message) => ResponsePatch);

export interface MockController {
  readonly handlers: HttpHandler[];
  readonly methods: readonly MethodKey[];
  override(key: MethodKey, override: Override): void;
  setState(key: MethodKey, state: MockState): void;
  reset(): void;
}

function mergeJson(base: JsonValue, patch: JsonValue): JsonValue {
  const isObject = (v: JsonValue): v is JsonObject => typeof v === "object" && v !== null && !Array.isArray(v);
  if (!isObject(base) || !isObject(patch)) return patch;
  const out: JsonObject = { ...base };
  for (const [k, v] of Object.entries(patch)) out[k] = k in base ? mergeJson(base[k] as JsonValue, v as JsonValue) : v;
  return out;
}

function connectError(status: number, code: string, message: string): Response {
  return HttpResponse.json({ code, message }, { status });
}

function emptyLists(method: DescMethod, response: Message): void {
  const r = reflect(method.output, response);
  for (const field of method.output.fields) if (field.fieldKind === "list") r.clear(field);
}

const END_STREAM_FLAG = 0b10;

/** One Connect envelope: 1 flag byte, 4-byte big-endian length, JSON payload. */
function envelope(flags: number, payload: JsonObject): Uint8Array {
  const body = new TextEncoder().encode(JSON.stringify(payload));
  const out = new Uint8Array(5 + body.length);
  out[0] = flags;
  new DataView(out.buffer).setUint32(1, body.length);
  out.set(body, 5);
  return out;
}

function connectStream(method: DescMethod, messages: readonly JsonObject[]): Response {
  const frames = [
    ...messages.map((m) => envelope(0, toJson(method.output, fromJson(method.output, m)) as JsonObject)),
    envelope(END_STREAM_FLAG, {}),
  ];
  const body = new Uint8Array(frames.reduce((n, f) => n + f.length, 0));
  let at = 0;
  for (const f of frames) {
    body.set(f, at);
    at += f.length;
  }
  return new Response(body, { status: 200, headers: { "Content-Type": "application/connect+json" } });
}

async function readRequest(method: DescMethod, request: Request): Promise<Message> {
  try {
    return fromJson(method.input, (await request.json()) as JsonValue, { ignoreUnknownFields: true });
  } catch {
    return generateMessage(method.input, { seed: method.name });
  }
}

export interface MockControllerOptions {
  /** Kept across reset(); an override() for the same method wins. */
  readonly defaults?: Readonly<Record<MethodKey, Override>>;
}

export function createMockController(options: MockControllerOptions = {}): MockController {
  const defaults = options.defaults ?? defaultOverrides;
  const overrides = new Map<MethodKey, Override>();
  const states = new Map<MethodKey, MockState>();
  // Latest *_id seen in any request. Lets a child resource answer with the
  // parent id the UI is currently scoped to (GetProject -> its organization_id).
  const seenIds = new Map<string, string>();
  const store = createResourceStore();
  const methods: MethodKey[] = [];
  const handlers: HttpHandler[] = [];

  for (const service of allServices) {
    for (const method of service.methods) {
      const key = `${service.typeName}/${method.name}`;
      methods.push(key);
      handlers.push(
        http.post(`*/${key}`, async ({ request }) => {
          // Streaming RPCs: scripted ones (defaultStreams) send their messages
          // and end; the rest are held open with no events (a quiet Watch) so
          // the UI sits in its normal idle state.
          if (method.methodKind !== "unary") {
            const script = defaultStreams[key];
            if (script) return connectStream(method, script);
            return delay("infinite").then(() => new Response(null));
          }
          const state = states.get(key) ?? "ok";
          if (state === "loading") await delay("infinite");
          if (state === "error") return connectError(500, "internal", `mock: ${key} forced into the error state`);

          if (state === "denied")
            return connectError(403, "permission_denied", `mock: ${key} forced into the permission-denied state`);

          const input = await readRequest(method, request);
          const output = generateMessage(method.output, {
            seed: method.name,
            listLength: state === "many" ? MANY_ITEMS : undefined,
          });
          const fromRequest = requestStrings(method.input, input);
          for (const [name, value] of fromRequest) if (name.endsWith("_id")) seenIds.set(name, value);
          echoRequestIds(method.output, output, new Map([...seenIds, ...fromRequest]), fromRequest);
          if (state === "empty") emptyLists(method, output);

          const generated = toJson(method.output, output) as JsonObject;
          const stored =
            state === "empty" || state === "many"
              ? generated
              : store.apply(method, toJson(method.input, input) as JsonObject, generated);

          const patch = overrides.get(key) ?? defaults[key];
          if (!patch) return HttpResponse.json(toJson(method.output, fromJson(method.output, stored)));
          const resolved = typeof patch === "function" ? patch(input) : patch;
          const merged = mergeJson(stored, resolved) as JsonObject;
          return HttpResponse.json(toJson(method.output, fromJson(method.output, merged)));
        }),
      );
    }
  }

  return {
    handlers,
    methods,
    override: (key, override) => void overrides.set(key, override),
    setState: (key, state) => void states.set(key, state),
    reset: () => {
      overrides.clear();
      states.clear();
      seenIds.clear();
      store.clear();
    },
  };
}
