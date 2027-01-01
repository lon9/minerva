# ADR-0064: 将来のFaaSはApplication CRDを転用せず別のFunction CRDとし、CaaSを先に実装する

**Date**: 2026-09-28
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0060](0060-plain-k8s-rollout-strategy-over-argo-rollouts.md)は、Release Serviceのロールアウト戦略としてKnative Servingを検討し、「Application CRDが要求する『任意のmin/max replicaでのスケーリング』（HTTP以外のワークロードも含む一般的なPaaSアプリケーションモデル）と設計思想が衝突する」という理由で却下した。

その後、将来的に関数単位（FaaS）の実行基盤も提供したいという要望が出た。ここで2つの論点が生じる。

1. FaaSを提供する際、Application CRDを拡張してKnativeへ統一すべきか
2. コンテナ実行基盤（CaaS: Application/Build/Release/Orchestrator）とFaaSのどちらを先に実装すべきか

## Decision

**FaaSはApplication CRDを拡張・転用せず、別の`Function` CRD/サービスとして新設する。Knative Servingを採用する場合はFunction専用とし、Applicationには適用しない。実装順序はCaaS（既存4サービス）を先とする。**

### 1. Knative統一を採用しない理由

ADR-0060で「Applicationのモデルに合わない」とした特性（HTTPリクエスト駆動のscale-to-zero、非HTTPワークロードのサポート外）は、**FaaSには逆に好適**である。Application/Functionを1つの基盤に統一しようとすると、次のいずれかになる。

- CaaS側の非HTTPワークロード（worker、バッチ、常駐プロセス）をKnativeのリクエスト/レスポンス型に無理に押し込む
- Knative Eventingのような別コンポーネントを追加でCaaS側にも導入する

いずれも「統一によるシンプル化」のメリットを打ち消す。したがって、**Application（CaaS）はADR-0060の通りプレーンK8sのまま維持し、Function CRDのみKnative Servingを採用する**、という使い分けが妥当である。

### 2. 開発順序: CaaS先

- [application-execution-design.md](../design/application-execution-design.md)はCaaS（Application/Build/Release/Orchestrator）の設計がほぼ完了しており、実装の着手障壁が低い
- Build Service（source→imageパイプライン）はFunction CRDからも再利用できる見込みが高く、先に安定させておく価値がある
- Environment/Namespace払い出し（[ADR-0059](0059-environment-crd-for-namespace-bootstrap.md)）はFunction側もそのまま乗る想定であり、CaaSでの実運用を通じて枯らしておくのが合理的
- Knativeという新規の重量コンポーネントの導入は、実際にFaaSに着手するタイミングまで先送りする（省リソース方針、[ADR-0060](0060-plain-k8s-rollout-strategy-over-argo-rollouts.md)と同じ判断基準）

## Alternatives Considered

### Alternative 1: Application CRDをKnativeベースに作り直し、CaaS/FaaSを単一モデルに統一する
- **Pros**: 実行基盤が1つになり、運用対象のコントローラが減る
- **Cons**: Application CRDが要求する非HTTP・常駐ワークロードのサポートを失うか、Knative Eventing等の追加導入が必要になる。ADR-0060の却下理由がそのまま再発する
- **Why not**: 根本的なモデルの不一致を解消できない

### Alternative 2: FaaSを先に実装する
- **Pros**: 新規性の高い機能を先に出せる
- **Cons**: Build Serviceという共通基盤がまだ存在せず、Function CRDのBuildパイプラインを独自に作ることになる。Knativeという新規重量コンポーネントを、CaaSの安定運用実績がない状態で持ち込むことになる
- **Why not**: 基盤の再利用と段階的なリスク管理の観点でCaaS優先が合理的

## Consequences

### Positive
- Application CRDのスケーリングモデル（任意のmin/max replica、非HTTPワークロード）を制約なく維持できる
- Build Serviceの再利用によりFunction CRD実装時の追加コストを抑えられる
- Knative導入のタイミングを実需要が発生するまで遅らせられる

### Negative
- CaaSとFaaSで異なるワークロード実行機構（プレーンK8s vs Knative）を並行運用することになり、Orchestrator相当のコンポーネントが将来2系統になる

### Risks
- FaaS着手時にKnativeの運用実績がない状態で新規導入するため、学習コストが着手時期に集中する

## Related

- [ADR-0060](0060-plain-k8s-rollout-strategy-over-argo-rollouts.md): Application CRDに対するKnative却下の原理
- [ADR-0059](0059-environment-crd-for-namespace-bootstrap.md): Function CRDも再利用する想定のEnvironment/Namespace払い出し
- [application-execution-design.md](../design/application-execution-design.md)
- [ADR-0108](0108-faas-runtime-knative-configuration-with-self-generated-ingressroute.md)〜[ADR-0110](0110-function-triggers-http-and-schedule-first-pubsub-via-dispatcher.md)・[function-design.md](../design/function-design.md): 本ADRの方針の具体化（2026-10-12、proposed）
