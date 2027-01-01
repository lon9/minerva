## Summary

<!-- What changes and why. Link the ADR or docs/*-implementation-todo.md item if there is one. -->

## Test plan

<!-- Which tier(s) you ran and how, e.g. `go test ./services/<svc>/...`, `make test-orchestrator`, `make test-ui-mock`. -->

## Checklist

- [ ] Checked only the packages I changed (`go vet`/`go test` scoped; no whole-module run, see AGENTS.md) and `make lint-changed` is clean
- [ ] Relevant test tier(s) pass (`make test`; also `make test-all` if Docker-dependent code changed)
- [ ] `.proto` changes were made in `proto/paas/**/*.proto` followed by `buf generate`, not by hand-editing `.pb.go`
- [ ] DB schema, CRD, config or API changes updated every call site, test and doc in this PR (no compatibility shims; pre-release policy in AGENTS.md)
- [ ] `.env.example` updated if an environment variable was added, renamed or re-defaulted
- [ ] New or changed decisions that would otherwise look arbitrary are recorded as an ADR under `docs/adr/`
- [ ] Relevant `docs/*-implementation-todo.md` checklist updated
- [ ] A breaking API change has a matching change in `minerva-samples`, or does not affect it
- [ ] Every commit is signed off (`git commit -s`)
