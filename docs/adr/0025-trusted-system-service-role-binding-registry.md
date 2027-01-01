# ADR-0025: 内部システムServiceAccount向けRoleBinding付与は、Operator管理の信頼済みSAレジストリ + IamPlatformAdminService専用RPCに置き換える

**Date**: 2026-09-09
**Status**: accepted
**Amended by**: [ADR-0049](0049-platform-status-via-access-token-claims.md)（ガードの**実装方式**をIAMへの問い合わせからaccess tokenのclaimに変更。本ADRの決定そのものは変わらない）<br>[ADR-0051](0051-audit-archive-uses-storage-write-role-not-dedicated-permission.md)（Audit Log Serviceに付与する権限を、専用の`audit.archive.write`からストレージサービスの書き込み専用ロールに変更。Decision 4・6の該当部分のみ。レジストリと`CreateTrustedRoleBinding`の決定は変わらない）
**Deciders**: lon9, Claude

## Context

将来実装する監査ログサービス（Audit Log Service）は、テナントごとのプロジェクトが持つオブジェクトストレージへ監査ログをアーカイブする。この書き込みには、Audit Log Service自身のServiceAccountが対象`project_id`に対する権限（`audit.archive.write`相当。[ADR-0051](0051-audit-archive-uses-storage-write-role-not-dedicated-permission.md)により、ストレージサービスの書き込み専用ロールに変更）を持っている必要があり、その権限は自分自身が能動的に取得しに行く（RoleBindingを自分に付与する）形になる。

[ADR-0020](0020-project-service-owner-bootstrap-bypass.md)は、Project Serviceが新規project作成時に作成者へOwnerを付与するための限定的バイパス（`IamAdminService.CreateRoleBinding`に対し、信頼済みServiceAccountの`hydra_client_id`照合 **かつ** 対象`project_id`のRoleBindingが0件の場合のみ許可）を導入した。この特例は意図的に「その`project_id`への最初の1件だけ」に絞られており（22行目）、Audit Log Serviceのような「既にOwnerが存在する既存projectに対しても、継続的に自分自身へRoleBindingを付与し続けたい」というユースケースには構造的に適用できない。

この特例を単純に拡張する案（0件条件を外す、複数SAに対応させる）は、[ADR-0022](0022-iam-platform-admin-network-boundary.md)がAlternative 1として既に検討・却下した「信頼済みServiceAccountの許可リスト（ADR-0020型バイパスの一般化）」そのものである。ADR-0022の却下理由（対象RPCが増えるほどアプリ層の許可リストと識別ロジックが積み上がる、保護がプロセス内の文字列比較に留まり実際のネットワーク境界ではない）は、内部システムServiceAccountが今後（Audit Log Service以降も）増えていくことが見込まれる本件にもそのまま当てはまる。ADR-0022/[ADR-0023](0023-operator-only-rpcs-on-platform-admin-service.md)は、この種の運用専用操作を公開`IamAdminService`（Tenant向け、CheckPermission保護）から切り離し、ネットワーク境界+`IsOperator`（`platform_operators`の単純な存在確認、design doc 10.3章）で保護する`IamPlatformAdminService`に集約する、という一貫した方針を既に確立している。

## Decision

1. **内部用Project**を、固定ID（`00000000-0000-0000-0000-000000000000`）でDBマイグレーション時にseedする。`projects`テーブルへのスキーマ変更（`is_system`列等）は行わず、通常のProject行として扱う（一覧に出ても実害はない前提のYAGNI判断）。Project Service・Audit Log Serviceなど内部システムのServiceAccountは、この内部用Projectの所有物として作成する。`service_accounts.project_id NOT NULL`はそのまま維持する
2. **`trusted_system_services(service_account_id UUID PK REFERENCES service_accounts(id), granted_by UUID REFERENCES users(id), granted_at TIMESTAMPTZ)`テーブル**を追加する。ここに登録されたServiceAccountを「信頼済みシステムサービス」と呼ぶ
3. `IamPlatformAdminService`に以下のRPCを追加する。いずれも`CheckPermission`を経由しない
   - `RegisterTrustedSystemService(service_account_id)` / `RevokeTrustedSystemService(service_account_id)` / `ListTrustedSystemServices()`: レジストリの管理RPC。[ADR-0023](0023-operator-only-rpcs-on-platform-admin-service.md)の`GrantOperator`/`RevokeOperator`/`ListOperators`と同じ形で、`IsOperator(caller)`（呼び出し元が人間のPlatform Operatorであること）をガードとする。人間のOperatorが、内部サービスを新規追加する（稀な）タイミングごとにOperator Console経由で明示的に登録する
   - `CreateTrustedRoleBinding(project_id, principal, role_id)`: 実際にRoleBindingを作成するRPC。`IsTrustedSystemService(caller)`（呼び出し元principalが`trusted_system_services`に登録済みのServiceAccountであること）をガードとし、対象`project_id`のCheckPermissionや既存RoleBinding件数は一切問わない。Project Service・Audit Log Service自身がこのRPCを直接呼ぶ
4. Project Serviceは、project作成時に`CreateTrustedRoleBinding`を呼び、作成者にOwnerを付与する（ADR-0020と目的は同じ）。Audit Log Serviceは、対象projectを検知したタイミングで`CreateTrustedRoleBinding`を呼び、自分自身のServiceAccountに、アーカイブ書き込み用のロールのRoleBindingを付与する（ロールは[ADR-0051](0051-audit-archive-uses-storage-write-role-not-dedicated-permission.md)により、当初の`audit.archive.write`からストレージサービスの書き込み専用ロールに変更）。両者とも呼び出し元principalの識別は、既存のHydra Client Credentials（`service_accounts.hydra_client_id`）+ ForwardAuthのままとする（SPIREのようなmTLS/ワークロードIDへの置き換えは行わない、後述Alternative 4）
5. `IamAdminService.CreateRoleBinding`からADR-0020のバイパス分岐を削除し、通常の`CheckPermission`のみのロジックに戻す。ADR-0020はこのADRによってsupersedeされる
6. Audit Log Serviceが実際にアーカイブを書き込む際は、`CreateTrustedRoleBinding`で得たRoleBindingをもとに、自分自身のprincipalとして書き込む。認可は、[ADR-0051](0051-audit-archive-uses-storage-write-role-not-dedicated-permission.md)によりストレージサービス側が行う（当初はAudit Log Service側で`pkg/authz`経由の`CheckPermission`を呼ぶ設計だった）

## Alternatives Considered

### Alternative 1: ADR-0020のバイパスをそのまま拡張する（0件条件を外す、複数SAに対応）
- **Pros**: 新しいRPC・テーブルが不要。既存の`CreateRoleBinding`分岐を書き換えるだけで済む
- **Cons**: ADR-0022 Alternative 1と同一の問題（対象SAが増えるたびアプリ層の許可リストと識別ロジックが積み上がる、ネットワーク境界による保護ではない）を抱える。また、Tenant向け公開RPCの中に運用専用ロジックが混在し続けることになり、ADR-0022/0023が確立した分離方針にも反する
- **Why not**: ADR-0022が既に同種の案を却下した理由がそのまま当てはまる

### Alternative 2: RBACでモデル化せず、恒久的な信頼をconfigのみで表現する（RoleBinding行を作らない）
- **Pros**: レジストリ・RPCが最小限で済む
- **Cons**: 「誰がいつこのSAを信頼済みにしたか」の監査証跡（`granted_by`/`granted_at`）が残らない。またAudit Log Serviceは通常運用でも自分のprincipalとして`CheckPermission`を呼ぶ必要があるため、実在のRoleBindingがどのみち必要になり、こちらの案でも別途RoleBinding相当の状態管理が要る
- **Why not**: 監査証跡を失う割にRoleBinding管理自体は結局必要になり、メリットが薄い

### Alternative 3: `CreateTrustedRoleBinding`で付与できる`role_id`を固定の低権限ロールに制限する
- **Pros**: 0件条件を外した分の緩和策になり得る
- **Cons**: Project Serviceの実際のユースケース（作成者へのOwner付与）自体がプロジェクト内最大権限の付与であり、「付与できるロールを制限する」は意味を持たない（Owner自体が上限のため）
- **Why not**: 具体的なユースケースに対して実効性のない制限だった

### Alternative 4: SPIFFE/SPIRE等のワークロードID（mTLS）でHydra Client Credentialsを置き換える
- **Pros**: 静的な`client_secret`の漏洩という、ADR-0020のRisksが挙げていたリスクをより強く軽減できる（短命・ワークロード立証ベース）
- **Cons**: このRPC呼び出しだけに導入しても、Audit Log Serviceが通常運用（アーカイブ書き込みのたびの`CheckPermission`）で使い続ける同じ`client_secret`の漏洩リスクは変わらず残るため、効果が限定的。効果を得るにはそのSAの全呼び出し経路をmTLS化する必要があり、[control-plane-architecture.md](../architecture/control-plane-architecture.md)211/231行目で「先送り可能」とされている内部サービスメッシュ/mTLS導入の決定そのものを前倒しする、本ADRの範囲を超える大きな変更になる
- **Why not**: 部分適用では実効性が薄く、全面適用は別途独立した意思決定が必要なため、本ADRのスコープ外とし現状のHydra Client Credentialsを維持する

### Alternative 5: `service_accounts.project_id`をNULL許容にし、内部SAをどのProjectにも所属させない
- **Pros**: 「内部SAである」ことをスキーマレベルで明確に表現できる
- **Cons**: `UNIQUE(project_id, name)`の意味が崩れる（NULL同士は多くのDBで別物として扱われ名前の一意性チェックが効かなくなる）。[ADR-0017](0017-operator-authority-separated-from-tenant-rbac.md)・ADR-0020が繰り返し避けてきた「`project_id NOT NULL`前提の不変条件への広範な影響」を再び持ち込むことになる
- **Why not**: Operator Consoleでの一覧・制御は、内部用Projectへの所属＋`trusted_system_services`レジストリで既に実現できており、NULL許容化のコストに見合う追加のメリットがない

## Consequences

### Positive
- ADR-0020の「最初の1件だけ」という狭い特例を廃止し、内部システムサービスが今後何個増えても同じレジストリ+RPCで対応できる
- 信頼済み登録がDBに残り、`granted_by`/`granted_at`で「誰がいつ信頼済みにしたか」を監査できる（従来の単一env var `IAM_ADMIN_TRUSTED_PROJECT_SERVICE_CLIENT_ID`にはこれがなかった）
- 運用専用のRoleBinding付与ロジックがTenant向け公開RPC（`IamAdminService`）から完全に切り離され、ADR-0022/0023の分離方針と一貫する
- `projects`/`service_accounts`のスキーマ変更なしで実現できる

### Negative
- 「CheckPermissionを経由しないRoleBinding作成経路」が`IsOperator`（レジストリ管理）と`IsTrustedSystemService`（実際の作成）の2種類の認可経路に分かれ、コードレビュー・監査時に両方を把握しておく必要がある
- 新しい内部サービスを追加するたびに、人間のOperatorがOperator Console経由で明示的に登録する手作業が残る（自己登録の仕組みは意図的に作らない）

### Risks
- 信頼済みシステムSAの`client_secret`が漏洩した場合、攻撃者は0件条件のような制約なしに、任意の既存projectへ無制限にRoleBindingを作成できる。ADR-0020の「新規project作成直後の狭い時間窓」に比べてブラスト半径は明確に拡大している。この拡大は許容した上で、既存のシークレットローテーション運用（[iam-service-design.md](../design/iam-service-design.md)313行目）と、信頼済みSAの登録数を必要最小限に保つ運用でリスクを抑える
- 内部用Projectの固定ID（`00000000-...`）は、通常projectのULIDと異なり推測可能である。これはこのProject自体がADR-0020型の「0件バイパス」経路を通らない（本ADRでその経路自体を廃止する）前提でのみ許容できる判断であり、将来誰かが誤ってこのProjectを通常のブートストラップ的なフローに巻き込むと、推測可能性がリスクとして顕在化する

## Related

このADRは[ADR-0020](0020-project-service-owner-bootstrap-bypass.md)をsupersedeする。

## 追記（2026-09-09）

Decision 1の「一覧に出ても実害はない前提のYAGNI判断」を訂正する。`ListProjects`はテナント向けWeb Console（[project-service-design.md](../design/project-service-design.md) 5章/110行）を含む全呼び出し元に無条件で結果を返す設計であり、フィルタなしで内部用Projectを一覧に含めると、固定ID・固定名の内部Projectの存在が全テナントに露出する。これはDecision 1が想定していた「実害なし」の範囲を超えると判断し、`db/projectrepo.ProjectRepository.List`のSQLで内部用Project（固定ID）を無条件除外するよう修正した（TDD、`db/projectrepo/project_repository_test.go`の`TestProjectRepository_ListExcludesSeededInternalProject`）。DBスキーマ変更やRBACベースのフィルタ追加ではなく、この1行のみの例外的除外である。

## 追記（2026-09-22）

上記2026-09-09の追記による`List`の無条件除外を、一旦差し戻す。ブートストラップ運用（`IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL`のユーザを内部用Projectのadminにする、`services/iam/admin/internal_project_admin.go`）が実装され、人間のOperatorが内部用Projectを直接操作する必要が生じたため、まず一覧に出てくる状態に戻す。将来的には「プロジェクトの上位概念（種別/可視性）」を導入し、一般Tenantユーザからは内部用Projectが見えないようにする一方でOperatorには見えるようにする、という形で改めて解決する予定（未着手）。それまでの間は、2026-09-09の追記が懸念していた「内部用Projectの存在が全テナントに露出する」状態を許容する（TDD、`db/projectrepo/project_repository_test.go`の`TestProjectRepository_ListIncludesSeededInternalProject`が`TestProjectRepository_ListExcludesSeededInternalProject`を置き換え）。

## 追記（2026-09-25）

上記2026-09-22の追記が許容していた「内部用Projectの存在が全テナントに露出する」状態は、[ADR-0058](0058-organization-service-membership-and-mandatory-project-scope.md)（Organization Service導入、Project必須Organization所属）の実装（[organization-service-implementation-todo.md](../todo/organization-service-implementation-todo.md) Phase 5）で実質的に解消された。`ListProjects`が呼び出し元principalの所属Organizationで絞り込まれるようになり、内部用Projectの`organization_id`は予約済み固定UUID（プラットフォームOrganization）にバックフィルされたため、一般テナントはそのOrganizationのメンバーではなく`ListProjects`結果に内部用Projectが現れない（TDD、`db/projectrepo/project_repository_test.go`の`TestProjectRepository_List_ExcludesInternalProjectUnlessPlatformOrganizationRequested`）。

ただし2026-09-22の追記が求めていた「Operatorには見える」という要件は、この変更だけでは満たされない: プラットフォームOrganization自体はOrganization Service側にまだ実データとして存在せず（Phase 6の`scripts/dev-bootstrap.sh`/`minerva organizations`未着手、[organization-service-implementation-todo.md](../todo/organization-service-implementation-todo.md)の既知のギャップ）、ブートストラップOperatorもそのメンバーではないため、Operatorも`ListProjects`経由では内部用Projectを見られなくなる（IAM側の`internal_project_admin.go`によるRoleBinding付与自体は変更されておらず、`project_id`を直接指定するRPC—`GetProject`/`CheckPermission`ベースの操作—には影響しない）。これはPhase 6でプラットフォームOrganizationの実データを作成し、ブートストラップOperatorをそのメンバーとして追加することで解消する予定(未着手、新たな既知のギャップとして記録)。
