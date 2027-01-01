export interface ParsedEndpoint {
  baseUrl: string;
  tls: boolean;
}

const HTTPS_PORT = "443";

/**
 * Interprets the endpoint option (docs/design/sdk-common-behavior.md section 6):
 * `https://host[:port]` is TLS (port 443 by default; no path, query, fragment or userinfo);
 * `http://host:port` and `host:port` are plaintext.
 */
export function parseEndpoint(endpoint: string): ParsedEndpoint {
  if (endpoint === "") throw new Error("endpoint is required");
  if (endpoint.startsWith("http://")) return { baseUrl: endpoint.replace(/\/$/, ""), tls: false };
  if (!endpoint.startsWith("https://")) return { baseUrl: `http://${endpoint}`, tls: false };
  let u: URL;
  try {
    u = new URL(endpoint);
  } catch {
    throw new Error(`endpoint ${JSON.stringify(endpoint)} must be https://host[:port]`);
  }
  if (
    u.hostname === "" ||
    u.username !== "" ||
    u.password !== "" ||
    u.pathname.replace(/\//g, "") !== "" ||
    u.search !== "" ||
    u.hash !== ""
  ) {
    throw new Error(`endpoint ${JSON.stringify(endpoint)} must be https://host[:port]`);
  }
  return { baseUrl: `https://${u.hostname}:${u.port || HTTPS_PORT}`, tls: true };
}
