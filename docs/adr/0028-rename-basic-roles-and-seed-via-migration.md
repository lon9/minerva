# ADR-0028: 基本ロールをowner/editor/viewerからadmin/writer/readerに改称し、ロール行をDBマイグレーションでseedする

**Date**: 2026-09-10
**Status**: accepted
**Deciders**: lon9, Claude

## Context

基本ロール(design doc 4)は現在`owner`/`editor`/`viewer`という名前で、`services/iam/admin.SeedIAMPermissions`(`IamPlatformAdminService.SeedIAMPermissions` RPC/`minerva-operator bootstrap`経由)が初めて実行されるまでロール行自体が`roles`テーブルに存在しない。ユーザーから、(1) 基本ロール名をGoogle Cloudの命名(admin/writer/reader)に合わせたい、(2) ロールの存在をIAMサービス起動時に自動的にプロビジョニングしたい、という2つの要望が出た。

(2)をそのまま「サービス起動時にRegisterPermission/RegisterBasicRoleを自動実行する」形で実装すると、[ADR-0022](0022-iam-platform-admin-network-boundary.md)→[ADR-0024](0024-extend-operator-guard-to-catalog-bootstrap-rpcs.md)→[ADR-0027](0027-separate-operator-cli-sdk-and-retire-bootstrap-cli-flags.md)が積み重ねてきた「初期化はOperator Console/Operator CLI経由の明示的RPCに一本化し、プロセス起動時の隠れた初期化パスを排除する」という方針と正面から矛盾する。また、design doc 9が明示的に選んだ「予約なし連番bit_index」方式は、複数レプリカが同時に起動して`RegisterPermission`を呼ぶと採番順が環境ごとに非決定的になるリスクを避けるため、意図的に「サービス起動時の自動登録は採用しない」としている。

一方で、基本ロールの**行自体の存在**(名前+空の権限セット)は、他サービスの`permission_key`が何一つ登録されていなくても定義できる。「ロールの存在」と「ロールへの権限付与」は分離可能な決定であり、後者だけがbit_index採番の非決定性問題を抱えている。

## Decision

1. 基本ロール名を`owner`→`admin`、`editor`→`writer`、`viewer`→`reader`に改称する(`admin.BasicRoleNames`)。過去のADR本文(0008/0017/0020/0025等)は当時の決定の記録として変更しない。
2. ロール**行の存在**は、DBスキーママイグレーション(`db/migrations/000015_rename_and_seed_basic_roles.up.sql`)で保証する。既存の`owner`/`editor`/`viewer`という名前のbasic roleがあればUPDATEでリネームし(role_idは不変、既存のRoleBindingは壊れない)、存在しなければ空の権限セットで3行をINSERTする。これはマイグレーション実行時(デプロイパイプラインの一部、通常はサービス起動前)に1回だけ走る、決定的な操作であり、ADR-0022/0024/0027が排除した「プロセス起動時の暗黙初期化」ではない。
3. ロールへの**権限付与**(`RegisterPermission`/`RegisterBasicRole`経由の`permission_key`グラント)は、引き続きOperator Console/Operator CLI経由の明示的RPC(`SeedIAMPermissions`)で行う。ここは変更しない。

## Alternatives Considered

### Alternative 1: IAMプロセス起動時に`SeedIAMPermissions`相当をフルで自動実行する
- **Pros**: ユーザーの要望("起動時に自動プロビジョニング")を字面通り満たせる
- **Cons**: ADR-0022/0024/0027が意図的に排除した「起動時の隠れた初期化」を復活させる。加えてIAMは他サービス(Project Service等)の`permission_key`一覧をコンパイル時に知らないため、フル自動化にはIAMバイナリへの他サービスパッケージimportが必要になり、サービス境界を壊す
- **Why not**: 直近のADRチェーンとの矛盾が大きく、サービス境界の原則(AGENTS.md)にも反する

### Alternative 2: ロール名は改称せず、権限付与ロジックだけ改善する
- **Pros**: 変更範囲が小さい
- **Why not**: ユーザーが明示的にGoogle Cloud命名(admin/writer/reader)への統一を指示しており、要望を満たさない

## Consequences

### Positive
- ロール行がマイグレーション適用時点で必ず存在し、Operatorがseedジョブを実行し忘れた状態でも`RoleBinding`作成や`ListRoles`のロール選択肢表示が「ロールが見つからない」で失敗しない
- 「ロールの存在」(決定的・マイグレーション)と「ロールへの権限付与」(Operator明示操作)を分離したことで、ADR-0022/0024/0027の方針と矛盾しない
- ロール名がGoogle Cloudの基本ロール命名(admin/writer/reader)と一致し、将来の利用者にとって直感的になる

### Negative
- 「ロールの存在」と「権限付与」が2つの別々のタイミング(マイグレーション時/Operator操作時)で行われるようになり、デプロイ手順を理解する上で1箇所把握すべき事項が増える
- 既存デプロイ済み環境で`owner`/`editor`/`viewer`という名前が既に使われている場合、このマイグレーションのUPDATE文がリネームを行う必要があり、マイグレーション自体がデータ移行を兼ねる(通常のスキーマ変更より responsibility が広い)

### Risks
- マイグレーションのUPDATE文は`type='basic'`かつ名前が`owner`/`editor`/`viewer`の行のみを対象にしており、`type='custom'`のプロジェクト固有ロールが偶然同じ名前を持っていても対象にならない(WHERE句のtype条件で保護されている)

## Related

このADRは[ADR-0008](0008-custom-bitmask-rbac-over-opa.md)の基本ロール命名(design doc 4)、[ADR-0020](0020-project-service-owner-bootstrap-bypass.md)・[ADR-0025](0025-trusted-system-service-role-binding-registry.md)が言及する「Owner」を「Admin」に読み替える前提を作る。[ADR-0022](0022-iam-platform-admin-network-boundary.md)/[ADR-0024](0024-extend-operator-guard-to-catalog-bootstrap-rpcs.md)/[ADR-0027](0027-separate-operator-cli-sdk-and-retire-bootstrap-cli-flags.md)が確立した「初期化はOperator経由の明示的RPCに一本化する」方針とは矛盾しない形で「ロールの存在」のみをマイグレーションに委譲する。
