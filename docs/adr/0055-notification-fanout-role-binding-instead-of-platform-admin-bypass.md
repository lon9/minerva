# ADR-0055: Notification Serviceのfan-out用RoleBinding読み取りは、IamPlatformAdminServiceの無条件バイパスRPCではなく、project作成時に自己申告的に付与された`iam.security.reviewer`RoleBindingを使う

**Date**: 2026-09-24
**Status**: accepted
**Deciders**: lon9, Claude

## Context

Notification ServiceのPROJECT scope fan-out（[ADR-0054](0054-notification-scope-and-permission-gated-fanout.md)）は、通知対象projectの`RoleBinding`一覧とGROUPメンバーを解決する必要がある。notification-workerはplatform全体のtrusted system serviceであり、特定projectに対する`RoleBinding`を持たないため、`requirePermission`でガードされたテナント向け`IamAdminService.ListRoleBindings`/`ListGroupMembers`をそのままでは呼べない。

Notification Service Phase 4実装時（2026-09-23）は、この制約を回避するため`IamPlatformAdminService`に同名の`ListRoleBindings`/`ListGroupMembers`RPCを新設し、`requireTrustedSystemService`のみでガードした（`CheckPermission`を一切経由しない）。

2026-09-24、ユーザーからこの設計に対して指摘があった: 「テナント内のリソースについてオペレータ（に類する信頼済みシステムサービス）がアクセスできてしまうと、テナントとオペレータを分けている意味がなくなるのではないか」。実際、この設計は「登録済みのtrusted system serviceなら、通知の対象になったことすらないprojectのRoleBinding/Groupメンバーシップも含め、任意のprojectを無条件に読める」という、スコープの広すぎるバイパスだった。

一方、本リポジトリには[ADR-0030](0030-project-service-enablement.md)（プロジェクト単位のサービス有効化と、有効化時の自己申告的RoleBinding付与）と[ADR-0031](0031-grant-project-admin-role-rpc.md)（`GrantProjectAdminRole`：ロールをサーバー側で名前解決してから付与する専用RPCパターン）がすでに存在しており、「trusted system serviceが自分自身の最小権限RoleBindingを、対象projectごとに自己申告的に取得する」という、より原則に忠実な代替手段が用意されていた。ただしADR-0030はこれまで実際の実装例がなく（同ADRのConsequences参照）、かつ「projectごとにopt-inで有効化されるサービス」を前提にしていた一方、Notification ServiceのPROJECT scope fan-outは「どのprojectでも自動的に有効」という異なる前提を持つため、そのままでは適用できなかった。

## Decision

1. `IamPlatformAdminService.ListRoleBindings`/`ListGroupMembers`（Phase 4で新設したバイパスRPC）を完全に削除する。
2. 代わりに`IamPlatformAdminService.GrantNotificationFanoutRole(project_id)`を新設する。`GrantProjectAdminRole`（ADR-0031）と同型だが、付与対象のprincipalはリクエストフィールドではなく`requireTrustedSystemService`で解決した呼び出し元自身に固定する（真の自己申告）。ロールは新規に定義せず、既存の事前定義ロール`iam.security.reviewer`（`iam.rolebinding.read`/`iam.group.read`等のview-only束、`permissions.go`のPredefinedRoleSpecsに既存）をそのまま流用する。
3. `services/notification.ServiceOperatorServer`を新設し、`ServiceOperatorService.OnProjectServiceEnabled`（ADR-0030）を実装する。ハンドラ内で`GrantNotificationFanoutRole`を呼び、notification-worker自身のRoleBindingを取得する。
4. Notification ServiceはADR-0030の`ServiceEnablementService.EnableService`（opt-in、`project_service_enablements`テーブル経由）は使わない。「プロジェクト作成時に自動的に有効化され、無効化できない制御プレーンサービス」という位置づけ（ユーザー確認済み）に合わせ、`services/project.Service.CreateProject`が（Owner付与の直後に）`CoreServiceEnabler`という新インターフェース経由で直接`OnProjectServiceEnabled`を呼ぶ。付与に失敗した場合はOwner付与失敗時と同じく、作成済みのProject行を補償削除する（fail-closed）。
5. notification-workerのfan-out実装は、`ListRoleBindings`/`ListGroupMembers`をテナント向け`IamAdminService`（Traefikの公開gatewayエントリポイント、新設`NOTIFICATION_WORKER_IAM_ADMIN_ADDR`）に対して呼ぶよう変更する。`ListOperators`（OPERATOR scope、`platform_operators`はuser_idのみをキーにするため元々テナント向けRPCが存在しない）だけは`IamPlatformAdminService`に残す。

## Alternatives Considered

### Alternative 1: バイパスRPCは残しつつ、project_idごとのスコープチェックを追加する
- **Pros**: notification-worker側の変更が最小で済む（テナント向けIamAdminServiceを新たに呼ぶ配線が不要）
- **Cons**: 「どのprojectに対しても無条件」という性質を根本的には解消できない。project_idのスコープチェックを追加するには結局「このprojectについてはこのSAに権限がある」という状態をどこかに持つ必要があり、実質的にRoleBindingを再実装することになる
- **Why not**: 場当たり的な緩和であり、既存のRoleBinding機構をそのまま使うDecision案より複雑で一貫性がない

### Alternative 2: ADR-0030の既存`ServiceEnablementService.EnableService`（opt-in RPC）をそのまま使い、テナントに明示的な有効化を求める
- **Pros**: 既存の`project_service_enablements`テーブル・RPC・Operator Console導線をそのまま流用でき、新規インターフェース（`CoreServiceEnabler`）が不要
- **Cons**: Notification ServiceのPROJECT scope fan-out（ADR-0054）は「どのprojectでも自動的に有効」という設計であり、有効化していないprojectでは通知が届かないという、ユーザーが意図しない体験になる。無効化不可というユーザー要件（Google Cloud的な「APIの無効化」とは異なる性質）とも整合しない
- **Why not**: ユーザーが「プロジェクト作成時に自動的に有効化・無効化不可の制御プレーンサービス」と明示的に位置づけたため、opt-inの体験は不適合

### Alternative 3: notification-worker自身がGetTrustedSystemServiceByNameで自分のendpointを解決し、Project Serviceに能動的にポーリングして新規projectを検出する
- **Pros**: Project Service側の変更が不要
- **Cons**: ポーリング間隔だけ新規project向けの通知が遅延する。ADR-0030がすでに確立している「作成側が能動的に通知する」プッシュ型パターンから逸脱する
- **Why not**: 既存のADR-0030機構を再利用する方が単純で、他サービスとの一貫性も保てる

## Consequences

### Positive
- notification-workerが読めるRoleBinding/Groupメンバーシップは、実際に通知対象になったprojectだけに限定される（最小権限の原則に忠実）。テナントの境界を無条件にバイパスする専用RPCが存在しなくなった
- `iam.security.reviewer`という既存の事前定義ロールをそのまま再利用でき、新規ロール定義・権限追加が不要だった
- ADR-0030の自己申告RoleBindingパターンの、初めての実際の実装例になった（同ADR策定時点では実装例がなく、fakeを使った単体テストのみだった）。今後同種の要件が出た際の参照実装になる

### Negative
- `services/project.Service.CreateProject`が、IAMだけでなくNotification Serviceの可用性にも依存するようになった（`CoreServiceEnabler`の呼び出し失敗はproject作成自体を失敗させ、補償削除する）。ローカル開発環境では、notification-workerの`ServiceOperatorService`リスナーとIAM認証情報が揃うまでproject作成ができない
- notification-workerに新規の内部専用リスナー（`ServiceOperatorService`、既定`:8092`）とTraefikルーティング設定が増えた

### Risks
- `services/project.CoreServiceEnabler`は現状Notification Service専用の単一実装だが、将来同種の「mandatory・非opt-inな制御プレーンサービス」が増えた場合、`ServiceEnablementService`との使い分け基準（opt-in vs mandatory）をドキュメント化しておかないと混乱を招く可能性がある

## Related

- [ADR-0025](0025-trusted-system-service-role-binding-registry.md): 信頼済みSAレジストリ、`CreateTrustedRoleBinding`の元設計
- [ADR-0029](0029-permission-tier-and-pull-based-catalog-registration.md): `ServiceOperatorService`標準契約、permission tier
- [ADR-0030](0030-project-service-enablement.md): 本ADRが再利用する自己申告的RoleBinding付与パターンの元ADR
- [ADR-0031](0031-grant-project-admin-role-rpc.md): `GrantNotificationFanoutRole`が踏襲する「サーバー側でロール名を解決する専用RPC」パターンの元ADR
- [ADR-0054](0054-notification-scope-and-permission-gated-fanout.md): 本ADRが認可経路を差し替えるPROJECT scope fan-outの設計
