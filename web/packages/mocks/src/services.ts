/// <reference types="vite/client" />
import type { DescService } from "@bufbuild/protobuf";

// Every GenService exported by the generated *_pb.ts files. Discovering them
// with a glob (instead of a hand-written list) means a service added to a
// .proto and regenerated with `buf generate` is mocked with no further edits.
const modules = import.meta.glob<Record<string, unknown>>("../../api-client/src/gen/paas/**/*_pb.ts", { eager: true });

function isService(value: unknown): value is DescService {
  return typeof value === "object" && value !== null && (value as { kind?: unknown }).kind === "service";
}

export const allServices: readonly DescService[] = Object.values(modules)
  .flatMap((mod) => Object.values(mod as Record<string, unknown>))
  .filter(isService)
  .sort((a, b) => a.typeName.localeCompare(b.typeName));
