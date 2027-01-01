# ADR-0052: 基本ロールをadmin/writer/readerからscout/tactician/strategosに改称する

**Date**: 2026-09-22
**Status**: accepted
**Deciders**: lon9, Claude

## Context

基本ロール(design doc 4)は[ADR-0028](0028-rename-basic-roles-and-seed-via-migration.md)でowner/editor/viewerからGoogle Cloudの基本ロール命名(admin/writer/reader)に合わせて改称された。ユーザーから、GCPと同じ命名では独自性が出ないため、minervaとして異なる名前にしたいという要望が出た。

要件は2つ: (1) 3つの基本ロールがreader⊆writer⊆adminという累積包含関係([ADR-0029](0029-permission-tier-and-pull-based-catalog-registration.md)の`pkg/rbac.Tier`: `PermissionSetForTier`が指定tier以下の全エントリを含む設計)を持つこと踏まえた命名にしたい、(2) 単なる連番(Tier1/2/3)ではなく何らかのテーマ性を持たせたい。検討の結果、Minerva神話自体には内部の位階構造がない(単独の女神で、カピトリーノの三神も上下関係ではない)ため、Minervaが知的な戦略の女神である(Marsの暴力的な戦争ではなく)という側面から軍事戦略の階級(Scout→Tactician→Strategos)を採用することにした。Scout(偵察するだけ)→Tactician(実行する)→Strategos(全体戦略を指揮する)という段階性が、reader→writer→adminの権限範囲の拡大と自然に対応する。

## Decision

1. 基本ロール名を`admin`→`strategos`、`writer`→`tactician`、`reader`→`scout`に改称する(`services/iam/admin.BasicRoleNames`)。ADR-0028自身は当時の決定の記録として変更しない。
2. ロール行のリネームはDBマイグレーション(`db/migrations/000018_rename_basic_roles_to_scout_tactician_strategos.up.sql`)で行う。既存の`admin`/`writer`/`reader`という名前のbasic roleをUPDATEでリネームし(role_idは不変、既存のRoleBindingは壊れない)、ADR-0028のマイグレーションと同じパターンを踏襲する。
3. `pkg/rbac.Tier`(`reader`/`writer`/`admin`という内部の権限分類・`permissions.tier`カラム値)は改称しない。Tierは「どのレベルの権限か」という内部分類であり、基本ロールの表示名とは意図的に分離された別の文字列空間(design doc 9、`pkg/rbac/tier.go`のコメント参照)である。`basicRoleTiers`マップは新しいロール名からTierへの対応(`strategos`→`TierAdmin`等)に更新するのみで、Tier自体の名前は変えない。
4. RPC/proto上の識別子(`GrantProjectAdminRoleRequest`、`SeedIAMPermissionsResponse.admin_role`フィールド等)やGoの識別子(`GrantAdminRoleBinding`、`ErrAdminRoleNotSeeded`、`IAMOwnerGranter`等)は改称しない。これらの「admin」は「管理者権限相当」を指す一般的な英語表現として使われており、基本ロールの表示名(roles.nameの値)とは別の関心事である。

## Alternatives Considered

### Alternative 1: Tier1/Tier2/Tier3という連番命名
- **Pros**: 最も汎用的でリスクが低く、包含関係の順序も一目でわかる
- **Cons**: minerva独自のテーマ性がなく、GCPからの脱却という当初の目的を弱く満たすのみ
- **Why not**: ユーザーが明示的にMinerva神話由来のテーマ性を求めたため不採用

### Alternative 2: RPC/proto/Goの識別子(admin_role, GrantAdminRoleBinding等)も含めて全面改称する
- **Pros**: コードベース全体で用語が一貫する
- **Cons**: protoのフィールド名変更は生成コード(`proto/paas/iam/v1/*.pb.go`)・CLI・SDK・Web Console等の広範な参照箇所に影響し、buf未インストールの環境ではリジェネレートできない([AGENTS.md](../../AGENTS.md)参照)。またRPCフィールド名の変更はAPI互換性に影響し、今回のユーザー要望(ロール名を変えたい)の範囲を大きく超える
- **Why not**: ブラスト半径がユーザーの要望に対して不釣り合いに大きく、ADR-0028自身もロール行の存在と権限付与を分離したのと同じ精神で、「ロールの表示名」と「それを指す汎用的な英語識別子」を分離してスコープを絞るべきと判断した

## Consequences

### Positive
- 基本ロール名がGCPの命名から完全に離れ、minerva独自のテーマ(戦略階級)を持つ
- reader⊆writer⊆adminという既存の累積包含関係(ADR-0029)がScout⊆Tactician⊆Strategosという意味的にも自然な段階と一致する
- ADR-0028と同じUPDATEベースのマイグレーションパターンを踏襲するため、role_idが不変でRoleBindingが壊れない

### Negative
- コードベース中の識別子(`admin_role`フィールド、`GrantAdminRoleBinding`等)は「strategos」を指しているにもかかわらず英語の"admin"という語を使い続けるため、表示名と識別子の対応関係を初見の開発者が読み解く必要がある(本ADRとコード中のコメントがその対応を明記する)
- 既存デプロイ済み環境で`admin`/`writer`/`reader`という名前が既に使われている場合、このマイグレーションのUPDATE文がリネームを行う必要がある

### Risks
- マイグレーションのUPDATE文は`type='basic'`かつ名前が`admin`/`writer`/`reader`の行のみを対象にしており、`type='custom'`のプロジェクト固有ロールが偶然同じ名前を持っていても対象にならない(WHERE句のtype条件で保護されている) - ADR-0028と同じリスクと同じ保護

## Related

このADRは[ADR-0028](0028-rename-basic-roles-and-seed-via-migration.md)の基本ロール名(admin/writer/reader)をさらに改称するもので、[ADR-0029](0029-permission-tier-and-pull-based-catalog-registration.md)の累積包含関係(Tier)自体は変更しない。
