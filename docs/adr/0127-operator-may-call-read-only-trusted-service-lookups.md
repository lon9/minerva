# ADR-0127: 読み取り専用で呼び出し元の身元を使わない、信頼済みサービス専用のRPCは、Operatorにも開く

**Date**: 2026-10-24
**Status**: accepted
**Amends**: [ADR-0049](0049-platform-status-via-access-token-claims.md)（ガードの対象）、[ADR-0074](0074-project-lifecycle-soft-delete-and-async-cascade.md)（`GetProjectState`）
**Deciders**: lon9, Claude

## Context

プラットフォームのRPCは、ガードが3層に分かれている。人間のOperatorのみ、Operatorまたは信頼済みシステムサービス、信頼済みシステムサービスのみ。最後の「信頼済みのみ」は、サービス間の呼び出しのために作られた。そのため、人間のOperatorが障害調査や緊急対応で同じ状態を見たいとき、同じ内容を返す別のRPCを探すか、SAとして呼ぶしかなかった。

信頼済みのみのRPCは、2種類に分かれる。
- **呼び出し元の身元が処理の入力になるもの**。`GrantRoleToServiceGroup`は呼び出し元のサービスグループにRoleBindingを付ける。`StoragePlatformAdminService`の3RPCは、認証された`ServiceName`から`sys-<service>-<purpose>`のバケットを決める。人間のOperatorには、サービスグループもservice nameもない。
- **身元を使わないもの**。読み取りの参照が中心で、誰が呼んでも同じ結果になる。

## Decision

信頼済みシステムサービス専用だったRPCのうち、**読み取り専用で、呼び出し元の身元を使わないものだけ**を、Operatorまたは信頼済みシステムサービスに開く。

| サービス | RPC |
|---|---|
| Project | `GetProjectState`、`FindMissingResources`、`GetProjectOrganizations`、`ListClusters` |
| Application | `VerifyApplicationOwnership` |
| PubSub | `ListAllAccounts` |

次は**変えない**（信頼済みのみ）。
- 呼び出し元の身元が入力になるもの: `GrantRoleToServiceGroup`、`StoragePlatformAdminService`の`EnsureSystemBucket` / `GetSystemBucketCredentials` / `ExpireSystemBucketPrefix`。
- 資格情報を返すもの: `MintGitHubInstallationToken`（private リポジトリのinstallation tokenを返す。人間のアカウントが取得できる経路を作らない）。
- 状態を変えるもの: `GrantProjectAdminRole`、`ReserveQuota`、PubSubの`SuspendAccount` / `ResumeAccount`。今回は読み取りのみに限る。

## Alternatives Considered

### Alternative 1: 信頼済みのみのRPCをすべてOperatorにも開く
- **Pros**: ガードが一様になり、Operatorが包含関係の上位になる
- **Cons**: 身元を入力にするRPCは、Operatorに開いても意味が成立しない（グループもservice nameもない）。資格情報を返すRPCを開くと、Operatorの侵害時の影響が増える
- **Why not**: 開ける範囲を、成立するものだけに絞る方が安全で単純

### Alternative 2: 現状維持
- **Pros**: 変更なし
- **Cons**: 人間が同じ読み取りをするために、別経路が要る
- **Why not**: 読み取り専用でリスクが小さく、運用の手間を減らせる

## Consequences

### Positive
- 人間のOperatorが、サービス間用の読み取りRPCを直接呼んで、状態を確認できる。
- 「Operatorは信頼済みの読み取りを包含する」という原則に、例外（身元・資格情報・書き込み）が明示される。

### Negative
- `GetProjectState`は、不明な`project_id`を`deleted=false`で返し、存在の探索に使えない設計だった（ADR-0074）。Operatorは他のRPC（`ListProjectDeletions`など）で既にプロジェクトの存在を知り得るため、新たな情報は増えないが、Operatorの侵害時にこの参照も使える。
- `ListClusters`は、APIサーバーURLとOIDC issuerを返す（資格情報は含まない）。Operatorにも見える。

## References
- 実装: `services/project/platform_server*.go`、`services/application/platform_server.go`、`services/pubsub/platform_server.go`
- テスト: `services/project/platform_server_automation_test.go`ほか、各サービスの`platform_server_test.go`
