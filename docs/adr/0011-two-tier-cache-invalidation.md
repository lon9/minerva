# ADR-0011: キャッシュ無効化はL2をpush型即時削除、L1はTTLのみとする

**Date**: 2026-09-04
**Status**: accepted
**Deciders**: lon9

## Context

実効権限キャッシュ（L1: Node Agentのインメモリキャッシュ、L2: Redis）の無効化方式を決める必要があった。全ノードのNode AgentへRoleBinding変更を即時伝播するにはPub/Sub等の配信経路が必要になるが、メッセージブローカーの選定自体がまだ未決定（control-plane-architecture.md 10章）である。

## Decision

L2（Redis）はRoleBinding/group_members変更時にIAM Adminが書き込み完了後、対象Projectの`iam:effective_perms:{project_id}:*`を一括削除する即時（push型）無効化とする。L1（Node Agentのインメモリキャッシュ）はPhase1ではpush型の無効化を行わず、TTL 5秒・LRU上限10万エントリのみで失効させる。

## Alternatives Considered

### Alternative 1: L1もpush型（Pub/Sub等）で即時無効化する
- **Pros**: 権限失効が即座にクラスタ全体へ反映される
- **Cons**: 全ノードのNode Agentへの配信経路（メッセージブローカー）が必要
- **Why not**: メッセージブローカーの選定自体が未決定であり、Phase1で先取りして作り込む理由がない（YAGNI）。ブローカー選定と同時に自動的に採用する話ではなく、TTL 5秒の運用実績で失効即時性が業務要件上不十分と判明した場合にのみpush型への強化を検討する

## Consequences

### Positive
- Phase1でメッセージブローカーの選定・実装を先取りする必要がない
- L2のpush型無効化により、権限変更はRedis経由で比較的速やかに反映される
- TTL 5秒・LRU10万エントリという具体値により、権限revoke後の反映最大遅延の上限と、1ノード上の全Podのホットパスカバレッジをバランスさせている

### Negative
- 権限失効がクラスタ全体に反映されるまで最大でL1のTTL秒（5秒）だけ遅延しうる

### Risks
- 業務要件上、5秒の遅延が許容できないケースが将来発生する可能性がある。その場合はメッセージブローカー選定と合わせてpush型への強化を検討する
