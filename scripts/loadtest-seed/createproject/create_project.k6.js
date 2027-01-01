/*
 * k6 E2E load test for services/project's CreateProject RPC (Phase D of
 * the 2026-09-26 perf plan). Unlike Phases A-C which test single RPCs in
 * isolation (ghz against gRPC directly), Phase D chains
 * Organization.CheckMembership → Project.Create → IAM.GrantOwner →
 * Notification-worker's CoreServiceEnabler through the full Traefik
 * ForwardAuth middleware stack (port 8000).
 *
 * The seed program (main.go) prepares:
 * 1. A ServiceAccount created in Hydra
 * 2. A Postgres row in iam.service_accounts linking it to the Hydra client
 * 3. A Postgres row in organization.organization_members for the platform Org
 * 4. A bearer token written to token.txt (passed via Authorization header)
 *
 * This script sends CreateProject RPCs through Traefik's ForwardAuth chain,
 * which:
 * 1. Verifies the JWT bearer token
 * 2. Sets X-Minerva-Principal-* headers with the token's claims
 * 3. Routes to project-admin's Connect handler
 * 4. The handler reads the headers and verifies CheckMembership
 *
 * Execution:
 *   k6 run scripts/loadtest-seed/createproject/create_project.k6.js
 *
 * Expected result:
 * - HTTP 200 CreateProject responses with unique project names
 * - Latency thresholds (p95/p99) and success rate tracked
 * - Baseline metrics captured before PR #14 merges
 */

import http from 'k6/http';
import { check, group } from 'k6';
import { randomString } from 'https://jslib.k6.io/k6-utils/1.4.0/index.js';

// Configuration: adjust vus/iterations/duration as needed.
// CreateProject is expensive (3+ sequential cross-service RPCs), so we use
// lower concurrency than audit-writer's 50 or notification-worker's 5.
export const options = {
  vus: 5,
  iterations: 100,
  thresholds: {
    // Pass if 99th percentile latency <= 2 seconds (CreateProject is slow)
    'http_req_duration': ['p(99) < 2000'],
    // Pass if 95th percentile latency <= 1 second
    'http_req_duration{staticContent:no}': ['p(95) < 1000'],
    // Pass if success rate >= 95%
    'http_req_failed': ['rate < 0.05'],
  },
};

const API_ENDPOINT = 'http://localhost:8000';
const ORGANIZATION_ID = '00000000-0000-0000-0000-000000000001'; // Platform Org

// Load the bearer token written by the seed program (init stage)
// k6's open() resolves relative to the script directory
const tokenContent = open('./token.txt');
const TOKEN = tokenContent.trim();

export function setup() {
  console.log(`Loaded token (first 20 chars): ${TOKEN.substring(0, 20)}...`);
  return { token: TOKEN };
}

let firstResponseLogged = false;

export default function (data) {
  const authToken = data.token;

  group('CreateProject RPC through Traefik ForwardAuth', () => {
    // Generate a unique project name for each iteration (ULID-like, but simpler)
    const projectName = `loadtest-project-${Date.now()}-${randomString(8)}`;

    const params = {
      headers: {
        'Content-Type': 'application/json',
        'Authorization': `Bearer ${authToken}`,
      },
    };

    // CreateProject RPC via Connect JSON protocol over HTTP
    // Route: POST http://localhost:8000/paas.project.v1.ProjectService/CreateProject
    // Traefik routes this via minerva-forwardauth-chain middleware (deploy/dev/traefik/local/routers.yml)
    const payload = JSON.stringify({
      name: projectName,
      organization_id: ORGANIZATION_ID,
    });

    const res = http.post(`${API_ENDPOINT}/paas.project.v1.ProjectService/CreateProject`, payload, params);

    // Log the first response for debugging
    if (!firstResponseLogged && res.status !== 200) {
      console.log(`First response: status=${res.status}, body=${res.body.substring(0, 500)}`);
      firstResponseLogged = true;
    }

    // Check for success (HTTP 200, valid JSON response)
    check(res, {
      'status is 200': (r) => r.status === 200,
      'response is JSON': (r) => {
        try {
          JSON.parse(r.body);
          return true;
        } catch (e) {
          return false;
        }
      },
      'response contains id': (r) => {
        try {
          const body = JSON.parse(r.body);
          return body.id !== undefined && body.id !== '';
        } catch (e) {
          return false;
        }
      },
    });

    // Log unexpected failures (sample only to avoid spam)
    if (res.status !== 200 && Math.random() < 0.1) {
      console.error(`CreateProject failed: status=${res.status}, body=${res.body.substring(0, 200)}`);
    }
  });
}
