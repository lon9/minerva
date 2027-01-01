# ADR-0029: パーミッションにtierを導入して基本ロールの権限集合を導出し、他サービスのカタログはIAMが能動的に取得する

**Date**: 2026-09-10
**Status**: accepted
**Amended by**: [ADR-0049](0049-platform-status-via-access-token-claims.md)（ガードの**実装方式**をIAMへの問い合わせからaccess tokenのclaimに変更。本ADRの決定そのものは変わらない）。決定4の`IamAuthzService.IsTrustedSystemService`/`IsOperator`のRPC、Node Agentのハンドラ、`PrincipalFlagCache`は、ADR-0049のステップ2で削除された
**Deciders**: lon9, Claude

## Context

`services/iam/admin.SeedIAMPermissions`は、`additionalReadPermissionKeys`/`additionalWritePermissionKeys`という2つの`[]string`引数で他サービス(Project Service)の`permission_key`を受け取り、`RegisterBasicRole(name, 明示的なpermission_keys一覧)`で基本ロールの権限集合を**上書き**していた。この設計には2つの問題がある。

1. `cmd/iam-admin/main.go`が`project.ReadPermissionKeys`/`WritePermissionKeys`を得るために`services/project`パッケージを直接importしている。サービスが増えるたびにIAM Adminのバイナリ自体を変更する必要があり、サービス境界(AGENTS.md)に反する。
2. `RegisterBasicRole`は呼ばれるたびに権限セット全体を上書きするため、複数サービスが独立に(異なるタイミング・異なる順序で)登録すると、後から呼んだサービスが先に登録されていた別サービスの権限を silently 消してしまう。

## Decision

1. **パーミッションに`tier`(reader/writer/admin)を持たせる**(`permissions.tier`列、`RegisterPermission`の新引数)。基本ロールの権限集合は、`RegisterPermission`が呼ばれるたびにカタログ全体からtier別に**再計算**される(`recomputeBasicRolePermissions`: reader→tier=reader、writer→tier∈{reader,writer}、admin→全tier)。これにより呼び出し順・呼び出し元サービス数に依存せず収束する。`RegisterBasicRole`(明示的上書き)は廃止する。
2. **`ServiceOperatorService`という標準gRPC契約**(新規proto`paas.serviceoperator.v1`)を導入する。各サービスは自分の`PermissionSpecs`/`PredefinedRoleSpecs`(services/<svc>/permissions.go)を`DescribeCatalog()`で返すだけの薄い実装を持つ。IAMは新規RPC`InitializeServiceCatalog(service_name)`(Operator専用)で、`trusted_system_services`から解決した`operator_endpoint`へこのRPCを呼び、結果をそのまま`RegisterPermission`/`RegisterPredefinedRole`へ登録する。`cmd/iam-admin`は他サービスのGoパッケージを一切importしなくなる。
3. **`trusted_system_services`(ADR-0025)を「サービス名→到達先」レジストリとして拡張する**(`service_name`・`operator_endpoint`列追加、新規テーブルは作らない)。`GetTrustedSystemServiceByName` RPCで他サービス(Project ServiceのEnableService、後述ADR-0030)からも参照できる。
4. **`IsTrustedSystemService`/`IsOperator`を`IamAuthzService`に追加する**(`IamPlatformAdminService`ではなく)。`ServiceOperatorService`実装を守るための標準ガード`pkg/opguard`がこれを使う。既存のNode Agent(design doc 6章)がそのままL1キャッシュ(既存の`(project_id, principal_type, principal_id, permission_key)→bool`キャッシュにサービス単位のセンチネルキーで相乗り)を提供し、L2(Redis、新規`PrincipalFlagCache`)はRegister/Revoke/Grant/Revoke時に明示的invalidateする。L1は既存方針通りTTLのみ(push型無効化はしない)。

## Alternatives Considered

### Alternative 1: IAMプロセス起動時に全サービスの権限を自動登録する
- **Cons**: ADR-0022/0024/0027が排除した「起動時の隠れた初期化」を復活させ、かつIAMバイナリへの他サービスimportが必要になる
- **Why not**: ユーザーとの合意により却下(ADR-0028参照)

### Alternative 2: `IsTrustedSystemService`/`IsOperator`を`IamPlatformAdminService`に置く
- **Pros**: 既存の`requireOperator`/`requireTrustedSystemService`実装に近い場所に置ける
- **Cons**: 呼び出し頻度がサービス増加に伴い高まる可能性があり、`IamPlatformAdminService`はキャッシュを持たない低頻度サーフェスとして設計されている
- **Why not**: ユーザー確認の上、既存のNode Agent三層キャッシュ(design doc 6章)にそのまま乗せる方が一貫性がある

## Consequences

### Positive
- 新しいサービスを追加する標準手順が「`PermissionSpecs`を宣言し`ServiceOperatorService.DescribeCatalog`を実装するだけ」に統一される
- `cmd/iam-admin`が他サービスを一切importしない
- 基本ロールの権限集合が常に決定的(呼び出し順非依存)になる

### Negative
- `ServiceOperatorService`という新しいサービス間RPC契約・ネットワーク境界(ADR-0022同様、公開Traefik routeに乗せてはならない)を各サービスが個別に運用する必要がある
- `IsTrustedSystemService`/`IsOperator`のキャッシュ層が増える分、無効化漏れのリスク面が増える(既存のRoleBinding無効化と同じ運用注意が必要)

### Risks
- `trusted_system_services.operator_endpoint`が誤ってpublicなTraefik entrypointを指すよう設定されると、`ServiceOperatorService`が意図せず公開されうる(ADR-0022 Risksと同種)。デプロイ設定レビューで防ぐ

## Related

ADR-0025(信頼済みSAレジストリ)を拡張する。ADR-0030(プロジェクトサービス有効化)がこのADRの`ServiceOperatorService`/`pkg/opguard`を前提とする。
