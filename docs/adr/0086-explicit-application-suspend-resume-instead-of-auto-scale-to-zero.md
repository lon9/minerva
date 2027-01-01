# ADR-0086: 自動scale-to-zeroの代わりに明示的なApplicationの停止・再開を採る

**Date**: 2026-09-29
**Status**: accepted
**Deciders**: lon9, Claude

## Context

使っていないApplicationも、Podの分だけEnvironmentのQuotaとクラスタの資源を持ち続ける。省リソース方針（使用リソース最小化を前提にコスパを最大化する）からは、アイドル時にレプリカを0にできることが望ましい。

ただし、自動でscale-to-zeroするには次の制約がある。

- 標準のHPAは`minReplicas`が1以上で、0にできる`HPAScaleToZero`はアルファのフィーチャーゲートであり、本番では使えない。自動で0にするにはKEDAなどの別コンポーネントが必要になる
- 0から起こすには、リクエストを受け止めて待たせる仕組み（KEDAのHTTP add-on等）をリクエスト経路に挟む必要がある。ロールアウトの重み付けを`TraefikService`とFlaggerに委譲している構成（[ADR-0071](0071-flagger-for-release-rollout-with-traefik-ingressroute.md)）と衝突する
- workerは、キュー長などのイベントを見ない現行方針（[ADR-0085](0085-worker-application-kind-and-job-crd-on-native-batch.md)）では、0から起こす契機がない
- アイドル時ゼロ・コールドスタート・リクエスト駆動は、FaaSの`Function` CRD（[ADR-0064](0064-faas-as-separate-function-crd-caas-first.md)）が扱う領域である

## Decision

Applicationの`minReplicas: 0`と自動のscale-to-zeroは採用しない。代わりに、**明示的な停止・再開**を追加する。

- `Application.spec.suspended: bool`（既定`false`、可変）を追加する。`SuspendApplication`・`ResumeApplication`のRPCは、この値を書き換えるだけとし、認可は`UpdateApplication`と同じ権限で行う
- `suspended: true`のとき、`ApplicationReconciler`はDeploymentを0レプリカにし、HPAとFlagger Canaryによる制御を止める。Service・IngressRoute・ServiceAccountは残す。停止中の`web`へのリクエストは、Serviceにendpointがないため、Traefikの既定の503応答になる（専用ページはv1で作らない）
- 停止中も`CreateRelease`と`activeReleaseRef`の切り替え（Rollbackを含む）は受け付け、Deploymentのpod templateには反映するが、Podは起動せず、ロールアウト（canary・分析）も行わない。`Release.status.phase`は`Pending`のままにする
- 再開時は、`activeReleaseRef`のReleaseを、rolloutStrategyに関わらずcanaryを経由せずに一括でデプロイする（Rollbackと同様に扱う）。分析はスキップする
- `Application.status.conditions`に`Suspended`を追加し、`readyReplicas`は0になる。停止・再開は監査ログに残す
- Environment単位の一括停止のRPCは作らない（CLI/SDKが各Applicationに対して行う）
- アイドル検知による自動停止と、リクエスト駆動の自動起動は、Function CRD（FaaS）の設計で扱う。本ADRの対象外

## Alternatives Considered

### Alternative 1: v1では停止の仕組みを持たない（`minReplicas >= 1`のまま）
- **Pros**: 最小。既存の設計を変えない
- **Cons**: 使っていないApplication（開発用Environmentなど）が資源を持ち続ける
- **Why not**: 停止・再開はDeploymentのレプリカとフラグの切り替えだけで実現でき、コストが小さい

### Alternative 2: KEDAとHTTP add-onによる自動scale-to-zero
- **Pros**: アイドルで自動的に0になり、リクエストで起動する。省リソースの効果が最大
- **Cons**: 常駐コンポーネント（KEDAとインターセプター）が増え、リクエスト経路が変わる。Flagger・`TraefikService`との整合が必要になり、canary中の重み付けとの関係が複雑になる。workerには効かない
- **Why not**: ADR-0071の構成と衝突し、影響範囲が大きい。自動のアイドル制御はFaaSに任せるのが適切

### Alternative 3: `minReplicas: 0`を許可し、HPAScaleToZeroに頼る
- **Pros**: 追加コンポーネントが不要
- **Cons**: アルファのフィーチャーゲートで本番に使えず、起こす契機もない
- **Why not**: 成熟していない機能に依存できない

## Consequences

### Positive
- Flagger・HPA・Traefikの構成を変えず、追加の常駐コンポーネントなしで、使わないApplicationの資源を解放できる
- 停止中のPod分のQuotaが空き、他のApplicationやBuild・Jobが使える
- webとworkerの両方に同じ仕組みで適用できる

### Negative
- 手動の操作であり、アイドルでの自動停止・リクエストでの自動起動はできない
- 停止中の`web`は503を返す。利用者が再開するまで復旧しない
- 停止中のRelease切り替えの意味（ロールアウトを再開時まで保留）が、通常のロールアウトと異なる

### Risks
- Flaggerが管理するprimary Deployment（`<application-id>-primary`）を0にした場合の挙動は、実機で検証した（2026-09-30、[スパイク計画](../spikes/application-execution-spike-plan.md)の項目9）。Flaggerはアイドル中にprimaryを戻さず、0のまま保つ。一方、**Canary CRDを削除するとprimary・Service・TraefikServiceが`ownerReferences`でGCされ、再作成してもprimaryは1レプリカで作られ元の数に戻らない**ため、停止・再開にCanaryの削除・再作成は使わない。方式は「`Canary.spec.suspend: true` + primaryを0 + 元Deploymentは0のまま」（再開は逆順）。suspendなしでprimaryが0のままpod templateを更新すると、Flaggerが0 Podのprimaryへ75%を向けたまま25%のcanaryを始めてしまうため、`suspend`は必須。HPA付きと`revertOnDeletion: true`は未検証
- 停止中のApplicationは、利用量のメータリング（未決事項14番）で稼働時間を分けて数える必要がある
