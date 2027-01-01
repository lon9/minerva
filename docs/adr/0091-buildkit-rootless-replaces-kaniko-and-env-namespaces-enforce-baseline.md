# ADR-0091: DockerfileビルドはKanikoではなくrootless BuildKitとし、env NamespaceはPSS baseline＋VAPで補う

**Date**: 2026-09-30
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0070](0070-build-execution-pod-sandbox-mandatory-gvisor.md)はBuild Podにgvisorを必須とし、[ADR-0081](0081-tenant-runtime-pod-isolation-gvisor-pss-networkpolicy-quota.md)は`env-*`にPSS `restricted`を課した。Dockerfileビルドの実行系はKanikoの想定だったが、KanikoはGitHubリポジトリがアーカイブ済みで（ADR-0070 Risks）、実クラスタ（kind + Cilium + gVisor、2026-09-30）で次が分かった。

- **Kanikoは非rootでは動かない**: `chown /bin: operation not permitted`でベースイメージの展開に失敗する。root + `drop: ALL`でも同じで、`CHOWN/DAC_OVERRIDE/FOWNER/SETUID/SETGID`を足すと成功する。PSS `restricted`（非root・`drop: ALL`）と両立しない。
- **rootless BuildKit**（`moby/buildkit:rootless`）はgVisor下で**非root（uid 1000）のまま**成功する。ただしsetuidの`newuidmap`が要る: `restricted`では`newuidmap: Could not set caps`で失敗し、`allowPrivilegeEscalation: true`と`SETUID/SETGID`があれば通る（seccompは`RuntimeDefault`のまま、rootもprivilegedも不要）。この2点は`baseline`が許す範囲だが`restricted`は許さない。

## Decision

1. **DockerfileビルドはrootlessのBuildKitで実行する**。`Builder`の値は`buildpacks`と`buildkit`（`kaniko`は廃止）。BuildKitはデーモン内蔵（`buildctl-daemonless.sh`）で`--output type=oci,tar=false`によりOCI layoutを`/out`へ書き、pushは別コンテナ（[ADR-0069](0069-build-push-credentials-isolated-in-separate-container.md)）が行う。gVisor Podがプロセスサンドボックスなので`--oci-worker-no-process-sandbox`を付ける。
2. **`env-*` NamespaceのPSSは`enforce=baseline`、`audit`と`warn`は`restricted`**とする。
3. **`restricted`にあってbaselineに無い規則は`deploy/helm/workload-rbac/templates/admission-require-restricted-pod-security.yaml`のValidatingAdmissionPolicyで`env-*`の全Podに課す**（非root、`allowPrivilegeEscalation: false`、`drop: ALL`、addは`NET_BIND_SERVICE`のみ、seccompは`RuntimeDefault`/`Localhost`、ボリューム種別の制限）。
4. **例外は1つだけ**: ラベル`paas.dev/build-id`を持つPodの、名前が`build`のコンテナ（BuildKitのbuild step）は`allowPrivilegeEscalation: true`と`SETUID`/`SETGID`のaddを許す。それでも非root・`drop: ALL`・seccompは必須で、他のコンテナ（clone・pushなど）や他のcapabilityは通らない。

## Alternatives Considered

### Alternative 1: Kanikoを非rootで動かす／rootを許す
- **Cons**: 非rootでは動かない。rootと5つのcapabilityを許すと隔離が大きく緩む。アーカイブ済み。
- **Why not**: 実測で成立しない、または緩和が大きすぎる。

### Alternative 2: Buildpacksのみ（Dockerfileビルドを見送る）
- **Pros**: `restricted`のまま動く（実測済み）。
- **Why not**: Dockerfileビルドが使えないのはプロダクトとして弱い。BuildKitの緩和は小さく、gVisorが境界になるため許容できると判断した。

### Alternative 3: Build Podを`baseline`の専用Namespaceに分離
- **Pros**: `env-*`は`restricted`のまま無傷。
- **Cons**: BuildのownerReferenceと`Owns(&Pod{})`がNamespaceを跨げず、Podの掃除・追跡・EnvironmentごとのQuota（ADR-0083）を作り直す必要がある。
- **Why not**: reconcilerの変更が大きい。

### Alternative 4: build-controllerだけをPSSのusernames例外にし、VAPで形を縛る
- **Cons**: apiserverのAdmissionConfiguration変更が要り、運用とkindの構成が重い。
- **Why not**: 運用コストに見合わない。

## Consequences

### Positive
- Dockerfileビルドが非rootのまま動く。緩和は`build`コンテナの`allowPrivilegeEscalation`と`SETUID/SETGID`の2点に限られる。
- Build PodはBuildのownerReference・Namespace・Quotaのまま動き、reconcilerの変更が最小。

### Negative
- PSS `enforce`が`restricted`ではなくなり、`restricted`相当の強制の一部が自前のVAP（CEL）に移る。PSSの将来の追加規則は自動では追従しない（`audit`/`warn`が`restricted`のままなので検知はできる）。
- `moby/buildkit:rootless`のバージョン固定と更新が運用課題になる。Dockerfileの`RUN`が特権・デバイスを要する場合は動かない。

### Risks
- `--oci-worker-no-process-sandbox`により、buildkitd自身のプロセスサンドボックスを外している。gVisorとNetworkPolicy（ADR-0081）が境界である前提で、gVisorを外す設定を許さない（ADR-0070/0089）。
- VAPの例外判定はラベルとコンテナ名に依存する。Podを作れるのはプラットフォームのコンポーネントのみ（テナントはkube APIを持たない）という前提で、誤ラベルでも緩むのは`build`コンテナの上記2点だけに限られる。
- 検証はkind（Cilium 1.20.2、gVisor release-20260921.0、K8s v1.37.0）のみ。大きなイメージ、多段ビルド、キャッシュ（ADR-0084）での性能・動作は未確認。
