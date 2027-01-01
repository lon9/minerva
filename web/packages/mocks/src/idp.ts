import type { IncomingMessage, ServerResponse } from "node:http";
import { exportJWK, generateKeyPair, type JWK, SignJWT } from "jose";

export type Middleware = (req: IncomingMessage, res: ServerResponse, next: () => void) => void;

const KEY_ID = "mock-key";
const TOKEN_TTL_SECONDS = 3600;
const MOCK_USER = { sub: "00000000-0000-4000-8000-000000000001", email: "mock-user@example.com" };

interface AuthCode {
  clientId: string;
  nonce: string;
}

const encodeCode = (c: AuthCode) => Buffer.from(JSON.stringify(c)).toString("base64url");
function decodeCode(code: string): AuthCode | null {
  try {
    const c = JSON.parse(Buffer.from(code, "base64url").toString()) as Partial<AuthCode>;
    return typeof c.clientId === "string" && typeof c.nonce === "string"
      ? { clientId: c.clientId, nonce: c.nonce }
      : null;
  } catch {
    return null;
  }
}

function sendJson(res: ServerResponse, status: number, body: unknown): void {
  res.statusCode = status;
  res.setHeader("Content-Type", "application/json");
  res.end(JSON.stringify(body));
}

function redirect(res: ServerResponse, location: string): void {
  res.statusCode = 302;
  res.setHeader("Location", location);
  res.end();
}

async function readForm(req: IncomingMessage): Promise<URLSearchParams> {
  const chunks: Buffer[] = [];
  for await (const chunk of req) chunks.push(chunk as Buffer);
  return new URLSearchParams(Buffer.concat(chunks).toString());
}

/**
 * A just-enough Hydra stand-in for local UI debugging: the real login flow
 * (PKCE, state, nonce, signed ID token) runs unchanged against it, so the
 * auth code needs no mock-mode branch. Not an identity provider - it signs in
 * anyone as one fixed user. Only ever wired into `vite dev` in mock mode.
 */
export function createMockIdp(): Middleware {
  const keys = generateKeyPair("RS256").then(async (pair) => ({
    privateKey: pair.privateKey,
    jwk: { ...(await exportJWK(pair.publicKey)), kid: KEY_ID, alg: "RS256", use: "sig" } satisfies JWK,
  }));

  async function issue(issuer: string, clientId: string, nonce: string) {
    const { privateKey } = await keys;
    const idToken = await new SignJWT({ nonce, email: MOCK_USER.email })
      .setProtectedHeader({ alg: "RS256", kid: KEY_ID })
      .setIssuer(issuer)
      .setAudience(clientId)
      .setSubject(MOCK_USER.sub)
      .setIssuedAt()
      .setExpirationTime(`${TOKEN_TTL_SECONDS}s`)
      .sign(privateKey);
    return {
      access_token: "mock-access-token",
      refresh_token: "mock-refresh-token",
      id_token: idToken,
      expires_in: TOKEN_TTL_SECONDS,
      token_type: "bearer",
    };
  }

  return (req, res, next) => {
    const origin = `http://${req.headers.host ?? "localhost"}`;
    const url = new URL(req.url ?? "/", origin);
    const handle = async (): Promise<void> => {
      if (req.method === "GET" && url.pathname === "/.well-known/jwks.json") {
        return sendJson(res, 200, { keys: [(await keys).jwk] });
      }
      if (req.method === "GET" && url.pathname === "/.well-known/openid-configuration") {
        return sendJson(res, 200, {
          issuer: origin,
          authorization_endpoint: `${origin}/oauth2/auth`,
          token_endpoint: `${origin}/oauth2/token`,
          jwks_uri: `${origin}/.well-known/jwks.json`,
        });
      }
      if (req.method === "GET" && url.pathname === "/oauth2/auth") {
        const redirectUri = url.searchParams.get("redirect_uri");
        if (!redirectUri) return sendJson(res, 400, { error: "invalid_request" });
        const back = new URL(redirectUri);
        back.searchParams.set(
          "code",
          encodeCode({ clientId: url.searchParams.get("client_id") ?? "", nonce: url.searchParams.get("nonce") ?? "" }),
        );
        back.searchParams.set("state", url.searchParams.get("state") ?? "");
        return redirect(res, back.toString());
      }
      if (req.method === "GET" && url.pathname === "/oauth2/sessions/logout") {
        return redirect(res, url.searchParams.get("post_logout_redirect_uri") ?? "/");
      }
      if (req.method === "POST" && url.pathname === "/oauth2/revoke") {
        return sendJson(res, 200, {});
      }
      if (req.method === "POST" && url.pathname === "/oauth2/token") {
        const form = await readForm(req);
        const grant = form.get("grant_type");
        if (grant === "authorization_code") {
          const code = decodeCode(form.get("code") ?? "");
          if (!code) return sendJson(res, 400, { error: "invalid_grant" });
          return sendJson(res, 200, await issue(origin, code.clientId, code.nonce));
        }
        if (grant === "refresh_token") {
          return sendJson(res, 200, await issue(origin, form.get("client_id") ?? "", ""));
        }
        return sendJson(res, 400, { error: "unsupported_grant_type" });
      }
      next();
    };
    handle().catch((error: unknown) => sendJson(res, 500, { error: String(error) }));
  };
}
