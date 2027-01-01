# ADR-0031: Project Service向けに、admin基本ロールをサーバー側で解決して付与する専用RPC `GrantProjectAdminRole` を追加する

**Date**: 2026-09-10
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0025](0025-trusted-system-service-role-binding-registry.md)の`CreateTrustedRoleBinding(project_id, principal, role_id)`は、信頼済みシステムサービス自身が任意の`role_id`を任意のpricipalへ紐づけられる汎用RPCである。Project Serviceは`CreateProject`の作成者Owner(ADR-0028でadminに改称)付与にこれを使っているが、`role_id`を呼び出し元が指定する必要があるため、`cmd/project-admin`は"admin"基本ロールのidをデプロイ時に別途知っておく必要があり、`PROJECT_ADMIN_ADMIN_ROLE_ID`という環境変数として手動設定していた(`make seed`/`minerva-operator bootstrap seed-iam-permissions`が出力するidを手でコピーする運用)。

[ADR-0028](0028-rename-basic-roles-and-seed-via-migration.md)により、"admin"という名前の基本ロール行はDBマイグレーション(`db/migrations/000015_rename_and_seed_basic_roles.up.sql`)時点で必ず存在し、かつ`roles`テーブルは`type IN ('basic', 'predefined')`の範囲で`name`がユニークなので、「basic かつ name="admin"」は常に一意に解決できる。IAM内部には既にこの解決ロジック(`services/iam/admin/permissions.go`の`SeedIAMPermissions`が呼ぶ`catalogService.GetRoleByName(ctx, "admin")`)が存在するが、これは`SeedIAMPermissions`専用で、`IamPlatformAdminService`越しに他サービスへ公開されていない。

「名前で検索してからIDを使って`CreateTrustedRoleBinding`を呼ぶ」という2RPC構成にIAM側へ解決RPCを追加する案も検討したが、Project Admin起動シーケンスが常に2往復になり、また`PROJECT_ADMIN_ADMIN_ROLE_ID`という環境変数自体は依然不要にならない(起動時に解決して保持する先がやはり必要)。Project Serviceの実際のユースケースは「プロジェクト作成者にadmin roleを付与する」の1点のみであり、`role_id`という汎用パラメータを経由する必要が元々ない。

## Decision

1. `IamPlatformAdminService`に、専用RPC`GrantProjectAdminRole(project_id, principal) returns (RoleBinding)`を追加する。ガードは`CreateTrustedRoleBinding`と同じ`requireTrustedSystemService`(ADR-0025 Decision 3)。`role_id`フィールドは持たず、ハンドラが内部で`catalog.GetRoleByName(ctx, "admin")`を呼んでroleを解決し、`roleBindings.Create`で紐づけを作成する(1RPCで完結、呼び出し元は"admin" roleのidを一切知らない)
2. `CreateTrustedRoleBinding`はそのまま残す。他の信頼済みシステムサービス(Audit Log Serviceなど、ADR-0025が想定する将来の利用者)が任意のroleを付与するための汎用プリミティブとしての役割は変えない
3. `services/project.IAMOwnerGranter`は`CreateTrustedRoleBinding`ではなく`GrantProjectAdminRole`を呼ぶように変更し、コンストラクタから`ownerRoleID`/`AdminRoleID`引数を削除する
4. `cmd/project-admin`から`PROJECT_ADMIN_ADMIN_ROLE_ID`環境変数を削除する。`minerva-operator bootstrap seed-iam-permissions`は引き続き`admin_role_id`を表示する(運用上の可視性のため)が、「これをPROJECT_ADMIN_ADMIN_ROLE_IDに設定せよ」という案内は削除する

## Alternatives Considered

### Alternative 1: `IamPlatformAdminService`に`GetRoleByName(name)`を追加し、Project Adminが起動時にそれを呼んで解決したidを保持する
- **Pros**: `CreateTrustedRoleBinding`という既存の汎用RPCをそのまま使い続けられる
- **Cons**: Project Admin起動時に「名前解決→保持」のための追加のgRPC呼び出しと状態を持つ必要がある。`CreateProject`1回あたりの呼び出し数は変わらないが、起動シーケンスが複雑になる。また`GetRoleByName`という汎用ルックアップRPCをIamPlatformAdminServiceに生やすと、basic role以外(custom role等)も引けてしまう余地ができ、「信頼済みシステムサービスに何を見せるか」のスコープが本来の用途(admin role付与)より広がる
- **Why not**: Project Serviceの実際のユースケースが「プロジェクト作成者にadmin roleを付与する」の1点のみである以上、解決と紐づけを分離するメリットがない

### Alternative 2: Project Admin起動時に一度だけ`CreateTrustedRoleBinding`用のrole_idを解決するため、DBから直接"admin"ロール行を読む
- **Pros**: IAM側のRPC追加が不要
- **Cons**: Project ServiceはIAMのPostgresスキーマに直接依存してはならない(サービス境界の原則、[control-plane-architecture.md](../architecture/control-plane-architecture.md))。IAMの内部テーブル構造を他サービスが直接読むと、将来IAM側でスキーマを変更した際にProject Serviceが追従を必要とする密結合が生まれる
- **Why not**: サービス境界を越える密結合であり、既存のgRPC境界方針に反する

## Consequences

### Positive
- `PROJECT_ADMIN_ADMIN_ROLE_ID`という、デプロイごとに手でコピーする環境変数が1つ減る(`cmd/project-admin/config.go`のfail-fast必須環境変数からも外れる)
- Project Serviceの作成者admin付与が1RPC呼び出しで完結し、「検索してから紐づけ」という2往復構成を避けられる
- "admin"という基本ロール名の解決ロジックがIAM内部(`SeedIAMPermissions`と`GrantProjectAdminRole`の2箇所)に閉じ、他サービスに漏れない

### Negative
- `IamPlatformAdminService`に、Project Service専用のRPCが1つ増える(`CreateTrustedRoleBinding`という汎用RPCと役割が一部重なって見える)。将来Audit Log Serviceなど別サービスが「固定のロール名をサーバー側解決で付与したい」ユースケースを持った場合、同じ形のRPCをまた個別に追加するか、何らかの汎用化を検討する必要がある

### Risks
- なし(既存の`requireTrustedSystemService`ガード・`roleBindings.Create`をそのまま再利用するため、新規の認可ロジックは追加しない)

**2026-09-14追記(修正済み)**: 上記「リスクなし」は誤りだった。`catalog.GetRoleByName("admin")`は[ADR-0028](0028-rename-basic-roles-and-seed-via-migration.md)によりマイグレーション適用時点で常に成功するが、`SeedIAMPermissions`が一度も実行されていない環境ではその"admin"ロールの`permission_bitmask`はカラムのデフォルト値(空)のままである。この状態で`GrantProjectAdminRole`を呼ぶと、RoleBindingの作成自体はエラーなく成功し、`CreateProject`(Project Serviceは認証済みユーザーなら誰でも呼べる、design doc 1章)も見かけ上成功するが、実際にはそのProjectのOwnerは`project.*`権限を一つも持たない(`CheckPermission`のfail-closed設計により、カタログ未登録のpermission_keyは常に拒否される)。結果、「IAMパーミッションを初期化する前にProjectを作成すると、Admin権限を持たないProjectが作成できてしまう」という状態が生じていた。`GrantProjectAdminRole`ハンドラに、解決した`admin`ロールの`Permissions.IsEmpty()`が真なら`ErrAdminRoleNotSeeded`(`CodeFailedPrecondition`)を返すガードを追加し、Project Service側の既存の補償削除ロジック(design doc 3章)によって`CreateProject`自体を失敗させるよう修正した

## Related

このADRは[ADR-0025](0025-trusted-system-service-role-binding-registry.md)の`CreateTrustedRoleBinding`を置き換えず、その専用サブセットを追加するものである。
