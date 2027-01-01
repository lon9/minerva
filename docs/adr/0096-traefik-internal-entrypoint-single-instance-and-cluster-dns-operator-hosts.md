# ADR-0096: Traefikのinternal entryPointは1つのTraefikに持たせて公開Serviceに載せず、内部ホスト名はクラスタ内DNSのServiceにする

**Date**: 2026-10-03
**Status**: accepted
**Deciders**: lon9, Claude
**Refines**: [ADR-0022](0022-iam-platform-admin-network-boundary.md)（ネットワーク境界の実現方式）

## Context

[ADR-0022](0022-iam-platform-admin-network-boundary.md)は、CheckPermissionを持たないOperator専用のRPC（`IamPlatformAdminService`など）の保護を、公開`web` entryPointとは別の`internal` entryPointに置くことで実現するとした。しかし`internal`の定義は、ローカルの静的設定（`deploy/dev/traefik/local/traefik-static.yml`、`:8001`）にしかなく、本番でどう実現するかは決まっていなかった（[iam-implementation-todo.md](../todo/iam-implementation-todo.md) Phase 12）。

`internal`の用途は2つある。

1. Operator Console（ブラウザ）から、Operator専用のRPCへ。VPNまたは内部網経由
2. サービス間の`ServiceOperatorService`呼び出し。サービスごとの`operator_endpoint`（例: `audit-operator.internal`）を登録し、Traefikが`:authority`（Host）で振り分ける

`*.internal`はクラスタ内DNSに存在しない名前で、`audit-admin`へ直接解決するとForwardAuthを飛ばして常に`Unauthenticated`になる（RUNBOOK）。開発クラスタは上流の`traefik/traefik` chartを`--set`で入れている。`deploy/helm/flagger`のように、上流chartをdependencyに持つラッパーchartの前例はある。

## Decision

1. **1つのTraefikに`internal` entryPointを持たせ、公開のService（LoadBalancer）には載せない**。内部用のClusterIP Serviceを別に作り、`internal`のポートはそちらにだけ公開する。Deploymentは分けない（省リソース方針）。公開Serviceのポートに`internal`が含まれないことを、`helm template`のテストで固定する
2. **内部ホスト名は、クラスタ内DNSの名前にする**。サービスごとに、Traefikの内部用ポートを指す小さなClusterIP Serviceを作る（例: `audit-operator.traefik.svc.cluster.local`）。`operator_endpoint`の既定値と、TraefikのHostルールを同じ名前にそろえる。`*.internal`は廃止する。ローカル開発（`*.localtest.me`）は変えない
3. **`internal`のポートへのingressはNetworkPolicyで制限する**。許可するのは、`ServiceOperatorService`の呼び出し元（IAM Admin、Project Serviceなど）と、運用者が値で指定するOperatorの接続元だけとする
4. **Operator Consoleのブラウザ経路は、chartではClusterIPまでを担う**。VPNや内部LBでの公開は、運用者がvalues（Serviceのannotationの透過）で設定する。特定のクラウドを前提にしない
5. **`deploy/helm/traefik`にラッパーchartを置く**（上流の`traefik`をdependencyに持つ）。静的設定（`web`・`internal`・`apps`・`metrics`）、ルーターとミドルウェア（`deploy/helm/traefik/dynamic/*.yml`）、内部用のService群、NetworkPolicyを持つ。[ADR-0095](0095-control-plane-helm-library-chart-and-per-binary-images.md)のテスト方式（`helm template`の構造検証）に従う

## Alternatives Considered

### Alternative 1: 内部用に別のTraefik Deploymentを立てる
- **Pros**: 公開Traefikと完全に分離できる
- **Cons**: Traefikのリソースが倍になる。設定が2系統になる
- **Why not**: 省リソース方針に合わない。Serviceの公開範囲とNetworkPolicyで、必要な分離は得られる

### Alternative 2: `*.internal`を維持し、CoreDNSのzoneまたはrewriteで解決する
- **Pros**: 既存の名前とRUNBOOKの記述を変えずに済む
- **Cons**: CoreDNSの設定変更がクラスタごとに要り、設定ミスで`audit-admin`へ直接解決する事故が起きうる
- **Why not**: クラスタに依存せず動く方式を優先する

## Consequences

### Positive
- 認可を持たないRPCの経路が、公開LBに出ないことをテストで固定できる
- どのクラスタでも、DNSの設定変更なしに動く

### Negative
- ホスト名の変更が、`service-operator-routers.yml`・関連テスト・RUNBOOK・各サービスの`operator_endpoint`の既定値に及ぶ
- Operator Consoleの公開は、運用者の設定に依存する

### Risks
- 同じTraefikのPodなので、Podに到達できる主体はNetworkPolicyが外れていれば`internal`のポートにも到達できる。NetworkPolicyの適用を、デプロイの前提とする
- 内部用のService群は、サービスが増えるたびに追加が要る（`ServiceOperatorService`の実装者を追加するときの手順に含める）

## Related

- [ADR-0022](0022-iam-platform-admin-network-boundary.md)・[ADR-0023](0023-operator-only-rpcs-on-platform-admin-service.md)・[ADR-0075](0075-service-lifecycle-declaration-in-service-operator-contract.md)
- [ADR-0095](0095-control-plane-helm-library-chart-and-per-binary-images.md)
