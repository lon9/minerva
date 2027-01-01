# Organization Service 設計

実装TODO（進捗の正本）: [organization-service-implementation-todo](../todo/organization-service-implementation-todo.md)

[control-plane-architecture.md](../architecture/control-plane-architecture.md) で定義したOrganization Service（複数Projectを束ねる組織単位・将来の請求統合の受け皿）の詳細設計。[ADR-0021](../adr/0021-organization-as-separate-service.md)（独立したサービスとして実装する）・[ADR-0058](../adr/0058-organization-service-membership-and-mandatory-project-scope.md)（認可モデル・Project必須所属化の決定）を前提に、これまで先送りされていた実装詳細をまとめる。

## 1. スコープ方針

| 対象 | 扱い |
|---|---|
| Organization | 本サービスが所有する唯一の一級リソース。**階層はフラットのみ**（サブOrganizationは作らない、[ADR-0058](../adr/0058-organization-service-membership-and-mandatory-project-scope.md)） |
| Organization membership | Organization Service自身の`organization_members`テーブルで完結する自己完結型（owner/memberの2値ロール）。IAMのRBACとは独立しており、`pkg/authz`のクライアントを持たない |
| Project | 本サービスは「どのProjectが自分に属するか」を保持しない。Project⇔Organizationの関係はProject Service側の`projects.organization_id`列で表現される（4章参照） |
| Billing/Metering | v1のスコープ外。[ADR-0021](../adr/0021-organization-as-separate-service.md)のYAGNI方針を継続し、Metering/Billing Service自体が実装される際に改めて設計する |

Organizationは「請求単位・可視性の境界」という2つの役割を持つ:

- **可視性の境界**: Project Serviceの`ListProjects`が、呼び出し元principalが所属するOrganizationのProjectのみを返すようになる（[project-service-design.md](./project-service-design.md) 8章の既知のギャップの解消。5章参照）
- **請求単位**: 将来Metering/Billing Serviceが実装される際、Organization単位で利用量・請求を集約する土台になる（v1では実装しない）

## 2. サービス構成（プロセス分離）

Project Serviceと同じ理由（低頻度CRUD、認可判断は常にサービス自身が完結し、外部のホットパス認可を持たない）で**単一プロセス**とする（YAGNI、分離が必要になった時点で見直す）。

- `services/organization`: ビジネスロジック（`services/project`に相当する配置）
- `cmd/organization-admin`: エントリポイント（`cmd/project-admin`に相当）

## 3. 認可

### 3.1 Organization自体の操作（作成・メンバー管理・一覧取得）

[ADR-0058](../adr/0058-organization-service-membership-and-mandatory-project-scope.md)の決定通り、IAM Authzの`CheckPermission`を一切呼ばない。以下のルールを`organization_members`テーブルの参照だけで判定する:

- `CreateOrganization`: 誰でも呼べる（認証済みであればよい）。作成者は`organization_members`に`role=owner`として同一トランザクション内でinsertされる。IAMを経由しないため、Project Serviceが抱えていたようなブートストラップの鶏と卵問題（[ADR-0020](../adr/0020-project-service-owner-bootstrap-bypass.md)/[ADR-0025](../adr/0025-trusted-system-service-role-binding-registry.md)）は発生しない
- `AddMember`/`RemoveMember`: 呼び出し元がそのOrganizationの`owner`であることを要求する。`RemoveMember`は対象がそのOrganization最後の1人の`owner`である場合は拒否する（Organizationがowner不在になることを防ぐ）
- `CreateOrganization`/`AddMember`/`RemoveMember`は、呼び出し元がUserの場合だけ受け付ける（2026-12-23）。owner限定の操作をServiceAccountに許すと、そのSAを管理する人がOrganizationを操作できてしまうため。`AddMember`で`role=owner`を指定する場合は、追加する`principal_id`がUserであることもIAM（`IamPlatformAdminService.CheckUser`）で確認する。確認できない場合（IAMに到達できない、`ORGANIZATION_ADMIN_IAM_PLATFORM_ADDR`が未設定）はownerを追加しない。ServiceAccountを`role=member`で追加することはできる。他のサービスのowner限定の操作（AIのOrganization資格情報、テンプレートの公開と取り下げ、Organization単位の利用量の参照）も、Userでなければownerとして扱わない。
- `ListMembers`: そのOrganizationのメンバー（owner/member問わず）であることを要求する
- `GetOrganization`/`ListOrganizations`: `ListOrganizations`は呼び出し元principalが所属するOrganizationのみを返す（フィルタなしの全件返却はしない。`ListProjects`と異なりOrganizationは請求・組織情報を含みうるため、Project Serviceの既知のギャップを新規サービスで繰り返さない）。`GetOrganization`は対象Organizationのメンバーであることを要求する

### 3.2 Project Serviceとの連携（信頼済みシステムサービス向け内部RPC）

`OrganizationPlatformAdminService`という内部限定サービスを別途公開する（[ADR-0057](../adr/0057-internal-project-core-service-enablement.md)の`ProjectPlatformAdminService`、[ADR-0031](../adr/0031-grant-project-admin-role-rpc.md)の`IamPlatformAdminService.GrantProjectAdminRole`と同型のパターン）。公開`OrganizationService`とは別のgRPCリスナー（Traefikの公開エントリポイントに載らない内部限定ルート）に置く。

- `CheckMembership(organization_id, principal_id) returns (is_member: bool)`: Project ServiceがCreateProject時に、呼び出し元principalが指定Organizationのメンバーかどうかを確認するために呼ぶ
- `ListMemberPrincipalIDs(organization_id, page_size, page_token) returns (principal_ids, next_page_token)`: IAM Adminが`IamAdminService.ListUsers(organization_id)`のために呼び、Organizationのメンバーのprincipal_idだけを返す（Userの実体はIAMが持ち、組織外のUserは返さない。[ADR-0058](../adr/0058-organization-service-membership-and-mandatory-project-scope.md) 2026-10-21追記）
- `ListOrganizationIDsForPrincipal(principal_id) returns (organization_ids: []string)`: Project ServiceがListProjects時に、呼び出し元principalが所属するOrganization ID一覧を取得するために呼ぶ

ガードは`requireTrustedSystemService`相当（[ADR-0049](../adr/0049-platform-status-via-access-token-claims.md)のaccess token claimベースの`Caller`判定、IAM Adminが`trusted_system_services`レジストリに登録した信頼済みServiceAccountに対してのみ発行するclaim）を再利用する。Project Service自身は既にIAM側で信頼済みシステムサービスとして登録済みである（[ADR-0025](../adr/0025-trusted-system-service-role-binding-registry.md)）ため、Organization Service側で改めてレジストリを持つ必要はなく、IAM発行のclaimをそのまま信頼する。

## 4. データモデル

Organization Serviceは**自前のPostgresデータベース**を持つ（IAM・Project・Audit・Notificationの各サービスと同様、6章参照）。

```sql
organizations (
  id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  name          TEXT NOT NULL,
  created_by    TEXT NOT NULL,      -- 作成者のUser ID(IAM側)。外部キーではなく単なる文字列参照
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
)

organization_members (
  organization_id  UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
  principal_id     TEXT NOT NULL,   -- IAM側のUser ID。外部キーではなく単なる文字列参照
  role             TEXT NOT NULL CHECK (role IN ('owner', 'member')),
  created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (organization_id, principal_id)
)
```

Project Service側（**本サービスの管轄外だが、結合点として明記する**。実際の変更は[project-service-implementation-todo.md](../todo/project-service-implementation-todo.md)側の後続フェーズで行う）:

```sql
-- projects テーブルへの追加列(Project Service側)
organization_id TEXT NOT NULL   -- Organization Serviceのorganizations.idへの文字列参照。FKなし
```

`organization_id`にFKを張らない理由は[project-service-design.md](./project-service-design.md) 4章の`created_by`（IAM Userへの参照）と同じで、サービス間はDBレベルで結合しない設計方針（[ADR-0021](../adr/0021-organization-as-separate-service.md)）を踏襲するため。

## 5. proto定義（`paas.organization.v1`）

`/proto/paas/organization/v1/`配下に配置する。Project Serviceの構成（`project.proto`＋内部限定`project_platform.proto`の2ファイル分割、[project-service-design.md](./project-service-design.md) 5章）に倣う。

```proto
// organization.proto（公開）
service OrganizationService {
  rpc CreateOrganization(CreateOrganizationRequest) returns (Organization);
  rpc GetOrganization(GetOrganizationRequest) returns (Organization);
  rpc ListOrganizations(ListOrganizationsRequest) returns (ListOrganizationsResponse);

  rpc AddMember(AddMemberRequest) returns (OrganizationMember);
  rpc RemoveMember(RemoveMemberRequest) returns (RemoveMemberResponse);
  rpc ListMembers(ListMembersRequest) returns (ListMembersResponse);
}

// organization_platform.proto（内部限定、requireTrustedSystemService）
service OrganizationPlatformAdminService {
  rpc CheckMembership(CheckMembershipRequest) returns (CheckMembershipResponse);
  rpc ListOrganizationIDsForPrincipal(ListOrganizationIDsForPrincipalRequest) returns (ListOrganizationIDsForPrincipalResponse);
  rpc ListMemberPrincipalIDs(ListMemberPrincipalIDsRequest) returns (ListMemberPrincipalIDsResponse);
  rpc EnsurePlatformOrganizationMembership(EnsurePlatformOrganizationMembershipRequest) returns (EnsurePlatformOrganizationMembershipResponse);
}
```

設計方針（[project-service-design.md](./project-service-design.md) 5章と共通）:

- ページネーションは`page_size`/`page_token`（google.aip.dev標準パターン）。`ListOrganizations`/`ListMembers`ともにページング対応
- `ListOrganizations`は呼び出し元principalが所属するOrganizationのみを返す（3.1節）。`ListProjects`が抱えていたような「全件返却」の問題を最初から作らない
- MCP tool annotation（`option (paas.mcp.v1.tool)`）は既存サービスの慣例に合わせて付与する。破壊的操作（`RemoveMember`）は`destructive: true`とする

## 6. ローカル開発: Postgresインスタンス共有方針

[project-service-design.md](./project-service-design.md) 6章と同じ方針。既存の`docker-compose.yml`の`postgres`サービスに`organization`データベース・ロールを追加し、`.env.example`に`ORGANIZATION_ADMIN_DATABASE_URL`を追加する。

## 7. Project Serviceとの統合（後続フェーズ、本ドキュメントの範囲外の実装だが設計として明記）

[ADR-0058](../adr/0058-organization-service-membership-and-mandatory-project-scope.md)の決定に基づき、以下がProject Service側の変更として必要になる（[project-service-implementation-todo.md](../todo/project-service-implementation-todo.md)側の後続フェーズで実装する）:

- `projects`テーブルに`organization_id TEXT NOT NULL`列を追加
- `CreateProjectRequest`に`organization_id`を必須フィールドとして追加し、ハンドラで`OrganizationPlatformAdminService.CheckMembership`を呼んでから作成する
- `ListProjects`のSQLを、`OrganizationPlatformAdminService.ListOrganizationIDsForPrincipal`で得た`organization_id`一覧による`WHERE organization_id IN (...)`に変更する
- 内部用Project（[ADR-0057](../adr/0057-internal-project-core-service-enablement.md)の固定ID）を、dev-bootstrap時に自動生成する専用の「プラットフォームOrganization」に割り当てる

## 8. 未確定事項

- ~~**Organization Service停止時のフェイルモード**~~: 2026-09-25、[ADR-0058の追記](../adr/0058-organization-service-membership-and-mandatory-project-scope.md#2026-09-25-追記-phase-5実装時の確定事項)でfail-closedに決定（IAM Authzと同じ判断、`ListProjects`の縮退運用は採用しない）
- **`DeleteOrganization`**: v1では実装しない（[ADR-0058](../adr/0058-organization-service-membership-and-mandatory-project-scope.md) Decision 7）。所属Projectが残っている状態での削除をどう扱うか（Organization ServiceからProject Serviceへの逆方向呼び出しが必要になる）は、実際にニーズが出た時点で改めてADR化する
- **Organization間でのProject移動（re-parenting）**: v1は`CreateProject`時に`organization_id`を指定して以降は不変とする。所属Organizationを後から変更する機能は持たない。将来必要になれば`UpdateProjectOrganization`のようなRPCを追加する形で拡張する（proto3のフィールド追加は後方互換）
- **Billing/Metering連携**: [ADR-0021](../adr/0021-organization-as-separate-service.md)のYAGNI方針を継続。Metering/Billing Service自体が実装される際に改めて設計する
- **Web Console統合**: Organization切り替えUI・Organization作成/メンバー管理画面は本ドキュメントの範囲外（実装TODOリストのPhase 6として後続で扱う）
