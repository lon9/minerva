# ADR-0173: 作業場所の設計由来の制約を外し、安全の土台は外さない。最初に`large`プランを足す

**Date**: 2026-12-18
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0161](0161-workspaces-are-gvisor-pods-run-over-kube-exec-with-no-network.md)は、作業場所をgVisorのPodとして決めた。そのときの初期値（プラン`small`・`medium`、固定のイメージ一覧、1回4MiBのファイル、45秒の`exec`、`INTERNET`の二択、Projectあたり10個）は、エージェントが1体で短い検証をする前提だった。

Phase 5（並列開発、[TODO](../todo/agent-platform-implementation-todo.md)）は、複数のエージェントがminerva自体を並列に開発する。2026-12-18にKindで測ると、`medium`でも`services/project`の`go vet`と`go test`は通った（コールド160秒）。詰まったのは、Goが固定のイメージに無いこと、`exec`の45秒、ファイルの4MiB、リポジトリ全体の取得である。

## Decision

1. **外す制約（設計由来）。** プランが2つだけであること、固定のイメージ一覧、1回4MiBのファイル、45秒の`exec`、`INTERNET`が全開か全閉の二択であること、Projectあたり10個。これらは項目ごとに別の変更で外す。この順序は決めない。互換性は要らない（AGENTS.md）。
2. **外さない制約（安全の土台）。** gVisor、非root、`capabilities.drop: [ALL]`、APIサーバーとメタデータへ届かない拒否、`useInternet`をadminの段に置くこと、作業場所に秘密を置かないこと、承認と停止の仕組み。ADR-0161の「権限を広げる点」はそのまま有効である。
3. **プラットフォームは言語に依らない仕組みだけを持つ。** 特定の言語のキャッシュやミラーは作らない。言語ごとの事情は利用者側が持つ。
4. **`large`プランを足す。** 4 CPU、8GiBのメモリ、ディスク20GiB。requestsとlimitsは同じ値（他のプランと同じ）。足す理由は、並列のビルドとテスト（envtest、`go test`の同時実行）が`medium`の1 CPU・1GiBに収まらない可能性があるため。
5. **Quotaが上限を管理する。** 新しい仕組みは足さない。EnvironmentのQuotaの既定（requests 4 CPU・8Gi）は、`large`1個で使い切る。使うには、運用者がそのEnvironmentのQuotaを上げる。既定のQuotaは変えない（省リソースの基準）。
6. **Projectあたりの数**（`WORKSPACE_ADMIN_MAX_WORKSPACES`、既定10）は設定値のまま残す。Helmの`config.maxWorkspaces`で上げられる。並列のN体に合わせるのは運用者の設定とし、既定は変えない。数を上げても、EnvironmentのQuotaが先に止める。

## Alternatives Considered

### Alternative 1: `medium`を大きくする
- **Cons**: 既に動いている小さな検証が、Quotaを余計に使う。
- **Why not**: プランを足す方が、使う側が選べる。

### Alternative 2: 既定のQuotaを`large`が入る値に上げる
- **Cons**: 全Environmentの上限が上がる。
- **Why not**: 必要なEnvironmentだけ上げればよい。

## Consequences

- `large`の作業場所は、Quotaを上げたEnvironmentでだけ作れる。Quotaが足りなければPodが作れず、作業場所は失敗になる。
- 残りの外す制約は、それぞれ別の変更とADRで扱う（ホスト名で絞った`INTERNET`は許可の範囲を書く必要がある）。
