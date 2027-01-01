# ADR-0009: L1キャッシュの配置にDaemonSetを採用（サイドカーは不採用）

**Date**: 2026-09-04
**Status**: accepted
**Deciders**: lon9

## Context

認可チェックのホットパスを高速化するノードローカルのインメモリキャッシュ（L1）を、どのようにPodへ配置するかを決める必要があった。呼び出し元はテナントが実行するアプリケーションではなく、コントロールプレーン自身の内部サービス（Project/Application/Build等）であり、対象Pod数はコントロールプレーンのレプリカ数程度に収まる。

## Decision

L1キャッシュをDaemonSet（各K8sノードに1台常駐）として配置する。

## Alternatives Considered

### Alternative 1: Pod単位のサイドカーコンテナ
- **Pros**: 障害影響範囲が1Podに閉じる
- **Cons**: Podのライフサイクルと運命共同体になり、コントロールプレーンのローリングデプロイのたびにキャッシュがコールドスタートする。サイドカー注入には通常Mutating Webhookのようなインフラが必要
- **Why not**: 決定的な理由はキャッシュのヒット率とウォームさ。DaemonSetならノード上の全Podでキャッシュを共有でき、ノードのライフサイクルはPodより長寿命なのでデプロイのたびにコールドスタートしない。またサービスメッシュ導入自体が未決定であり、サイドカー注入基盤を先に作るのはYAGNIに反する

## Consequences

### Positive
- ノード上の全Podでキャッシュを共有でき、ヒット率が高い
- コントロールプレーンのローリングデプロイのたびにキャッシュがコールドスタートしない
- Mutating Webhook等のサイドカー注入基盤を新たに構築する必要がない

### Negative
- 単一ノードのNode Agent障害はそのノード上の全Podに影響する（サイドカーなら影響範囲は1Podに閉じていた）

### Risks
- Node Agent障害時の全Pod影響というトレードオフは、IAM Authzへの直接フォールバック（[ADR-0012](0012-fail-closed-authz-with-node-agent-fallback.md)）で緩和される
