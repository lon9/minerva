import { createServer, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import { createRemoteJWKSet, jwtVerify } from "jose";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { createMockIdp } from "./idp";

let server: Server;
let base: string;

beforeAll(async () => {
  const idp = createMockIdp();
  server = createServer((req, res) =>
    idp(req, res, () => {
      res.statusCode = 404;
      res.end("next");
    }),
  );
  await new Promise<void>((r) => server.listen(0, "127.0.0.1", r));
  base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
});
afterAll(() => void server.close());

async function authorize(): Promise<URL> {
  const q = new URLSearchParams({
    response_type: "code",
    client_id: "web-console",
    redirect_uri: "http://localhost:5173/auth/callback",
    state: "STATE",
    nonce: "NONCE",
  });
  const res = await fetch(`${base}/oauth2/auth?${q}`, { redirect: "manual" });
  expect(res.status).toBe(302);
  return new URL(res.headers.get("location")!);
}

async function token(body: Record<string, string>) {
  const res = await fetch(`${base}/oauth2/token`, {
    method: "POST",
    headers: { "Content-Type": "application/x-www-form-urlencoded" },
    body: new URLSearchParams(body),
  });
  return { status: res.status, json: (await res.json()) as Record<string, unknown> };
}

describe("mock IdP", () => {
  it("redirects /oauth2/auth back to redirect_uri with code and the same state", async () => {
    const loc = await authorize();
    expect(loc.origin + loc.pathname).toBe("http://localhost:5173/auth/callback");
    expect(loc.searchParams.get("state")).toBe("STATE");
    expect(loc.searchParams.get("code")).toBeTruthy();
  });

  it("issues an ID token the real verifier accepts (signature, iss, aud, nonce)", async () => {
    const code = (await authorize()).searchParams.get("code")!;
    const { status, json } = await token({ grant_type: "authorization_code", code, client_id: "web-console" });
    expect(status).toBe(200);
    const jwks = createRemoteJWKSet(new URL(`${base}/.well-known/jwks.json`));
    const { payload } = await jwtVerify(json.id_token as string, jwks, { issuer: base, audience: "web-console" });
    expect(payload.nonce).toBe("NONCE");
    expect(payload.sub).toBeTruthy();
    expect(payload.email).toBe("mock-user@example.com");
    expect(typeof json.expires_in).toBe("number");
    expect(json.refresh_token).toBeTruthy();
  });

  it("serves the refresh_token grant", async () => {
    const { status, json } = await token({
      grant_type: "refresh_token",
      refresh_token: "mock-refresh",
      client_id: "web-console",
    });
    expect(status).toBe(200);
    expect(json.access_token).toBeTruthy();
    expect(json.id_token).toBeTruthy();
  });

  it("rejects an unknown grant", async () => {
    expect((await token({ grant_type: "password", client_id: "web-console" })).status).toBe(400);
  });

  it("passes unrelated paths through", async () => {
    expect((await fetch(`${base}/anything`)).status).toBe(404);
  });
});
