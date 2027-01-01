# IAM Service

最終確認: 2026-11-21（main の `216d905a` 時点のコード）
ロール付与とメンバー追加の保有権限の検査、CreateServiceAccount の labels、Binding の一覧は、2026-12-23 に `feat/manifest-service` の `b4e2e609b` で確認し直した。

`iam-admin`（`cmd/iam-admin`、実装は `services/iam/admin` と `services/iam/workloadidentity`）の RPC のうち、他サービスを呼ぶもの、副作用が大きいものを図にします。
共通の認証・認可・記録は [00-common-flows.md](./00-common-flows.md) を参照します。

認可の判定そのもの（`CheckPermission`）は共通 B で説明済みのため、ここでは扱いません。

## RPC 一覧

IAM の RPC は `IamAdminService`（テナント向け）、`IamPlatformAdminService`（信頼済みサービス向け）、`IamWorkloadIdentityService`（Workload Identity 交換）、`IamAuthzService`（認可）に分かれます。ここでは図にするものだけ挙げます。

| RPC | 認可 | 他サービス呼び出し | 図 |
|---|---|---|---|
| ExchangeWorkloadIdentityToken | 認証なし（本文の projected token が資格情報） | project-admin（クラスタ一覧）、Hydra | [あり](#exchangeworkloadidentitytoken) |
| CreateWorkloadIdentityBinding | `CheckPermission`（binding create） | application-admin または function-admin、project-admin、Hydra Admin | [あり](#createworkloadidentitybinding) |
| DeleteWorkloadIdentityBinding | `CheckPermission`（binding delete） | Hydra Admin | [あり](#deleteworkloadidentitybinding) |
| CreateRoleBinding | `CheckPermission`（rolebinding create）＋保有権限の検査 | なし（通知は共通 D） | [あり](#createrolebinding) |
| （バックグラウンド）信頼の同期 | なし | project-admin、Hydra Admin | [あり](#hydra-の信頼の同期) |
| ListWorkloadIdentityBindings | `CheckPermission`（binding read） | なし | 表のみ（`service_account_id` を省くと Project の全 Binding。指定すると、その ServiceAccount が Project のものか確認してから返す） |
| ListServiceAccountPermissions | `CheckPermission`（rolebinding read） | iam-authz（`ListEffectivePermissions`） | 表のみ（ServiceAccount 限定。使える権限と、サービス未有効化で使えない権限を分けて返す） |
| GrantProjectAdminRole など `IamPlatformAdminService` のロール付与 | 信頼済みサービス（共通 C） | なし | [project.md](./project.md) の CreateProject で触れる |
| CreateServiceAccount | `CheckPermission`（serviceaccount create） | Hydra Admin | [あり](#createserviceaccount) |
| DeleteServiceAccount | `CheckPermission`（serviceaccount delete） | Hydra Admin | [あり](#deleteserviceaccount) |
| RotateServiceAccountKey | `CheckPermission`（serviceaccount rotate key） | Hydra Admin | 表のみ（Hydra の secret を再生成するだけ。通知は共通 D） |
| （バックグラウンド）ServiceAccount の孤児の掃除 | なし | Hydra Admin | [あり](#serviceaccount-の孤児の掃除) |
| AddGroupMember | `CheckPermission`（group member add）＋保有権限の検査 | なし | [あり](#addgroupmember-と-deletegroup) |
| DeleteGroup | `CheckPermission`（group delete） | なし | [あり](#addgroupmember-と-deletegroup) |
| CreateAccessRequest / WithdrawAccessRequest | Operator のみ（`IamPlatformAdminService`） | なし（通知は共通 D） | [あり](#access-request) |
| ApproveAccessRequest / RejectAccessRequest | `CheckPermission`（rolebinding create） | なし（通知は共通 D） | [あり](#access-request) |
| DeactivateUser / ReactivateUser | Operator のみ（`IamPlatformAdminService`） | Hydra Admin | [あり](#deactivateuser) |
| ListUsers | 呼び出し元が Organization のメンバーであること | organization-admin | 表のみ（メンバーかを確認 → ID 一覧を取得 → 自前の DB で User を引く。確認が失敗したら拒否） |
| GetCurrentUser、GetServiceAccount / ListServiceAccounts、GetGroup / ListGroups / ListGroupMembers、ListAccessRequests（Project）、CreateGroup、ListAllUsers など | `CheckPermission` または Operator | なし | 表のみ |

## ExchangeWorkloadIdentityToken

Application や Function の Pod が、Kubernetes の projected ServiceAccount token を Minerva のアクセストークンに交換します（ADR-0063、ADR-0067）。
呼び出し元はまだ Bearer トークンを持たないため、**この RPC だけは Traefik の ForwardAuth を通りません**（共通 A を使わない）。本文の token を `iam-admin` 自身が検証します。

```mermaid
sequenceDiagram
    autonumber
    participant W as ワークロード Pod<br/>(SDK auth.WorkloadIdentity)
    participant T as Traefik (web)
    participant IA as iam-admin<br/>(公開リスナー)
    participant PA as project-admin<br/>(ProjectPlatformAdminService)
    participant K as ワークロードクラスタの<br/>OIDC JWKS (公開)
    participant DB as IAM DB (Postgres)
    participant H as Hydra (public)
    participant HK as iam-admin<br/>(Token Hook)

    W->>T: ExchangeWorkloadIdentityToken(projected_token)
    T->>T: レート制限 (20 req/s・burst 40) と同時実行 50 件の上限<br/>ForwardAuth は付けない
    T->>IA: RPC
    IA->>IA: projected_token が空なら InvalidArgument
    IA->>IA: JWT から iss だけを読む (署名は未検証)
    opt iss が未知
        IA->>PA: ListClusters (10 秒に 1 回まで)
        PA-->>IA: 各クラスタの issuer と JWKS URL
    end
    IA->>K: JWKS を取得
    K-->>IA: 公開鍵
    IA->>IA: 署名 (RS256/ES256 のみ)、iss、aud、exp、sub を検証
    IA->>DB: (iss, sub) から Binding を取得
    alt 検証失敗 / Binding 無し / aud が Binding と不一致
        IA-)IA: 監査ログ denied (共通 D)
        IA-->>W: Unauthenticated (理由は返さない)
    else Binding の取得が DB の障害で失敗
        IA-)IA: 監査ログ error (共通 D)
        IA-->>W: Unavailable
    end
    IA->>H: POST /oauth2/token<br/>grant_type=jwt-bearer, assertion=projected_token<br/>(IAM 自身のクライアントで Basic 認証)
    H->>H: assertion を信頼済みの鍵で検証し、jti の再利用を拒否
    H->>HK: Token Hook (assertion を含むリクエスト)
    HK->>DB: (iss, sub) から Binding → ServiceAccount を解決
    HK-->>H: principal_type=service_account, principal_id
    H-->>IA: access_token, expires_in
    alt Hydra が jti_known を返した
        IA-)IA: 監査ログ error (共通 D。障害と同じ記録)
        IA-->>W: Unauthenticated (token の再利用)
    else Hydra が障害
        IA-)IA: 監査ログ error (共通 D)
        IA-->>W: Unavailable
    end
    IA-)IA: 監査ログ success (共通 D)
    IA-->>W: access_token, expires_in_seconds
```

押さえておく点:

- **token は 2 回検証される**。`iam-admin` が先に検証し、続けて Hydra も自分の信頼設定（次節の Binding 作成時に登録）で検証する。`iam-admin` の検証は、Binding の確認と、拒否の理由を監査ログに残すために必要。
- **失敗の返し方を分ける**。呼び出し元に起因する失敗はすべて `Unauthenticated`、理由は返さずログにだけ残す。上流（DB、Hydra）の障害は `Unavailable`。障害を「資格情報が悪い」と誤認させないため。
- **issuer は Binding ごとに違う**。同じ subject（例: orchestrator の ServiceAccount）が別クラスタにあっても区別できるよう、Binding は `(issuer, subject)` で引く（ADR-0097）。
- **issuer の再読み込みに間隔を設ける**。未知の issuer を名乗る偽造 token が来ても、project-admin へ問い合わせるのは 10 秒に 1 回まで。失敗したら前のクラスタ一覧を使い続ける。
- **jti は 1 回しか使えない**。SDK は access token を期限の 1 分前までキャッシュし、同じ projected token を再送しない。kubelet が token を更新するまで、再交換は失敗する（`sdk/go/auth/workloadidentity.go`）。
- **監査ログの記録先**。交換はどの Project の操作でもないため、プラットフォーム用の固定の内部 Project に記録し、Operator が読む（DES-10、IMP-70）。
- **公開リスナーにだけ載せる**。内部の platform リスナーには載せない。Traefik のルールも、サービスのプレフィックスではなくこの 1 つの procedure パスに絞っている。

### 根拠

| 内容 | 場所 |
|---|---|
| ハンドラ | `services/iam/workloadidentity/connect_server.go` |
| 検証・Binding 解決・交換 | `services/iam/workloadidentity/exchange.go` |
| 複数 issuer の検証 | `services/iam/workloadidentity/issuer_registry.go` |
| 署名・aud・exp の検証 | `services/iam/workloadidentity/verifier.go` |
| issuer の再読み込みの間隔 | `services/iam/workloadidentity/issuer_registry.go` |
| クラスタ一覧の取得 | `services/iam/workloadidentity/project_clusters.go` |
| Hydra への交換と `jti_known` | `services/iam/workloadidentity/hydra_exchanger.go` |
| Token Hook による principal 解決 | `services/iam/admin/hydralogin/token_hook_handler.go` |
| 配線 | `cmd/iam-admin/workloadidentity.go` |
| Traefik のルールと制限 | `deploy/helm/traefik/dynamic/workload-identity-routers.yml` |

## CreateWorkloadIdentityBinding

Application（または Function）の ServiceAccount 用 subject を、Project の ServiceAccount に結び付けます。
結び付けると、その workload は上の交換でその ServiceAccount として認証できます。

Binding の行と Hydra の信頼設定を、1 つのトランザクションにできません。そのため、後の手順が失敗したら先の手順を取り消して補償します。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant IA as iam-admin
    participant AP as application-admin<br/>(ApplicationPlatformService)
    participant PA as project-admin
    participant DB as IAM DB (Postgres)
    participant H as Hydra (Admin)

    C->>IA: CreateWorkloadIdentityBinding<br/>(project_id, environment_id, application_id か function_id か job_id, service_account_id)<br/>(共通 A 済み)
    IA->>IA: 共通 B: PermissionWorkloadIdentityBindingCreate
    IA->>IA: application_id・function_id・job_id はどれか一つだけ<br/>id は小文字英数字のみ (':' を含めない)
    IA->>IA: subject = system:serviceaccount:<Environment の Namespace>:<workload id>
    IA->>DB: ServiceAccount を取得
    alt 他 Project の ServiceAccount
        IA-->>C: NotFound (存在を教えない)
    end
    IA->>AP: VerifyApplicationOwnership(project_id, environment_id, application_id)<br/>固定アドレスへ直接 gRPC・信頼済みサービスとして<br/>(Job なら同じ application-admin の VerifyJobOwnership、Function なら function-admin へ同等の呼び出し)
    AP-->>IA: Project のワークロードクラスタ ID
    alt その Project の Application でない
        IA-->>C: NotFound
    else 確認がエラー (fail-closed)
        IA-->>C: エラー
    end
    IA->>IA: クラスタ ID から issuer を解決
    opt クラスタが未知
        IA->>PA: ListClusters
        PA-->>IA: クラスタ一覧
    end
    IA->>DB: Binding を作成 (issuer, subject, audience)
    IA->>H: クラスタの JWKS の各鍵について<br/>JWT Bearer 信頼を登録 (issuer, subject)
    alt 登録に失敗
        IA->>H: 登録済みの信頼を取り消し
        IA->>DB: Binding を削除 (補償)
        IA-->>C: エラー
    end
    IA->>DB: Hydra の grant ID を記録
    alt 記録に失敗
        IA->>H: 信頼を取り消し (補償)
        IA->>DB: Binding を削除 (補償)
        IA-->>C: エラー
    end
    IA-)IA: 監査ログ (共通 D)
    IA-->>C: WorkloadIdentityBinding
```

押さえておく点:

- **所有確認が要**。subject を結び付ける前に Application Service（または Function Service）に「この Project のワークロードか」を確認する。しないと、ある Project の管理者が別の Project のワークロードを自分の ServiceAccount に結び付けられてしまう。
- **issuer と audience は呼び出し元が選べない**。issuer は Application が動くクラスタのもの、audience はプラットフォーム共通の値。管理者が選ぶのは「どの subject をどの ServiceAccount として扱うか」だけ。
- **subject は ID から組み立てる**。ID に `:` を許すと `system:serviceaccount:<namespace>:<name>` に余計な区切りを差し込めるため、検証で弾く。
- **未設定のときは `Unimplemented`**。`application-admin` のアドレスが未設定なら、Binding の 3 つの RPC（作成・一覧・削除）がすべて `Unimplemented`。`function-admin` のアドレスだけが未設定なら、Function への Binding の作成だけが `Unimplemented`。設定漏れを黙って半端に動かさない。
- **Hydra は 1 grant に鍵 1 つ**。Binding 作成時に今ある鍵の分だけ grant を作る。クラスタが鍵を更新した後の追従は、次の [信頼の同期](#hydra-の信頼の同期) が行う。

### 根拠

| 内容 | 場所 |
|---|---|
| ハンドラ | `services/iam/admin/connect_workload_identity_binding.go` |
| subject の組み立て | `services/iam/admin/connect_workload_identity_binding.go` |
| 所有確認の client | `services/iam/admin/application_ownership_client.go`、`services/iam/admin/function_ownership_client.go` |
| 作成と補償 | `services/iam/workloadidentity/binding_service.go` |
| Hydra への登録 | `services/iam/workloadidentity/hydra_trust.go` |
| 配線 | `cmd/iam-admin/workloadidentity.go` |

## DeleteWorkloadIdentityBinding

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant IA as iam-admin
    participant DB as IAM DB (Postgres)
    participant H as Hydra (Admin)

    C->>IA: DeleteWorkloadIdentityBinding(workload_identity_binding_id)<br/>(共通 A 済み)
    IA->>DB: Binding を取得
    IA->>DB: その ServiceAccount を取得
    IA->>IA: Project は ServiceAccount のものを使う (リクエストの値は使わない)
    IA->>IA: 共通 B: PermissionWorkloadIdentityBindingDelete
    IA->>H: 信頼を取り消し
    alt Hydra が不達
        IA-->>C: エラー (Binding の行は残す)
    end
    IA->>DB: Binding を削除
    IA-)IA: 監査ログ (共通 D)
    IA-->>C: OK
```

- **Hydra を先に消し、行を後で消す**。Hydra が不達なら行を残す。リトライで有効な grant を取り消せるようにし、grant が孤児になるのを防ぐ（`services/iam/workloadidentity/binding_service.go`）。
- Binding の行には Project がない。認可に使う Project は、必ず ServiceAccount から引く。
- ServiceAccount を削除するときも、同じ手順で全 Binding の信頼を取り消す（`DeleteByServiceAccount`）。外部キーで行は消えるが、Hydra の grant はそれだけでは消えないため。

## Hydra の信頼の同期

Kubernetes API サーバーが署名鍵を更新すると、Binding 作成時に登録した Hydra の grant は古い鍵のものになり、新しい鍵で署名された assertion を Hydra が拒否します。これを直すバックグラウンドの処理です。

```mermaid
sequenceDiagram
    autonumber
    participant S as iam-admin<br/>(trust sync)
    participant PA as project-admin
    participant K as 各クラスタの JWKS
    participant DB as IAM DB (Postgres)
    participant H as Hydra (Admin)

    loop TrustSyncInterval ごと (起動直後にも 1 回)
        S->>PA: ListClusters (クラスタ一覧)
        loop issuer ごと (1 つの失敗は他を止めない)
            S->>K: 現在の鍵 (JWKS)
            S->>DB: その issuer の Binding
            S->>H: 既存の grant 一覧
            Note over S: 3 つとも読めたときだけ先へ進む
            S->>H: 足りない (subject, kid) の grant を登録
            S->>H: 鍵が JWKS から消えた / Binding が無い grant を取り消し
        end
    end
```

- **収束する処理**。失敗した回は、次の周期が直す。
- **部分的に読めたときは何も変えない**。JWKS、Binding、Hydra の grant 一覧のどれかが読めなければ、その issuer は触らない。一部だけ読めた状態を「鍵が全部無い」と取り違えて、全 grant を取り消すのを防ぐ。
- 新しいクラスタは、周期ごとにクラスタ一覧を読み直すため、再起動なしで対象になる。

### 根拠

`services/iam/workloadidentity/trust_sync.go`（1 issuer）、複数 issuer、`cmd/iam-admin/workloadidentity.go`（起動）

## CreateRoleBinding

Project の principal にロールを付与します。他サービスは呼びませんが、権限昇格を防ぐ検査が重要なため図にします。
`CheckPermission` に通っただけでは付与できず、**呼び出し元が持っていない権限を含むロールは付与できません**。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant IA as iam-admin
    participant Z as iam-authz
    participant DB as IAM DB (Postgres)

    C->>IA: CreateRoleBinding(project_id, principal, role_id)<br/>(共通 A 済み)
    IA->>Z: 共通 B: PermissionRoleBindingCreate
    alt 権限なし / 検査がエラー
        IA-)IA: 監査ログ denied / error (共通 D)
        IA-->>C: PermissionDenied
    end
    IA->>IA: principal_id と role_id が UUID か検証
    IA->>DB: principal の存在を確認
    IA->>DB: ロールを取得
    opt カスタムロールが他 Project のもの
        IA-->>C: InvalidArgument
    end
    IA->>Z: ListEffectivePermissions(呼び出し元)<br/>ロールの権限が何個でも 1 回
    Z-->>IA: 使える権限 + サービス未有効化の権限
    alt 持っていない permission がある / 検査がエラー
        IA-->>C: PermissionDenied (権限昇格の防止)
    end
    IA->>DB: RoleBinding を作成
    IA-)IA: 監査ログ (共通 D)
    IA-)IA: 通知 (共通 D)<br/>宛先は付与された principal
    IA-->>C: RoleBinding
```

押さえておく点:

- **保有権限の検査**。`iam.rolebindings.create` だけを持つ人が、自分や他人に admin ロールを付けるのを防ぐ。カスタムロールの作成・更新、グループへのメンバー追加も同じ検査で縛る（IMP-24）。アクセス申請の承認にはこの検査がない（[Access Request](#access-request)）。
- **検査は有効化されたときだけ働く**。`WithRoleBindingValidation`（`validateBindingTargets`）が設定されたサーバーが対象。
- **サービス未有効化は「持っている」と数える**。権限を持っていても、Project でそのサービスを有効化していないために使えない権限（`service_disabled_permission_keys`）は、保有扱いにする。そうしないと、有効化前のサービスにまたがるロールを、誰も付与できなくなる。
- **principal は他 Project のものでもよい**。Project A の principal に Project B のロールを付与することで、サービスを Project 間で共有する（Registry、Storage、PubSub など）。
- **通知の宛先**。付与された principal へ送る。グループと Project agent は個人ではないため送らない。
- **システムが付与した RoleBinding は削除できない**。信頼済みサービス、サービスグループ、Project agent への付与は、`DeleteRoleBinding` が `ErrSystemManagedRoleBinding` で拒否する。
- **信頼済みサービスのブートストラップは別 RPC**。ADR-0025 で、`CreateRoleBinding` の特例（バイパス）を廃止した。権限を持たない内部サービスは、`GrantProjectAdminRole` や `GrantRoleToServiceGroup` を呼ぶ（[project.md](./project.md)）。

### 根拠

| 内容 | 場所 |
|---|---|
| ハンドラ | `services/iam/admin/connect_role_binding.go` |
| 付与先の検証 | `services/iam/admin/role_binding_validation.go` |
| 保有権限の検査 | `services/iam/admin/role_binding_validation.go` |
| 他の権限付与 RPC への適用 | `services/iam/admin/delegation_escalation.go` |
| 通知 | `services/iam/admin/notification_events.go` |
| システム管理の Binding | `services/iam/admin/connect_role_binding.go` |

## CreateServiceAccount

Project に ServiceAccount を作り、Hydra に `client_credentials` のクライアントを用意します。
`client_secret` は **この応答でしか返らず、IAM は保存しません**（`client_id` だけ保存する）。`skip_client_credentials` を付けると Hydra を呼ばず、Workload Identity だけで認証する ServiceAccount になります（ADR-0063）。

行の作成と Hydra の作成を 1 つのトランザクションにできないため、途中の失敗は補償します。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant IA as iam-admin
    participant DB as IAM DB (Postgres)
    participant H as Hydra (Admin)

    C->>IA: CreateServiceAccount(project_id, name, labels?)<br/>(共通 A 済み)
    IA->>IA: 共通 B: PermissionServiceAccountCreate
    IA->>IA: labels は paas.dev/managed-by だけ。<br/>skip_client_credentials のときだけ受ける
    IA->>DB: 行を作成 (provisioning フラグ付き)
    IA->>H: client_credentials のクライアントを作成<br/>(client_id = "sa-" + 行の id)
    alt Hydra が失敗
        IA->>DB: 行を削除 (補償)
        IA-)IA: 監査ログ error (共通 D)
        IA-->>C: エラー
    end
    IA->>DB: client_id を保存 (フラグが外れる)
    alt 保存に失敗
        IA->>H: クライアントを削除 (補償・best effort)
        IA->>DB: 行を削除 (補償・best effort)
        IA-->>C: エラー
    end
    IA-)IA: 監査ログ (共通 D)。metadata は name だけで secret は含めない
    IA-->>C: ServiceAccount, client_id, client_secret
```

押さえておく点:

- **labels はマニフェストが宣言した印**（ADR-0180）。静的な資格情報を持たない ServiceAccount にだけ付けられる。カスタムロールも同じ label を持てる。
- **client_id は行の id から決まる**（`sa-<id>`）。途中で止まった行でも、Hydra 側のクライアントと突き合わせて片付けられる。
- **補償が失敗すると行が残る**。その場合は [孤児の掃除](#serviceaccount-の孤児の掃除) が拾う。
- 通知は送らない（作成は呼び出した本人が応答で知る）。

## DeleteServiceAccount

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant IA as iam-admin
    participant DB as IAM DB (Postgres)
    participant H as Hydra (Admin)
    participant V as Valkey (L2 キャッシュ)

    C->>IA: DeleteServiceAccount(service_account_id)<br/>(共通 A 済み)
    IA->>DB: ServiceAccount を取得 (Project を知るため)
    IA->>IA: 共通 B: PermissionServiceAccountDelete
    IA->>DB: この ServiceAccount の Workload Identity Binding を取得
    IA->>H: Binding ごとの JWT Bearer 信頼を取り消し
    IA->>H: client_credentials のクライアントを削除 (ある場合)
    alt Hydra のどちらかが失敗
        IA-->>C: エラー (行は残す。再実行で続きから)
    end
    IA->>DB: 行を削除 (RoleBinding とグループ所属も同じ文では消える)
    IA->>V: Project の実効権限の L2 エントリを削除
    alt 削除に失敗
        IA-->>C: エラー (行はすでに無い)
    end
    IA-)IA: 監査ログ・通知 (共通 D)。通知は Project 宛て
    IA-->>C: OK
```

- **Hydra を先に、行を後に消す**。逆にすると、行は無いのに有効な grant やクライアントが残る。失敗したら行を残して再実行で直す。
- **キャッシュの削除に失敗したら呼び出しに失敗を返す**。行はもう消えているが、古いエントリが残るとそのロールを与え続けるため。
- ServiceAccount の行には作成者がいないため、通知は Project 全体（`iam.notifications.receive` を持つ人）に送る。

## ServiceAccount の孤児の掃除

`CreateServiceAccount` の途中でプロセスが止まると、`provisioning` のまま残る行ができます。この行の `client_secret` は誰にも渡っていないため、使い道がありません。

```mermaid
sequenceDiagram
    autonumber
    participant R as iam-admin<br/>(provisioning reaper)
    participant DB as IAM DB (Postgres)
    participant H as Hydra (Admin)

    loop 1 分ごと (全レプリカが実行)
        R->>DB: 10 分以上 provisioning のままの行を最大 100 件
        loop 行ごと
            R->>H: クライアント "sa-<id>" を削除 (無ければ成功扱い)
            alt Hydra が失敗
                Note over R: この行は残して次の周期で再試行
            end
            R->>DB: 行を削除
        end
    end
```

- 掃除は冪等なので、複数レプリカが同じ行を処理しても問題ない。リーダー選出はしない。
- 猶予の 10 分は、遅い Hydra の応答を待っている途中の作成を消さないため。

## AddGroupMember と DeleteGroup

グループへの所属は、そのグループに付いたロールの権限をメンバーに与えます。
そのため `AddGroupMember` は、`CreateRoleBinding` と同じ「呼び出し元が持っていない権限は与えられない」検査を受けます。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant IA as iam-admin
    participant Z as iam-authz
    participant DB as IAM DB (Postgres)
    participant V as Valkey (L2 キャッシュ)

    C->>IA: AddGroupMember(group_id, member)<br/>(共通 A 済み)
    IA->>DB: Group を取得 (Project を知るため)
    IA->>Z: 共通 B: PermissionGroupMemberAdd
    IA->>DB: グループに付いた RoleBinding とロールを取得
    IA->>Z: ListEffectivePermissions(呼び出し元)<br/>権限が何個でも 1 回
    alt 持っていない permission がある / 検査がエラー
        IA-)IA: 監査ログ denied (共通 D)
        IA-->>C: PermissionDenied
    end
    IA->>DB: メンバーを追加
    IA->>DB: 影響する Project を解決 (グループ自身と、祖先グループの Project)
    IA->>V: 影響する各 Project の L2 エントリを削除
    IA-)IA: 監査ログ (共通 D)
    IA-->>C: OK
```

- **グループは入れ子にできる**。祖先グループの Project も影響を受けるため、メンバー追加・削除・グループ削除のたびに、影響する Project すべての L2 エントリを消す。1 つが失敗しても残りは試し、失敗はまとめて返す（TTL が無いので、握りつぶすと古いまま残る）。
- **検査は有効化されたときだけ働く**（`WithRoleBindingValidation`）。ロールが 1 つも付いていないグループには検査をしない。
- `DeleteGroup` は、行を消す**前**に影響する Project を解決する（行を消すと祖先をたどれなくなる）。削除後に L2 の削除が失敗したら、行は消えたまま失敗を返す。
- `RemoveGroupMember` に保有権限の検査は無い（権限を取り上げる操作のため）。

## Access Request

Operator が、まだ RoleBinding を持たない Tenant Project のロールを申請し、その Project の管理者が承認・却下します（ADR-0023、設計書 10.5）。
申請側は `IamPlatformAdminService`（Operator Console 向けの内部リスナー）、決める側は `IamAdminService`（公開側）と、**入口が分かれています**。

```mermaid
sequenceDiagram
    autonumber
    participant OC as Operator Console
    participant PS as iam-admin<br/>(IamPlatformAdminService)
    participant C as Project の管理者
    participant IA as iam-admin<br/>(IamAdminService)
    participant DB as IAM DB (Postgres)
    participant V as Valkey (L2 キャッシュ)
    participant N as notification-worker

    OC->>PS: CreateAccessRequest(project_id, role_id, reason)
    PS->>PS: Operator か確認 (申請者は認証済みの本人。リクエストの値は使わない)
    PS->>DB: 申請を作成 (pending)
    PS-)N: 共通 D: PROJECT 宛て<br/>(iam.notifications.receive を持つ人。通知は管理者だけに絞る)
    PS-->>OC: AccessRequest

    C->>IA: ApproveAccessRequest(access_request_id)<br/>(共通 A 済み)
    IA->>DB: 申請を取得 (Project を知るため)
    IA->>IA: 共通 B: PermissionRoleBindingCreate
    IA->>DB: pending か確認 (違えば拒否)
    IA->>DB: RoleBinding を作成 (CreateRoleBinding と同じ行)
    IA->>V: Project の L2 エントリを削除
    IA->>DB: 申請を approved にして decided_by を記録
    alt 記録に失敗
        IA-->>C: エラー (RoleBinding は残る)
    end
    IA-)N: 共通 D: 申請者の PRINCIPAL 宛て (決めた人には送らない)
    IA-->>C: AccessRequest
```

押さえておく点:

- **RoleBinding を先に作り、申請の状態を後で更新する**。後の更新が失敗しても RoleBinding は残り、再実行すると RoleBinding の一意制約で失敗する。ロールを二重に付与しない代わりに、手で直す必要がある。
- **`ApproveAccessRequest` は保有権限の検査をしない**。`CreateRoleBinding` は呼び出し元が持つ権限だけを付与させるが、承認は `iam.rolebindings.create` だけで通る。`rolebinding create` を持つ人が管理するロールの範囲を超えて、申請されたロールを承認できる。コードを読んで確認した事実であり、意図かどうかは設計書 10.5 とは別に確認が要る。
- **決める人の ID は認証から取る**。リクエストの値は使わない（`decided_by` の偽装を防ぐ）。
- **取り下げは申請者本人だけ**。`WithdrawAccessRequest` はリポジトリの CAS で、申請者と一致し pending のものだけを更新する。他人の申請や決定済みの申請は NotFound と同じ扱い。
- **一覧は 2 種類**。Project の管理者は Project ごとの一覧（`rolebinding create` が必要）、Operator は Project をまたぐ共有キューを見る。

## DeactivateUser

User を停止し、ログインと API の利用を止めます（ADR-0139）。呼び出せるのは Operator だけです。

```mermaid
sequenceDiagram
    autonumber
    participant OC as Operator Console
    participant PS as iam-admin<br/>(IamPlatformAdminService)
    participant DB as IAM DB (Postgres)
    participant H as Hydra (Admin)
    participant Z as iam-authz
    participant HK as iam-admin<br/>(Token Hook)

    OC->>PS: DeactivateUser(user_id)
    PS->>PS: Operator か確認。自分自身は拒否 (FailedPrecondition)
    PS->>DB: users.deactivated_at を設定
    PS->>H: そのユーザーの consent / login セッションと refresh token を取り消し
    alt 取り消しに失敗
        PS-->>OC: Unavailable (停止は済んでいる。再実行する)
    end
    PS-)PS: 監査ログ (共通 D)。プラットフォーム用の記録<br/>(取り消しに失敗した場合も、error として同じように残る)
    PS-->>OC: OK

    Note over Z,HK: 以降の効き方
    Z->>DB: 停止中の User ID を読む (5 秒キャッシュ)
    Z->>Z: 停止中の User は全権限を拒否 (L2 より前に判定)
    HK->>DB: トークン発行時に停止を確認 → 停止中は発行しない
```

押さえておく点:

- **先にフラグ、後で Hydra**。フラグを立てた時点で、新しいトークンの発行と認可がすぐ止まる。続く Hydra の取り消しは、24 時間有効な refresh token で復帰されないためにある。両方とも冪等なので、失敗したら Operator が再実行する。
- **発行済みの access token は期限まで有効だが、使えない**。各サービスが `CheckPermission` で iam-authz に問い合わせ、停止中の User は拒否される。反映までは最大 5 秒（停止中の User の一覧のキャッシュ）。
- **L2 キャッシュを消さずに済む**。停止の判定を L2 の前に置いたため、停止・再開のたびに全 Project のキャッシュを消す必要がない。
- **読み取りに失敗したら拒否する**（fail-closed）。
- **User 以外は停止できない**。ServiceAccount は削除で止める。
- `ReactivateUser` はフラグを戻すだけ。取り消したセッションは戻らないので、再ログインが要る。

### 根拠

| 内容 | 場所 |
|---|---|
| ServiceAccount の作成・削除・Key の再発行 | `services/iam/admin/connect_service_account.go` |
| 作成の補償・削除の順序 | `services/iam/admin/service_account.go` |
| 孤児の掃除 | `services/iam/admin/service_account.go`、`cmd/iam-admin/provisioning_reaper.go`、`cmd/iam-admin/main.go` |
| Group のメンバー追加・削除 | `services/iam/admin/connect_group.go`（追加・削除）、`services/iam/admin/group.go` |
| グループへの保有権限の検査 | `services/iam/admin/delegation_escalation.go` |
| L2 の削除（影響する Project すべて） | `services/iam/admin/group_membership.go` |
| Access Request の申請・取り下げ・一覧 | `services/iam/admin/connect_platform_access_request.go` |
| Access Request の承認・却下 | `services/iam/admin/connect_access_request.go` |
| 承認の本体（RoleBinding → 状態の順） | `services/iam/admin/access_request.go` |
| 通知の宛先 | `services/iam/admin/notification_events.go`（申請）、`services/iam/admin/notification.go`（決定） |
| User の停止・再開 | `services/iam/admin/connect_platform_user.go` |
| 認可での停止の判定 | `services/iam/authz/deactivated.go`、`services/iam/authz/service.go` |
| トークン発行での停止の判定 | `services/iam/admin/hydralogin/token_hook_handler.go` |
