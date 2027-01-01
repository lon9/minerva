import { createServer, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import type { DescService } from "@bufbuild/protobuf";
import type { ConnectRouter, ServiceImpl } from "@connectrpc/connect";
import { connectNodeAdapter } from "@connectrpc/connect-node";
import { type Client, createClient } from "../client.js";

/** Test helper: serves `impl` for `service` on a loopback port and returns an SDK client for it. */
export async function serveForTest<T extends DescService>(
  service: T,
  impl: Partial<ServiceImpl<T>>,
): Promise<{ client: Client; close: () => Promise<void> }> {
  const server: Server = createServer(
    connectNodeAdapter({ routes: (router: ConnectRouter) => router.service(service, impl) }),
  );
  await new Promise<void>((r) => server.listen(0, "127.0.0.1", r));
  const endpoint = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  return {
    client: createClient({ endpoint, token: "t" }),
    close: () => new Promise<void>((r) => server.close(() => r())),
  };
}
