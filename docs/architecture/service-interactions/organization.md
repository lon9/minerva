# Organization Service

最終確認: 2026-11-21（main の `216d905a` 時点のコード）
内部 RPC の呼び出し元は、2026-12-23 に `feat/manifest-service` の `b4e2e609b` で確認し直した。

`organization-admin`（`cmd/organization-admin`、実装は `services/organization`）の RPC を図にします。
共通の認証・認可・記録は [00-common-flows.md](./00-common-flows.md) を参照します。

Organization Service は他サービスと違い、**IAM Authz の `CheckPermission` を呼びません**。認可は自分の `organization_members` テーブルだけで決めます（ADR-0058）。
このサービスは「呼ばれる側」が中心で、自分から呼ぶ先は IAM Admin の 1 本（メンバー除外時）だけです。

## 2 つのリスナー

| 面 | サービス | 認証 | 認可 |
|---|---|---|---|
| 公開（Traefik 経由） | `OrganizationService`（6 RPC） | [共通 A](./00-common-flows.md#共通-a-認証-forwardauth) の principal ヘッダー | `organization_members` の role（member / owner） |
| 内部専用（Traefik を通さない） | `OrganizationPlatformAdminService`（4 RPC） | **サービス自身が Bearer トークンを検証**（`NewPlatformAuthInterceptor`） | 信頼済みサービスであること + RPC ごとの許可サービス表 |

内部専用リスナーは Traefik の ForwardAuth の後ろにないため、principal ヘッダーが付きません。
このため [共通 C](./00-common-flows.md#共通-c-信頼済みサービス専用-rpc) と違い、`Trusted-System-Service` ヘッダーではなく、トークンから復元した `Caller` で判定します（`services/organization/platform_auth.go`）。

## RPC 一覧

| RPC | 面 | 認可 | 他サービス呼び出し | 図 |
|---|---|---|---|---|
| CreateOrganization | 公開 | 認証済みであること（作成者が owner になる） | なし | [あり](#createorganization) |
| GetOrganization | 公開 | メンバーであること | なし | 表のみ |
| ListOrganizations | 公開 | 自分が所属する Organization だけ返す | なし | 表のみ |
| AddMember | 公開 | owner であること | なし | 表のみ |
| RemoveMember | 公開 | owner であること | iam-admin | [あり](#removemember) |
| ListMembers | 公開 | メンバーであること（owner でなくてよい） | なし | 表のみ |
| CheckMembership | 内部 | iam / project / ai / metering / manifest | なし | [あり](#内部-rpc-の呼び出し元) |
| ListOrganizationIDsForPrincipal | 内部 | project | なし | [あり](#内部-rpc-の呼び出し元) |
| ListMemberPrincipalIDs | 内部 | iam | なし | [あり](#内部-rpc-の呼び出し元) |
| EnsurePlatformOrganizationMembership | 内部 | iam | なし | [あり](#プラットフォーム-organization-の-owner-ブートストラップ) |

`GetOrganization` は、メンバー確認を先に行い、非メンバーには Organization が存在するかどうかも分からないようにしている（`services/organization/organization_service.go`）。
`ListOrganizations` は Project の `ListProjects` と違い、所属 Organization で必ず絞り込む。

## CreateOrganization

Organization 行を作り、作成者を owner として `organization_members` に入れます。IAM は関与しません。
トランザクションではなく 2 段階なので、2 段目が失敗したら Organization 行を削除して補償します。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant T as Traefik (public)
    participant OA as organization-admin
    participant DB as organization DB (Postgres)

    C->>T: CreateOrganization(name)
    T->>OA: 共通 A (principal ヘッダー付き)
    OA->>OA: ヘッダーから principal_id を取得 (リクエスト項目は使わない)
    OA->>DB: organizations に行を作成 (created_by = principal_id)
    OA->>DB: organization_members に owner として追加
    alt owner の追加に失敗
        OA->>DB: Organization 行を削除 (補償)
        OA-->>C: エラー
    end
    OA-)OA: 監査ログ organization.organizations.create (共通 D)
    OA-)OA: 通知 organization.created (共通 D)
    OA-->>C: Organization
```

押さえておく点:

- **作成者はヘッダーから決める**。リクエストの項目では指定できないので、他人の名義で作れない。
- **失敗時の監査**: Organization が作られなかった場合は監査ログを残さない。`organization_id` が無く、記録の範囲を決められないため（`services/organization/connect_server.go`）。
- **補償削除も失敗したら**、両方のエラーを返す（`services/organization/organization_service.go`）。
- **監査ログの範囲**: Organization は Project の上位にあり、`project_id` を持たない。そのため、すべての監査イベントを内部用 Project（プラットフォーム範囲）に紐づけて記録する（`services/organization/audit.go`）。
- **通知は PRINCIPAL 範囲**で作成者だけに送る。この時点で作成者は owner として見えているため。

## RemoveMember

メンバーを除外し、そのメンバーが Organization 配下の全 Project で持つアクセス権（RoleBinding とグループ所属）を IAM に消させます（ADR-0139）。
アクセス権そのものが RoleBinding なので、IAM Authz には即時に反映されます。メンバーのアクセストークンは最大 10 分残りますが、トークンだけでは権限を持ちません。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant T as Traefik (public)
    participant OA as organization-admin
    participant DB as organization DB (Postgres)
    participant IA as iam-admin<br/>(IamPlatformAdminService)
    participant PA as project-admin<br/>(ProjectPlatformAdminService)
    participant IDB as iam DB (Postgres)
    participant CA as 実効権限キャッシュ

    C->>T: RemoveMember(organization_id, principal_id)
    T->>OA: 共通 A (principal ヘッダー付き)
    OA->>DB: 呼び出し元の role を取得
    alt owner でない
        OA-->>C: PermissionDenied
    end
    OA->>DB: organization_members から削除<br/>(最後の owner なら削除しない)
    alt 最後の owner
        OA-->>C: FailedPrecondition
    else 既に除外済み
        Note over OA: 前回の再試行とみなし、次へ進む
    end
    OA->>IA: RemovePrincipalFromOrganization(organization_id, principal_id)<br/>直接 gRPC・信頼済みサービス "organization"
    IA->>IA: 信頼済みサービスか + 許可表 (organization のみ)
    loop Project を 500 件ずつ
        IA->>PA: ListProjectIdsByOrganization(organization_id, page)<br/>信頼済みサービス "iam"
        PA-->>IA: project_id 一覧
        IA->>IDB: その Project 群で principal の<br/>RoleBinding とグループ所属を削除
        IDB-->>IA: 変更のあった project_id
        IA->>CA: 変更のあった Project の実効権限を無効化
    end
    IA-->>OA: affected_project_count
    alt IAM の処理が失敗
        IA-->>OA: Unavailable
        OA-)OA: 監査ログ・通知は記録する (メンバーは除外済みのため)
        OA-->>C: Unavailable (もう一度 RemoveMember を呼ぶ)
    end
    OA-)OA: 監査ログ organization.members.delete (共通 D)
    OA-)OA: 通知 organization.member_removed (共通 D)
    OA-->>C: 空の応答
```

押さえておく点:

- **除外が先、アクセス権の削除が後**。IAM の処理に失敗してもメンバーは除外されたまま。呼び出し元には `Unavailable` を返し、再試行を促す。
- **再試行しても安全**。除外済み（`ErrNotFound`）でも、IAM 連携が有効なら削除処理だけやり直す（`services/organization/member_service.go`）。IAM 側も、残っているものだけを消す。
- **最後の owner は除外できない**。確認と削除は 1 本の条件付き `DELETE` で、同時実行でも owner が 0 人にならない（`db/organizationrepo/member_repository.go`）。
- **IAM 連携は任意設定**。`IAMPlatformAddr` を設定した場合だけ有効になる（`cmd/organization-admin/main.go`）。未設定なら、除外のみ行いアクセス権は消えない。
- **Unavailable の理由は隠す**。IAM のエラー詳細はログにだけ残し、クライアントには「再試行して」としか返さない。
- **IAM 側の失敗点**: キャッシュの無効化に失敗した場合も、それまでの削除は済んでいるが `Unavailable` を返す。再試行で無効化をやり直す。

## 内部 RPC の呼び出し元

内部専用リスナーの 4 RPC は、すべて信頼済みサービスだけが呼べます。許可サービスは RPC ごとに決まっています（ADR-0125、`services/organization/platform_binding.go`）。

| RPC | 許可サービス | 用途 |
|---|---|---|
| CheckMembership | iam、project、ai、metering、manifest | 「この principal は Organization のメンバーか、role は何か」 |
| ListOrganizationIDsForPrincipal | project | principal が所属する Organization の ID 一覧 |
| ListMemberPrincipalIDs | iam | Organization のメンバーの principal_id（ページ単位） |
| EnsurePlatformOrganizationMembership | iam | プラットフォーム Organization に owner として追加 |

```mermaid
sequenceDiagram
    autonumber
    participant PA as project-admin
    participant IA as iam-admin
    participant AI as ai-admin / metering-admin
    participant OA as organization-admin<br/>(OrganizationPlatformAdminService)
    participant DB as organization DB (Postgres)

    Note over PA,AI: いずれも直接 gRPC。自分の SA で Hydra から Client Credentials トークンを取得

    PA->>OA: CheckMembership(organization_id, principal_id)<br/>CreateProject から
    IA->>OA: CheckMembership(...)<br/>ListUsers から
    AI->>OA: CheckMembership(...) 戻り値の role を使う<br/>(manifest も同じ。テンプレートの公開・取り消しで owner か確認)
    OA->>OA: Bearer を検証して Caller を復元<br/>信頼済みか + 許可表 (呼び出し元のサービス名)
    alt 許可されないサービス
        OA-->>PA: PermissionDenied
    end
    OA->>DB: メンバー行を取得
    OA-->>PA: is_member, role (行が無ければ is_member=false)

    PA->>OA: ListOrganizationIDsForPrincipal(principal_id)<br/>ListProjects から
    OA->>DB: 所属 Organization の ID を取得
    OA-->>PA: organization_ids

    IA->>OA: ListMemberPrincipalIDs(organization_id, page)<br/>ListUsers から
    OA->>DB: メンバーを取得
    OA-->>IA: principal_ids, next_page_token
```

押さえておく点:

- **「メンバーでない」はエラーではない**。`CheckMembership` はメンバーがいなければ `is_member=false` を返す。拒否するかどうかは呼び出し側が決める。Project の `CreateProject` と IAM の `ListUsers` は、確認自体が失敗した場合も拒否する（fail-closed）。
- **ai-admin は role を読む**。Owner だけに許す操作の判定に使う（ADR-0128、`services/organization/platform_server.go` のコメント）。metering-admin も同じ RPC を呼ぶが、role の使い方は metering.md で扱う。
- **ListUsers の流れ**（`services/iam/admin/connect_user.go`）: IAM は呼び出し元が対象 Organization のメンバーか `CheckMembership` で確認し、メンバーなら `ListMemberPrincipalIDs` で ID を得て、自分の `users` テーブルから `ListUsersByIDs` で引く。User 行は IAM が持ち、Organization Service は「誰が所属するか」だけを答える。
- **認証は 2 重**。Bearer の検証に失敗すれば `Unauthenticated`（`caller.FromToken`）。検証後に許可表を通らなければ `PermissionDenied`。Caller が文脈に無い場合も拒否する（配線ミスで認証なしになるのを防ぐため）。

## プラットフォーム Organization の owner ブートストラップ

プラットフォーム Organization（固定 ID `00000000-0000-0000-0000-000000000001`）はマイグレーションで作られます。
最初の Platform Operator は、ログインのたびに IAM がこの Organization の owner に入れます。

```mermaid
sequenceDiagram
    autonumber
    participant U as ブートストラップ Operator
    participant IA as iam-admin<br/>(login callback)
    participant OA as organization-admin<br/>(OrganizationPlatformAdminService)
    participant DB as organization DB (Postgres)

    U->>IA: GET /iam/login/callback
    IA->>IA: IdP の応答を検証し、User を確定<br/>検証済みのメールが IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL か判定
    opt ブートストラップ Operator のとき
        IA->>IA: 最初の Operator として登録できたか確認<br/>(既に別の Operator がいれば、以降の付与はすべてしない)
        IA->>IA: 内部 Project の admin を付与
        IA->>OA: EnsurePlatformOrganizationMembership(principal_id)<br/>直接 gRPC・信頼済みサービス "iam"
        OA->>OA: 信頼済みか + 許可表 (iam のみ)
        OA->>DB: INSERT ... ON CONFLICT DO NOTHING<br/>(プラットフォーム Organization に owner として)
        OA-->>IA: OK
        Note over IA: 失敗してもエラーログのみ。ログインは続行する
    end
    IA-->>U: ログイン完了 (リダイレクト)
```

押さえておく点:

- **ログインのたびに呼んで安全**。`ON CONFLICT DO NOTHING` なので、すでにメンバーなら何も変わらない。既存の role も上書きしない。
- **ログインを止めない**。付与に失敗してもエラーログを残すだけで、ログインは成功する（`services/iam/admin/hydralogin/callback_handler.go`）。次回ログインで再試行される。
- **最初の Operator だけ**。メールが一致しても、IdP がメールを検証済みと保証していなければ対象外。すでに別の Operator が登録されていれば、このログインは一般ユーザーとして扱われ、owner にもならない（`services/iam/admin/hydralogin/callback_handler.go`）。
- **オプトイン**。`OrganizationPlatformAdminAddr` を設定した場合だけ有効（`cmd/iam-admin/main.go`）。

### 根拠

| 内容 | 場所 |
|---|---|
| 公開サーバー（ハンドラ、エラーの写像） | `services/organization/connect_server.go` |
| CreateOrganization と補償 | `services/organization/organization_service.go` |
| メンバー確認・owner 確認 | `services/organization/authz.go` |
| RemoveMember と再試行 | `services/organization/member_service.go` |
| 最後の owner の保護、EnsureMember | `db/organizationrepo/member_repository.go` |
| 内部サーバー 4 RPC | `services/organization/platform_server.go` |
| 内部リスナーの認証 | `services/organization/platform_auth.go` |
| RPC ごとの許可サービス表 | `services/organization/platform_binding.go` |
| IAM 呼び出し（メンバー除外時） | `services/organization/iam_access_remover.go`、`cmd/organization-admin/main.go` |
| IAM 側のアクセス権削除 | `services/iam/admin/organization_access_removal.go`、`db/repo/role_binding_repository.go` |
| IAM の ListUsers | `services/iam/admin/connect_user.go`、`services/iam/admin/organization_members.go` |
| Owner ブートストラップ（IAM 側） | `services/iam/admin/platform_organization_membership.go`、`services/iam/admin/hydralogin/callback_handler.go` |
| 監査ログ・通知 | `services/organization/audit.go`、`services/organization/notification.go` |
