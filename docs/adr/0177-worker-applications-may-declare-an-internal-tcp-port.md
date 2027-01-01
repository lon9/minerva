# ADR-0177: workerのApplicationは、クラスタ内だけのTCPポートを宣言できる

**Date**: 2026-12-19
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0085](0085-worker-application-kind-and-job-crd-on-native-batch.md)は、Applicationを`web`（HTTPで公開し、ホスト名を持つ）と`worker`（公開せず、`container.port`を持たない）に分け、TCPの公開をスコープ外にした。TCPを外へ公開するには、ポートごとのentryPointかLBが要り、HTTP専用の`apps` entryPointの前提が変わるからである。

[ADR-0174](0174-workspace-reaches-only-named-application-ports-in-its-environment.md)は、作業場所を同じEnvironmentのApplicationのポートへ届かせ、一時的なミドルウェア（Postgres、Redisなど）を動かす用途を扱う。この用途は、**外へ公開せず、クラスタ内のTCPだけ**で足りる。しかし今は、次のどちらも合わない。

- `web`にすると、公開用のホスト名とIngressRouteが付く。デバッグ用のDBを公開する形になる。
- `worker`にすると、`container.port`も`Service`も無く、ポートを許可の対象にできない。

守りたいもの: ミドルウェアのApplicationが、公開経路（Traefik、ホスト名、証明書）に乗らないこと。外へ出す決定（TCPの公開）は、ADR-0085のとおり、このADRでは行わない。

## Decision

1. **`worker`の`Release.spec.container.port`を、任意にする。** 指定すると、`worker`はクラスタ内のTCPポートを1つ持つ。省略すると、今までどおりポートを持たない。`web`は、今までどおり必須である。
2. **ポートを持つ`worker`には、ClusterIPの`Service`だけを作る。** 名前はApplication名、ポートはTCP。IngressRoute、Flagger Canary、既定ホスト名（`status.hostname`）、`slug`の一意性チェックは、`worker`のままで作らない。ポートが無い`worker`は、今までどおり`Service`も作らない。
3. **ポートを持つ`worker`で使えるProbeに、`tcp`を足す。** ポートがあるので、TCPのreadinessとlivenessが使える。`http`は、HTTPを話すと限らないので、`worker`では使えないままにする（`exec`と`tcp`のみ）。readinessの既定は、ポートがあれば`tcp`のチェック、無ければ今までどおり（Podのrunning）。
4. **`rolloutStrategy`は`worker`では`RollingUpdate`のみのままにする。** トラフィックの重み付けとHTTPの成功率メトリクスは、ポートを持っても使えない。
5. **ポートは1つだけ。** 複数のポートを持つミドルウェア（Kafkaなど）が要るなら、需要が出てから足す（YAGNI）。ADR-0174の`application_access`の`ports`は、将来の拡張に合わせて繰り返しのままにするが、検証は「Applicationが宣言したポートであること」なので、今は1つに一致する。
6. **ポートを持つ`worker`は、公開されない。** 外へ向く経路（ホスト名、IngressRoute）が無く、他のNamespaceのPodからは届かない。同じEnvironmentのApplicationとFunctionからは、既存の`allow-same-namespace`により、今までどおり届く（Applicationの間の許可は、本ADRでは足さない）。`workspace`とBuildのPodは、この許可から除かれているので届かない。作業場所へ届かせるのは、ADR-0174の許可だけである。

## 実装状況（2026-12-19時点）

- [x] `Release.spec.container.port`のproto・CRD・検証: `worker`で任意（`validateKind`、`ReleaseSpec`、`CreateRelease`）
- [x] `worker`のProbe検証: ポートがあるときは`tcp`を許す。`http`は`worker`では不可のまま
- [x] Orchestrator: ポートを持つ`worker`にClusterIPの`Service`だけを作る（`buildService`、`ApplicationReconciler`）。ポートを外した`worker`のReleaseでは`Service`を消す
- [x] SDK（3言語）・CLI・Console・MCP・docs（`application-execution-design.md`、ADR-0085の「TCPはスコープ外」に本ADRへの参照を足す）
- [x] Kindでの確認（2026-12-19、`kind`プロファイル）: ポートを持つ`worker`（Postgres、`USER 70`の自前イメージ）が`Available`になり、`status.hostname`は空、ClusterIPの`Service`（5432/TCP）だけが作られ、IngressRouteとCanaryは作られない。他のNamespaceのPodと、`workload-kind=workspace`のPodからは届かない。同じEnvironmentの通常のPodからは届く（`allow-same-namespace`、上の6番）
- [x] 作業場所（ADR-0174）から届くことの確認（2026-12-20）: ADR-0174の`application_access`で、`<Application id>:<port>`に届く

## Alternatives Considered

### Alternative 1: `web`のまま、公開しない指定（`access: INTERNAL`）を足す
- **Pros**: `web`のポートとProbeの仕組みをそのまま使える。
- **Cons**: `web`は、ホスト名、IngressRoute、Canary、HTTPのProbeを前提にした作りで、公開しない指定が全部に効く。`worker`との違いが曖昧になる。
- **Why not**: ADR-0085の区別（公開する／しない）を崩す。`worker`にポートを足す方が、変更が小さい。

### Alternative 2: 公開しない第3の種類（例: `service`）を足す
- **Pros**: 意味が明確。
- **Cons**: 種類が増え、`kind`の分岐が全ての層（proto、CRD、検証、Orchestrator、SDK、Console）に増える。`worker`との違いは、`Service`とポートだけ。
- **Why not**: 省リソースと単純さの基準に反する。差が小さいので、`worker`の任意のポートで足りる。

### Alternative 3: ミドルウェアをTCPで外へ公開する（ポートごとのentryPoint、LB）
- **Pros**: 手元からも届く。
- **Cons**: ポートごとのentryPointかLBが要る。ADR-0085がスコープ外とした理由が、そのまま当てはまる。デバッグ用のDBを公開する形になる。
- **Why not**: 今回の用途（作業場所からの接続）に要らない。外へ出す需要が出たら、別のADRで決める。

## Consequences

- `worker`は、ポートを持てる分だけ、`web`との違いが小さくなる。違いは、公開経路（ホスト名、IngressRoute）、Canary、HTTPのProbeの有無。
- ポートを持つ`worker`はクラスタ内のServiceとして見え、他のNamespaceからは届かない。同じEnvironmentのApplicationとFunctionからは、既存の`allow-same-namespace`で届く。作業場所とBuildへ届かせる仕組みは、ADR-0174だけである。
- `Release`の検証が、`kind`と`port`と`probe`の組み合わせになる。`validateKind`のテストを足す。
- 互換の仕組みは足さない（AGENTS.mdの方針）。既存の`worker`は、ポート無しのまま変わらない。
