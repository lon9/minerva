# ADR-0060: Release Serviceのロールアウト戦略はv1でプレーンK8s（Service selector切替・レプリカ比率調整）を自前実装し、Argo Rollouts/Knativeは採用しない

**Date**: 2026-09-28
**Status**: superseded by [ADR-0071](0071-flagger-for-release-rollout-with-traefik-ingressroute.md)（Flaggerを最初から採用する部分のみ。Argo Rollouts・Knative Serving却下の判断は維持。「将来Flaggerへ移行しても薄い委譲で済む」という前提は、FlaggerがDeploymentを所有し`-primary`へ複製する挙動と衝突するため成り立たない）
**Deciders**: lon9, Claude

## Context

Orchestrator（K8sコントローラ）がRelease CRDをreconcileしてBlue/Green・Canaryのロールアウトを実現する方式を決める必要がある。既存の技術選定基準（Edge GatewayでKong/Envoy直書きを却下しTraefikを採用した[ADR-0002](0002-traefik-as-edge-gateway.md)の判断基準と同じ）は、使用リソースの最小化を前提にコストパフォーマンスを最大化する方針を一貫して取っている。

ロールアウト戦略の実現手段として、Argo Rollouts・Knative Serving・Flagger・プレーンK8s（自前実装）の4案を調査した。

- **Argo Rollouts**: 独自の`Rollout` CRDを導入し、既存Deploymentからの移行が必要。コントローラのメモリ使用量は約35MB＋負荷時ピーク。Istio/NGINX/Linkerd等のトラフィック分割機構と統合すれば高度なCanary分析ができるが、それらが無くてもレプリカ比率ベースの基本的なCanaryは可能
- **Knative Serving**: `service`/`configuration`/`revision`/`route`など複数CRDを持つフルサーバーレスプラットフォーム。scale-to-zero・HTTPリクエスト駆動のトラフィック制御が前提で、Application CRDが持つ「任意のmin/max replica」というスケーリングモデル（[application-execution-design.md](../design/application-execution-design.md)）と根本的に相容れない
- **Flagger**: 既存Deploymentをそのままwatchする方式（移行不要）。コントローラのメモリ使用量は約24MBと軽量。Traefikを含む複数のIngressコントローラと統合可能で、Blue/Greenは追加依存なしで動作、CanaryはIngressコントローラ連携が必要（本プラットフォームは既にTraefikを採用済みのため要件を満たす）。Prometheus連携による自動分析・自動ロールバックが強み
- **プレーンK8s（自前実装）**: Blue/GreenはServiceのselector書き換えのみで実現でき追加コストゼロ。CanaryはDeploymentを複数世代持ち、レプリカ数比率で流量を粗く制御する（Serviceのselectorが複数Deploymentのpodにマッチする挙動を利用）。自動分析・自動ロールバックは持たず、進行判断は`pauseSeconds`経過後の自動昇格または明示的な操作に限られる

## Decision

**v1のRelease Serviceのロールアウト実装は、プレーンK8s（Deployment複数世代＋Service selector切替、レプリカ比率によるCanary）を自前実装する。** Argo RolloutsとKnative Serving採用は却下する。将来、自動Canary分析・自動ロールバックが必要になった場合は、既存Deployment/Serviceの構造を変えずに済むFlaggerへの移行を第一候補として検討する（本ADRでは採用しない。移行の要否と時期は別途判断する）。

## Alternatives Considered

### Alternative 1: Argo Rollouts採用
- **Pros**: トラフィックシフト・Canary分析の機能が最も豊富。GitOpsエコシステム（Argo CD等）との親和性が高い
- **Cons**: 既存Deploymentから独自`Rollout` CRDへの移行が必須で、Orchestratorが生成するワークロード定義がすべてArgo Rollouts固有の型に縛られる。コントローラのメモリ使用量もFlaggerよりおよそ大きい
- **Why not**: 移行コストとメモリオーバーヘッドが、現時点でのCanary分析要件（v1では手動昇格で十分）に見合わない。省リソース優先の技術選定基準に反する

### Alternative 2: Knative Serving採用
- **Pros**: リクエスト駆動のオートスケーリング・Blue/GreenトラフィックスプリットがOOTBで揃っている
- **Cons**: scale-to-zero・HTTP限定という強いオピニオンを持ち、Application CRDが要求する「任意のmin/max replicaでのスケーリング」（HTTP以外のワークロードも含む一般的なPaaSアプリケーションモデル）と設計思想が衝突する。導入するとApplication CRDのスキーマ自体をKnativeのRevision/Configurationモデルに合わせて作り直す必要が生じる
- **Why not**: 根本的なモデルの不一致。無理に採用すると将来的なワークロード種別の拡張（バッチジョブ、非HTTP常駐プロセス等）を阻害する

### Alternative 3: Flaggerを最初から採用する
- **Pros**: 既存Deploymentをそのままwatchするため移行コストが低く、Prometheus連携の自動ロールバックがv1から手に入る。メモリオーバーヘッドも小さい（~24MB）
- **Cons**: 現時点でPrometheus連携による自動分析が必須要件ではなく、追加のコントローラPodと学習対象のCRDが増える
- **Why not**: v1のスコープでは過剰。ただしDeployment構造を変えない設計のため将来の移行コストが低く、次の一手として明記するに留める（却下ではなく先送り）

## Consequences

### Positive
- 追加のコントローラPod・CRDを持たずにOrchestratorのreconcile loop内で完結し、省リソース方針と一致する
- Blue/Green・Canaryの内部実装がプレーンなDeployment/Serviceのみで完結するため、将来Flaggerへ移行する際もワークロードの構造（Deployment/Service）自体は変えずに済む
- Application CRDのスケーリングモデル（任意のmin/max replica）を制約なく維持できる

### Negative
- Canaryの自動判定（メトリクスベースの自動ロールバック）を持たないため、v1では「進行を止めて手動で中止/再開する」運用が必要になり、Orchestrator自身に判断ロジックを持たせる余地がない
- Blue/Greenの旧世代Deploymentの保持世代数・削除タイミングなど、Argo Rollouts/Flaggerであれば標準機能として提供される細部を自前で設計・実装する必要がある

### Risks
- 自前state machineのバグが直接本番ロールアウトの信頼性に影響する。CanaryのcanarySteps進行ロジックはOrchestratorの`ApplicationReconciler`（Promote/RollbackがApplicationの`activeReleaseRef`書き換えのため、Application CRDをキーにする。[application-execution-design.md](../design/application-execution-design.md) 5章）に閉じ込め、単体テストで状態遷移を網羅する必要がある（実装時のTDD対象として明記）

## Related

Orchestratorのreconciler構成の詳細は[application-execution-design.md](../design/application-execution-design.md)を参照。[ADR-0002](0002-traefik-as-edge-gateway.md)が示した「省リソース優先でオピニオン付きの重量級ツールを避ける」という技術選定基準の踏襲。
