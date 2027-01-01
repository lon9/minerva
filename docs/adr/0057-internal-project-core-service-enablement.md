# ADR-0057: 内部用ProjectへのCoreServiceEnabler適用を、Operatorが起動するProjectPlatformAdminServiceで行う

**Date**: 2026-09-24
**Status**: accepted
**Deciders**: lon9, Claude

## Context

Project Serviceの`CreateProject`は、新規Project作成のたびに`CoreServiceEnabler`（現状Notification Serviceのみ、`NotifyProjectCreated`）を呼び、Notification Serviceが自分自身のTrustedSAへ`iam.security.reviewer` RoleBindingを自己付与できるようにしている（ADR-0055の自己申告的RoleBindingパターン）。

一方、内部用Project（固定ID`00000000-0000-0000-0000-000000000000`）は[ADR-0025](0025-trusted-system-service-role-binding-registry.md) Decision 1によりDBマイグレーション時にseedされ、`CreateProject`を一切経由しない。そのため`CoreServiceEnabler`が内部用Projectに対して一度も呼ばれず、notification-workerのTrustedSAは内部用Projectに対する`iam.security.reviewer` RoleBindingを持たない。現状はPROJECT-scopeの通知イベント発行元が`project.created`/`project.deleted`（いずれも`CreateProject`/`DeleteProject`成功時のみ発行）に限られるため実害は無いが、将来`CoreServiceEnabler`が増えるたび、あるいは内部用Projectを対象にしたPROJECT-scope通知が発行されるようになった場合に同じ穴が再発する構造的な問題である。

内部用ProjectはADR-0025の設計上、`CreateProject`を経由させることができない。`CreateProject`は認証済みの呼び出し元（ユーザーまたはServiceAccount）を前提とするが、そのServiceAccount自体がどこかのProjectに所属している必要があり、内部用Projectはまさにその「最初に所属先が要る」問題を解決するために固定IDでseedされている。これを`CreateProject`経由にすると、ブートストラップの循環依存を再導入することになる。

## Decision

Project Serviceに、Operator専用の新しいRPC面`ProjectPlatformAdminService.EnableCoreServicesForInternalProject`（空リクエスト・空レスポンス、ADR-0022 Decision 4と同じ最小権限の形）を追加する。このRPCは`CreateProject`が新規Projectに行うのと同じ`CoreServiceEnabler`群を、固定IDの内部用Projectに対して実行する。

1. `services/project.Service`に、`CreateProject`の該当ステップを共通ヘルパー`enableCoreServices(ctx, projectID)`へ抽出し、新しい公開メソッド`EnableCoreServicesForInternalProject(ctx)`がこれを`InternalProjectID`に対して呼ぶ。`CreateProject`とは異なり、Project行の作成・Owner付与・失敗時の補償削除は一切行わない - 内部用Projectは既に存在し、失敗時にこの経路で削除されてはならない
2. `ProjectPlatformAdminService`は`services/audit`/`services/notification`と同じ`PlatformServer`パターンに従う: `caller.RequireOperator()`（ADR-0049のis_operator claim、IAMへのライブ問い合わせ無し）でガードし、`cmd/project-admin`が既に持つ内部専用リスナー（`:8084`、`ServiceOperatorService`と同居）に相乗りさせる。新しいリスナー/ポートは追加しない
3. 冪等性はnotification-worker側で担保する: `ServiceOperatorServer.OnProjectServiceEnabled`が、`GrantNotificationFanoutRole`から`codes.AlreadyExists`を受け取った場合は成功として扱う。この経路は「RoleBindingが存在することを保証する」操作であり、既に付与済みのRoleBindingはその保証を既に満たしているため
4. Traefikルーティング（`project-platform-routers.yml`）、SDK（`sdk/go/projectplatform`、`operator.Client.ProjectPlatform`）、CLI（`minerva-operator bootstrap enable-internal-project-core-services`）を、既存の`SeedIAMPermissions`/`CreateInternalServiceAccount`と同じ形で追加する。`scripts/dev-bootstrap.sh`にも、notification-workerが起動した直後のステップとして組み込む

## Alternatives Considered

### Alternative 1: project-admin起動時に自動実行する
- **Pros**: Operatorの手動操作が不要になる
- **Cons**: notification-workerが先に起動しているとは限らず、起動が失敗し続けるか、黙って握り潰すことになる。また[ADR-0025](0025-trusted-system-service-role-binding-registry.md)のNegative Consequences「新しい内部サービスを追加するたびに、人間のOperatorがOperator Console経由で明示的に登録する手作業が残る（自己登録の仕組みは意図的に作らない）」という既存方針にも反する
- **Why not**: 起動順序への暗黙の依存を持ち込む上、このリポジトリが一貫して避けてきた「自己登録」パターンになる

### Alternative 2: 3本目の専用リスナーを新設する
- **Pros**: `ServiceOperatorService`（`RequireTrustedSystemService`ガード）と`ProjectPlatformAdminService`（`RequireOperator`ガード）の認可モデルの違いをリスナー単位で分離できる
- **Cons**: `cmd/audit-admin`は既に`AuditPlatformAdminService`と`ServiceOperatorService`を1つの内部専用リスナーに同居させており、認可はリスナーではなくRPCハンドラ自身（`caller.FromHeaders`+`RequireXxx`）が行う設計が確立している。3本目のリスナーはポート・環境変数・Traefikルーターを不要に増やすだけで、保護の実効性は変わらない
- **Why not**: 既存の`newPlatformHTTPMux`パターンと一貫性が無く、[技術選定基準:省リソース優先](0025-trusted-system-service-role-binding-registry.md)の方針にも反する不要な複雑化

### Alternative 3: IAM側（`GrantNotificationFanoutRole`）で冪等化する
- **Pros**: notification-worker側の変更が不要になる
- **Cons**: `GrantNotificationFanoutRole`のレスポンスは`RoleBinding{Id, ...}`で、AlreadyExistsの場合に既存RoleBindingのIdを返せない（Idが空だと契約違反になる）。また`settleAudit`が「成功だが対象リソース無し」という不自然な監査レコードを残すことになる
- **Why not**: レスポンス契約と監査記録の両方を歪めるより、「RoleBindingが存在することを保証する」という意味を素直に持つ`OnProjectServiceEnabled`側で吸収する方が自然

## Consequences

### Positive
- `CoreServiceEnabler`が今後何個増えても、同じ`EnableCoreServicesForInternalProject`が全て拾う（`Service.enableCoreServices`ヘルパーに1行足すだけ）
- 内部用ProjectのRoleBinding付与が、他の一度きりのブートストラップ操作（`SeedIAMPermissions`、`CreateInternalServiceAccount`）と全く同じ運用パターン（Operator CLI経由）に揃う
- `OnProjectServiceEnabled`の冪等化は`CreateProject`の既存呼び出し（常に新規Projectに対して呼ばれ、衝突しない）に影響しない

### Negative
- Project Serviceに初めてOperator専用のRPC面が増え、把握すべきRPCの認可経路（`RequireTrustedSystemService`と`RequireOperator`の2種類）が増える
- Operatorがこのコマンドを実行した際の監査記録は、実際のRoleBinding付与者（notification-workerのTrustedSA）とは別（Project Serviceにはこの呼び出し自体の監査記録が無い）。当面は既知のギャップとして許容する

### Risks
- 新しい`CoreServiceEnabler`を追加した際、既存のテナントProject（既に`CreateProject`を経由済み）を後から埋める手段は本ADRの範囲外。将来必要になった場合は別途検討する
