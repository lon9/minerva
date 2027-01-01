# Licensing

minerva is open source. Which license applies depends on the directory:

| Path | License | Why |
|---|---|---|
| Everything not listed below (`services/`, `cmd/`, `db/`, `pkg/`, `apis/`, `cli-operator/`, `web/`, `deploy/`, `docs/`, ...) | [AGPL-3.0-only](./LICENSE) | The control plane itself. Running a modified version as a network service obliges you to offer its source to your users (AGPL section 13). |
| `cli/`, `sdk/go/`, `sdk/typescript/`, `sdk/python/`, `proto/`, `pkg/auditarchive/`, `pkg/natsinbox/`, `apps/agent-orchestrator/` | [Apache-2.0](./cli/LICENSE) (`cli/`, `sdk/go/`, `sdk/typescript/`, `sdk/python/`, `proto/paas/`, `pkg/auditarchive/`, `pkg/natsinbox/` and `apps/agent-orchestrator/` each have their own `LICENSE`) | Code that other people's programs link against or copy from. Using the SDK or calling the API does not put your code under the AGPL. |

Rules that keep the split valid:

- Apache-2.0 directories must not import AGPL packages. `pkg/auditarchive` is Apache-2.0 only
  because `cli/` needs it (offline audit archive verification); do not add AGPL imports to it.
  `pkg/natsinbox` is the same: the CLI needs the inbox naming rule without `pkg/natsaccount`.
  `scripts/check-license-boundary.sh` enforces this for the Go packages and runs in CI. The
  TypeScript and Python SDKs are separate packages that do not import any Go code, so the script
  does not cover them; keep it that way, and do not copy AGPL code into them.
- `apps/agent-orchestrator` is a user's Application, not part of the platform. It imports only
  `sdk/go` and `proto/`.
- Sample applications live in the separate `minerva-samples` repository, which is Apache-2.0 and
  imports nothing from this one.
- Web Console and Operator Console link to the source repository ("Source code" in the
  navigation) to satisfy AGPL section 13.
- Copyright holder: lon9. Contributions are accepted under the DCO; see
  [docs/CONTRIBUTING.md](./docs/CONTRIBUTING.md#developer-certificate-of-origin-dco).
- Third-party dependencies are permissively licensed; the audit is in
  [docs/oss-license-audit.md](./docs/oss-license-audit.md). `scripts/check-licenses.sh` runs in CI.
