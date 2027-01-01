# ADR-0012: 認可はfail-closedを原則とし、Node Agent障害時はIAM Authzへ直接フォールバックする

**Date**: 2026-09-04
**Status**: accepted
**Deciders**: lon9

## Context

認可チェック経路（Node Agent → IAM Authz → Redis/Postgres）のいずれかが障害を起こした場合の挙動を決める必要があった。単一ノードのNode Agent障害でそのノード上の全サービスが機能不全になるのは可用性上望ましくないが、キャッシュが存在しない状態で安易に許可を返すのはセキュリティ上のリスクになる。

## Decision

認可は失敗時にfail-closed（=deny）を原則とする。ただし`pkg/authz`はNode Agentへの接続（UDS）が確立できない場合、IAM Authzへの直接gRPC呼び出し（クラスタネットワーク経由）にフォールバックする。この経路ではL1がスキップされるだけでL2（Redis）以降の認可ロジックは変わらないため安全性は損なわれない。IAM Authz自体（L2/L3を含む本体）が到達不能な場合はfail-closedとする。

## Alternatives Considered

### Alternative 1: fail-open（キャッシュ不達時は許可）
- **Pros**: 可用性が高く、キャッシュ層の障害がサービス停止に直結しない
- **Cons**: 認可判定なしにリクエストを許可することになる
- **Why not**: 認可はセキュリティクリティカルな判定であり、何もキャッシュがない状態で許可を返すのは受け入れられない

### Alternative 2: Node Agent障害時に即fail-closed（フォールバックなし）
- **Pros**: 実装がシンプル
- **Cons**: 単一ノードのNode Agent障害がそのノード上の全サービスを機能不全にする
- **Why not**: DaemonSet採用（[ADR-0009](0009-daemonset-over-sidecar-for-l1-cache.md)）のトレードオフである「ノード単位の障害影響範囲の広さ」を緩和する必要があった

## Consequences

### Positive
- 認可がセキュリティ上fail-closedであることが一貫して保証される
- Node Agent単体の障害がそのノード上の全サービス機能不全に直結しない（IAM Authzへのフォールバックで緩和）

### Negative
- IAM Authz自体の可用性がプラットフォームへの全アクセスに直結する。IAM Authzの冗長化・スケーリング要件が実質的に上がる（[ADR-0005](0005-iam-three-process-separation.md)参照）

### Risks
- IAM Authzが単一障害点化するリスクは、可用性よりセキュリティを優先するという意図したトレードオフとして明示的に受け入れている

## 更新（2026-11-20、DES-07。DOC-03）

Platform（IAM Authz）不通時の許容は [ADR-0142](0142-platform-outage-keeps-iam-endpoints-fail-closed-with-a-30-second-grace.md) で定めた。本ADRのfail-closedは変えない。IAMモードのテナントエンドポイントは、不通の開始から最大30秒は許可済みの主体が通り、以降は503になる。不通時に古い許可を使い続ける仕組みは入れない。
