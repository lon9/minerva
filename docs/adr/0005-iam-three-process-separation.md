# ADR-0005: IAMをAdmin/Authz/Authz Node Agentの3プロセスに分離

**Date**: 2026-09-04
**Status**: accepted
**Deciders**: lon9

## Context

IAMは当初1プロセスとして構想していたが、認可チェック（`CheckPermission`）は全サービスのgRPCインターセプタから高頻度に呼ばれるホットパスであり、User/Role管理などの低頻度な管理系操作とは可用性・スケーラビリティ要件が大きく異なる。同一プロセスに同居させると、ログイン系の負荷や外部IdP（Hydra Admin API・Google OAuth）の障害・レイテンシが認可チェックというプラットフォーム全体のホットパスに波及するカスケード障害の経路になる。

## Decision

IAMを3プロセスに分離する: **IAM Admin**（User/ServiceAccount/Group/Role/RoleBindingのCRUD、Hydra login/consent provider。低頻度・書き込み中心）、**IAM Authz**（`CheckPermission`系gRPCとForwardAuth用JWT検証HTTPエンドポイント。高頻度・読み取り専用）、**IAM Authz Node Agent**（`IamAuthzService`と同一インターフェースをノードローカルのインメモリキャッシュ付きで提供するDaemonSet）。IAM Admin/IAM Authzは同じPostgresスキーマとRedisインスタンスを参照するが、IAM Authzは読み取り専用DBユーザーで接続する。

## Alternatives Considered

### Alternative 1: 単一プロセスとして実装する（当初案）
- **Pros**: サービス数が少なく実装・デプロイがシンプル
- **Cons**: 低頻度・外部依存を持つ管理系操作と、高頻度・読み取り専用の認可チェックが同じ可用性ドメインに同居する
- **Why not**: Hydra Admin API・Google OAuthの障害やレイテンシが、全サービスから呼ばれる認可チェックのホットパスをブロックするカスケード障害の経路になる

## Consequences

### Positive
- IAM Authzは低頻度な管理系操作の障害・負荷から独立してスケール・運用できる
- IAM Authzが読み取り専用DBユーザーで接続するため、多層防御として管理系操作への波及を防げる（DBレベルの最小権限）
- ForwardAuth（JWT検証）をIAM Authzに同居させることで、全外部リクエストのホットパスをIAM Adminの外部依存から切り離せる

### Negative
- サービス数が増え、デプロイ・監視対象が3プロセスに増加する
- IAM Authzの可用性がプラットフォームへの全外部アクセスに直結するため、冗長化・スケーリング要件が実質的に上がる

### Risks
- IAM Authz自体が到達不能な場合はfail-closedとなり全リクエストが拒否される。この可用性リスクは意図したトレードオフ（可用性よりセキュリティ優先）として明示的に受け入れている（[ADR-0012](0012-fail-closed-authz-with-node-agent-fallback.md)参照）
