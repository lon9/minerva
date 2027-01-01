# ADR-0039: OTel Collectorは中央Deployment（DaemonSetではない）として配置する

**Date**: 2026-09-15
**Status**: accepted
**Deciders**: lon9

## Context

[observability-design.md](../design/observability-design.md)でOpenTelemetryによるトレーシング/メトリクス計装を導入するにあたり、各サービスが送信するOTLPの受け口となるOTel CollectorをどうK8sクラスタに配置するかを決める必要があった。認可チェックのL1キャッシュ（Node Agent）は「対象PodがコントロールプレーンのPod数程度に収まる」という前提のもと[ADR-0009](0009-daemonset-over-sidecar-for-l1-cache.md)でDaemonSetを採用しており、Collectorも一見同じ前提が当てはまるように見えるため、同じ配置を踏襲すべきかを検討した。またプロジェクトの技術選定基準は「使用リソース最小化を前提にコスパを最大化するアーキテクチャ」である。

## Decision

OTel CollectorはDaemonSetではなく、少数レプリカ（2）の中央Deploymentとして配置する。各サービスは固定のk8s Service DNS名（例: `otel-collector.observability.svc.cluster.local:4317`）に対してOTLP/gRPCでエクスポートする。

## Alternatives Considered

### Alternative 1: DaemonSet（ADR-0009と同型）
- **Pros**: ノードローカルなので送信先までのレイテンシが最小。単一ノードのCollector障害の影響範囲がそのノードに閉じる
- **Cons**: ノード数ぶんCollectorレプリカが常時稼働し続ける
- **Why not**: ADR-0009がDaemonSetを選んだ決定的理由は、L1キャッシュが「ノード上の全Podでキャッシュを共有でき、ノードのライフサイクルがPodより長寿命なためローリングデプロイのたびにコールドスタートしない」というキャッシュ特有の事情だった。OTLPエクスポートはリクエストパス上の同期呼び出しではなく非同期のバッチ送信であり、この理由が当てはまらない。ノード数に比例して常時リソースを確保することになり、使用リソース最小化の方針と相性が悪い

### Alternative 2: サービスごとのサイドカーコンテナ
- **Pros**: 障害影響が1Podに閉じる
- **Cons**: サイドカー注入基盤（Mutating Webhook）が必要
- **Why not**: ADR-0009が同じ理由（サービスメッシュ導入自体が未決定の状態でサイドカー注入基盤を先に作るのはYAGNIに反する）で既に退けている選択肢であり、ここでも同様に当てはまらない

### Alternative 3: Collectorを置かず、各サービスからバックエンドへOTLPを直接送信する
- **Pros**: 運用コンポーネントが1つ減る
- **Cons**: バッチ処理・リトライ・将来的なk8s属性付与（`resourcedetection`プロセッサ）等を一元化できず、バックエンドを切り替えるたびに全サービスの設定変更・再デプロイが必要になる
- **Why not**: トレース/メトリクスバックエンド自体が未選定（observability-design.md 14章）であり、architecture doc 10章の「サービスメッシュ導入の要否」同様に先送り可能な決定を今結びたくない。Collectorという抽象化層を挟むコストは2Pod程度に収まり、バックエンド差し替えの柔軟性の方が現時点では上回る

## Consequences

### Positive
- 総Pod数がクラスタのノード数に依存せず一定に保たれる（コスパ最大化の方針に沿う）
- Collector自体の負荷に応じて独立にスケールできる（ノード数とは無関係にレプリカ数を調整できる）
- バックエンド切替がCollector設定変更のみで完結し、各サービスの再デプロイが不要

### Negative
- 各PodはDaemonSetのようなlocalhost到達性を持たず、ネットワーク越しにCollectorへ到達する必要がある

### Risks
- Collectorが単一障害点化しないよう最低2レプリカ + ヘルスチェックを前提とする。ただしこの可用性要件は認可のホットパス（fail-closed、[ADR-0012](0012-fail-closed-authz-with-node-agent-fallback.md)）とは性質が異なり、Collectorが一時的に落ちてもテレメトリが欠落するだけでリクエスト処理自体は継続する（意図的にfail-open的挙動を許容する）
