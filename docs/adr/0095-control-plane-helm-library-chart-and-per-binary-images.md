# ADR-0095: control-planeサービスは共通のlibrary chartとサービスごとのchartでデプロイし、イメージはバイナリごとに作る

**Date**: 2026-10-03
**Status**: accepted（2026-12-20にlibrary chartの決定を改訂）
**Deciders**: lon9, Claude

## Context

`cmd/`には19個のバイナリがあるが、control-planeサービスのDockerfileもHelm chartも存在しない。Dockerfileがあるのは`web-console`と`registry-s3-credentials`のみで、`deploy/helm/`にあるのはインフラ系（`otel-collector`・`jaeger`・`prometheus`・`flagger`）、`iam-nodeagent`、NetworkPolicy系、`web-console`である。`deploy/storage`・`deploy/orchestrator`・`deploy/zot`・`deploy/helm/seaweedfs`は素のYAMLで、流儀が混在している（[project-service-implementation-todo.md](../todo/project-service-implementation-todo.md) Phase 5が「参考にすべき既存パターンがない」として保留していた）。

サービスは1つの`cmd/`に収まらない。たとえばauditは`audit-admin`・`audit-writer`・migrate Job・prune/archiveのCronJobを持ち、IAMはadmin・authz・nodeagentに分かれる。設定は環境変数中心で、`iam-admin`だけで34個ある。次はすでに決まっている。

- Podの`terminationGracePeriodSeconds`は、シャットダウン時間（20秒＋監査のflush10秒＋observability5秒）より大きくする（RUNBOOK）
- 全コンテナがrequestsとlimitsの両方を宣言する（省リソース方針）
- migrate Jobが先、本体が後。本体は起動時にマイグレーションしない（audit-logの2026-10-03の決定）
- 監査を本番で有効にする前に、Traefikだけをingressに許可するNetworkPolicyを入れる（audit-logの2026-09-22の項）

## Decision

1. **サービスごと（ワークロードごと）のchart**（`deploy/helm/iam-admin`・`project-admin`・`audit-admin`など）にする。共通の既定は、library chart `deploy/helm/minerva-service`ではなく、**同一ファイルを各chartに複製し、同一性テストで固定する**形で持つ（2026-12-20に実態へ合わせて改めた。最初の決定はlibrary chartだったが、実装は`templates/scaling.yaml`などの複製を選び、`deploy/helm/scaling_test.go`が`scaling.yaml`の同一性を固定している。経緯は[scalability-implementation-todo.md](../todo/scalability-implementation-todo.md)）。サービスごとにリリースとスケールを独立させる。全サービスを1つの傘chartにはしない
2. **イメージはバイナリごとに別イメージ**とし、Dockerfileは1つで`ARG CMD`によりバイナリを選ぶ（distroless static、非root）。全バイナリを1つのイメージに入れない
3. **シークレットはchartで作らない**。`existingSecret`で参照するだけとし、運用者が既存の仕組みで用意する（値がHelmのリリース履歴に残らない）
4. **migrateは`pre-install`・`pre-upgrade`のHelm hook Job**とする。本体のワークロードは起動時にマイグレーションを行わない
5. **各chartが持つ既定**（複製ファイルと同一性テストで揃える）:
   - requestsとlimitsは必須（未設定は`helm template`で失敗させる）
   - `terminationGracePeriodSeconds`の既定は45秒
   - 非root、`readOnlyRootFilesystem`、PSS `restricted`相当、readiness/liveness probe
   - OTLPのendpointを値として受ける
   - `pkg/authz`を使うサービスには、Node Agentのソケット（hostPath、読み取り専用）をマウントするオプション
   - NetworkPolicyを同梱する（既定で全拒否、ingressはTraefikからのみ許可）
6. **既存の素のYAML（storage・orchestrator・zot・seaweedfs）は今回は移行しない**。順次Helm化する
7. テストは既存の`chart_test.go`と同じ形式（`helm template`の構造検証）とする

## Alternatives Considered

### Alternative 1: 全サービスを1つの傘chartにする
- **Pros**: 1回のリリースで全体を展開できる
- **Cons**: サービスごとの独立したリリース・ロールバックができない。1つの値の誤りが全体に影響する
- **Why not**: サービス独立性（各サービスのdesign docとADR）と合わない

### Alternative 2: 全バイナリを1つのイメージに入れる
- **Pros**: ビルドと配布が1つで済む
- **Cons**: 19個のバイナリで数百MBになり、ノードが載せるのは一部のサービスだけなのにプルが重い。1つの脆弱性が全サービスのイメージに及ぶ
- **Why not**: 省リソース方針に合わない

### Alternative 3: サービスごとにchartを複製し、共通部分をコピーする
- **Pros**: library chartの学習コストがない。chartごとにレンダー結果が独立し、共通部分の変更が全サービスに波及しない
- **Cons**: 同じ既定（requests/limits、grace period、NetworkPolicy）が乖離しやすい
- **Why not（当初）**: 既定の入れ忘れを構造で防げない
- **2026-12-20の改訂**: 実際にはこの案を採った。乖離は、複製ファイルの同一性テスト（`scaling_test.go`）で防ぐ。`serviceaccount.yaml`（29個）・`scaling.yaml`（26個）・`_helpers.tpl`（11個）が、chart名を伏せると同一で、`deployment.yaml`はchartごとに違う。約70chartをlibrary chartへ寄せるにはレンダー結果の差分確認が要り、作業量に見合う利益が小さいと判断した

## Consequences

### Positive
- 全サービスが同じ基準（リソース、停止猶予、権限、NetworkPolicy）でデプロイされる
- 「migrateが先、本体が後」と、Traefikのみを許可するNetworkPolicyが、デプロイの定義として表現される
- シークレットがHelmの履歴に残らない

### Negative
- Dockerfileの整備が先に要る
- 素のYAMLと混在する期間が続く

### Risks
- Helm hookのmigrate Jobが失敗した場合の運用（再実行と、`helm upgrade`の失敗の扱い）をRUNBOOKに書く必要がある
- 複製ファイルが乖離する。同一性テストを置いて検知する（`scaling.yaml`は`deploy/helm/scaling_test.go`。他の複製ファイルにも同種のテストが要るかは、乖離が起きた時点で判断する）

## Related

- [ADR-0044](0044-audit-log-storage-strategy.md)・[audit-log-implementation-todo.md](../todo/audit-log-implementation-todo.md): migrateとランタイムの資格情報の分離（2026-10-03の決定）
- [ADR-0016](0016-oss-public-cloud-positioning-web-console.md): `web-console`のchart（既存）
