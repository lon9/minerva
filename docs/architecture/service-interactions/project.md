# Project Service

最終確認: 2026-11-21（main の `216d905a` 時点のコード）
後始末の対象サービス（DeleteEnvironment、Project 削除の後始末）は、2026-12-23 に `feat/manifest-service` の `b4e2e609b` で確認し直した。

`project-admin`（`cmd/project-admin`、実装は `services/project`）の RPC のうち、他サービスを呼ぶものを図にします。
共通の認証・認可・記録は [00-common-flows.md](./00-common-flows.md) を参照します。

## RPC 一覧

`ProjectService` の RPC を、図にするものと表だけにするものに分けます。

| RPC | 認可 | 他サービス呼び出し | 図 |
|---|---|---|---|
| CreateProject | Organization のメンバーであること（`CheckPermission` は使わない） | organization-admin、iam-admin、notification-worker | [あり](#createproject) |
| ListProjects | 呼び出し元の所属 Organization で絞り込み | organization-admin | [あり](#listprojects) |
| GetProject | `CheckPermission`（project read） | なし | 表のみ |
| UpdateProject | `CheckPermission`（project update） | なし | 表のみ |
| DeleteProject / UndeleteProject | `CheckPermission`（project delete） | application-admin（Environment の停止・再開） | [あり](#deleteproject--undeleteproject) |
| （内部）削除の後始末 | 呼び出し元なし（バックグラウンド） | 各サービスの `OnProjectDeleted` | [あり](#project-削除の後始末) |
| EnableService | `CheckPermission`（service enable） | 有効化するサービス（依存先を含む） | [あり](#enableservice) |
| DisableService | `CheckPermission`（service disable） | なし（レコードの削除だけ。RoleBinding は外さない） | 表のみ |
| DeleteEnvironment | `CheckPermission`（environment delete。指定の project_id で検査し、別の Project の Environment は NotFound） | database-admin、kv-admin、workspace-admin、application-admin | [あり](#deleteenvironment) |
| CreateEnvironment / UpdateEnvironment | `CheckPermission` | なし | 表のみ |
| ListEnvironments、ListEnabledServices、ListAvailableServices | `CheckPermission`（read） | なし（ListAvailableServices は IAM のレジストリを読む） | 表のみ（ListAvailableServices は常時有効のサービス名も返す。Console が manifest の導入有無の判定に使う） |
| ListProjectDeletions、GetProjectDeletion、Retry / SkipProjectDeletionTask | Operator または信頼済みサービス | なし | 表のみ（[削除の後始末](#project-削除の後始末)に補足） |

## CreateProject

呼び出し元が指定した Organization のメンバーであることを確認し、Project を作って Owner を付与し、通知サービスに自分用の権限を付けさせます。
複数サービスをまたぐため 1 つのトランザクションにできません。そのため、失敗時は作った Project 行を削除して補償します。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant T as Traefik (public)
    participant PA as project-admin
    participant OA as organization-admin<br/>(OrganizationPlatformAdminService)
    participant DB as project DB (Postgres)
    participant IA as iam-admin<br/>(IamPlatformAdminService)
    participant NW as notification-worker<br/>(ServiceOperatorService)

    C->>T: CreateProject(name, organization_id)
    T->>PA: 共通 A (principal ヘッダー付き)
    PA->>PA: principal_id を取得。organization_id が UUID か検証
    PA->>OA: CheckMembership(organization_id, principal_id)<br/>直接 gRPC・信頼済みサービスとして
    OA-->>PA: is_member
    alt メンバーでない / 確認がエラー (fail-closed)
        PA-->>C: PermissionDenied / Internal
    end
    PA->>DB: Project 行を作成 (provisioning フラグ付き)<br/>空きのある ACTIVE クラスタへ割り当て (先頭から詰める)
    alt 名前が重複 / どのクラスタにも空きがない
        PA-->>C: AlreadyExists / ResourceExhausted
    end
    PA->>IA: GrantProjectAdminRole(project_id, principal)<br/>Traefik internal 経由
    IA->>IA: 信頼済みサービスか検査<br/>"strategos" ロールを名前で解決
    IA->>IA: RoleBinding を作成
    IA-)IA: 監査ログ (共通 D)
    IA-->>PA: RoleBinding (既存なら成功扱い)
    alt Owner 付与に失敗
        PA->>DB: Project 行を削除 (補償)
        PA-->>C: エラー
    end
    PA->>NW: OnProjectServiceEnabled(project_id)<br/>operator_endpoint を動的に dial
    NW->>NW: 信頼済みサービスか検査
    NW->>IA: 自分のサービスグループへ<br/>"iam.security.reviewer" を付与 (既存なら成功)
    NW-->>PA: OK
    alt 通知サービスの有効化に失敗
        PA->>DB: Project 行を削除 (補償)
        PA-->>C: エラー
    end
    PA->>DB: MarkProvisioned (失敗は警告のみ)
    PA-)PA: 監査ログ project.create (共通 D)
    PA-)PA: 通知 project.created (共通 D)
    PA-->>C: Project
```

押さえておく点:

- **認可は Organization メンバーかどうか**。`CheckPermission` は使わない。Project がまだ存在せず、`project_id` に対する権限が定義できないため。
- **fail-closed**: Organization Service に到達できない場合も拒否する（ADR-0058、2026-09-25 追記）。
- **クラスタの割り当て**: 行の挿入と同じ SQL で、`position` の小さい ACTIVE クラスタから、予約済みクォータの合計が `placement_units` に満たず、かつ Function の数が `function_placement` に満たないものを選ぶ（ADR-0146。既存 Project の予約は、より高い `capacity_units` と `function_capacity` まで通る）。どこにも空きがなければ `ResourceExhausted`（ADR-0097、`db/projectrepo/project_repository.go`）。`cluster_id` は作成後に変えられない。
- **補償削除**: Owner 付与か通知サービスの有効化が失敗したら、作った Project 行を削除する。補償削除も失敗した場合は、両方のエラーを返す。
- **応答後の再収束**: 補償ではなく、プロセスが途中で止まった場合に備え、Project 行は `provisioning` フラグ付きで作られる（`db/projectrepo/project_repository.go`）。`MarkProvisioned` に失敗しても RPC は成功する。残った行は [プロビジョニングの再収束](#プロビジョニングの再収束) が仕上げる。
- **失敗時の監査**: Project が作られなかった場合は監査ログを残さない。`project_id` が無く、記録の範囲を決められないため（`services/project/connect_project.go`）。
- **通知イベントの順序**: `project.created` を送る時点で Owner の RoleBinding は存在する。通知の宛先解決がそれを前提にするため。
- Owner 付与と通知サービスの有効化は、再実行しても結果が変わらない。再収束と内部 Project の初期化（`EnableCoreServicesForInternalProject`）が同じ処理を繰り返すため。

### 根拠

| 内容 | 場所 |
|---|---|
| ハンドラ | `services/project/connect_project.go` |
| 手順と補償 | `services/project/project_service.go` |
| 行の作成とクラスタ割り当て | `db/projectrepo/project_repository.go` |
| Organization への問い合わせ | `services/project/organization_membership_client.go`、`services/organization/platform_server.go` |
| Owner 付与 | `services/project/iam_owner_granter.go`、`services/iam/admin/connect_platform_role_binding.go` |
| 通知サービスの有効化 | `services/project/notification_service_enabler.go`、`services/notification/service_operator_server.go` |

## ListProjects

呼び出し元が所属する Organization の Project だけを返します。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant PA as project-admin
    participant OA as organization-admin
    participant DB as project DB (Postgres)

    C->>PA: ListProjects(organization_id?, page_size, page_token)<br/>(共通 A 済み)
    PA->>PA: principal_id を取得。page_size を補正
    PA->>OA: ListOrganizationIDsForPrincipal(principal_id)
    OA-->>PA: 所属する organization_id の一覧
    alt 一覧の取得がエラー
        PA-->>C: エラー (空の結果にはしない)
    end
    opt organization_id が指定された
        alt 所属していない
            PA-->>C: PermissionDenied
        else
            PA->>PA: 絞り込み対象をその 1 件にする
        end
    end
    PA->>DB: organization_id の集合でページ取得
    DB-->>PA: Projects, next_page_token
    PA-->>C: ListProjectsResponse
```

- 取得がエラーのとき、空の一覧に落とさない。「どの Organization にも属さない」と区別がつかなくなるため（`services/project/project_service.go`）。
- `page_size` は 0 のとき既定値 50、上限 200 に補正する。

## プロビジョニングの再収束

`CreateProject` が行挿入の後で止まった Project を、バックグラウンドで仕上げます（REL-016）。

```mermaid
sequenceDiagram
    autonumber
    participant R as project-admin<br/>(reconciler)
    participant DB as project DB (Postgres)
    participant IA as iam-admin
    participant NW as notification-worker

    loop interval ごと
        R->>DB: provisioning のまま 2 分以上経った Project を取得
        loop Project ごと (1 件の失敗は他を止めない)
            R->>IA: GrantProjectAdminRole (既存なら成功)
            R->>NW: OnProjectServiceEnabled (既存なら成功)
            R->>DB: MarkProvisioned
        end
    end
```

- 猶予は 2 分（`ProvisioningGrace`）。通常の `CreateProject` は数秒で終わるため、それより新しい行は処理中とみなす。
- 失敗した Project は `provisioning` のまま残り、次の周期で再試行される。

### 根拠

`services/project/provisioning.go`

## EnableService

指定したサービスを Project で有効にします。依存先で未有効のものがあれば、先にそれらを有効にします。
複数のサービスへ順に通知するため 1 つのトランザクションにできません。そのため、途中で失敗したら、この呼び出しで有効にした分を逆順に削除して補償します。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant PA as project-admin
    participant DB as project DB (Postgres)
    participant IA as iam-admin
    participant SV as 有効化するサービス<br/>(ServiceOperatorService)

    C->>PA: EnableService(project_id, service_name)<br/>(共通 A・共通 B: service enable)
    PA->>DB: 有効化済みのサービスを取得
    PA->>IA: ListRegisteredServices (依存関係を取得)
    PA->>PA: 有効化の順序を決める (依存先が先、対象が最後)
    alt 依存の解決に失敗
        PA-->>C: エラー
    end
    loop 順序どおりに 1 サービスずつ
        PA->>IA: GetTrustedSystemServiceByName (operator_endpoint を解決)
        PA->>DB: 有効化レコードを作成
        PA->>SV: OnProjectServiceEnabled(project_id)<br/>直接 gRPC・信頼済みサービスとして
        Note over SV,IA: サービスが自分の権限を<br/>GrantRoleToServiceGroup で自己付与する
        alt 通知が失敗
            PA->>DB: このサービスのレコードを削除 (補償)
            loop この呼び出しで先に作った依存先
                PA->>DB: レコードを削除 (新しい順)
            end
            PA-->>C: エラー
        end
    end
    PA-->>C: EnableServiceResponse (対象サービスの有効化レコード)
    PA-)PA: 監査ログ (共通 D)
```

押さえておく点:

- **依存先を自動で有効にする**。`EnableOrder` が、未有効の HARD 依存先を先に並べる。OPT_IN でないもの（常時有効）は並ばない。
- **補償が戻すのはこの呼び出しで作った分だけ**。もともと有効だったサービスのレコードは消さない。補償の削除が失敗したら、元のエラーに結合して返す。
- **通知は冪等**。`OnProjectServiceEnabled` は再実行しても結果が変わらないので、補償後にもう一度 `EnableService` を呼んでよい。
- **レコードを先に作り、通知の失敗で消す**。通知が成功したのにレコードが無い状態は作らない。
- 登録情報（レジストリ）が未設定のときは依存の解決を省き、対象 1 件だけを有効にする（`registry == nil`）。
- **無効化は逆方向の補償をしない**。`DisableService` はレコードを消すだけで、有効化時に付けた RoleBinding は外さない（ADR-0030）。有効なサービスが HARD 依存している間は拒否する。

### 根拠

| 内容 | 場所 |
|---|---|
| ハンドラ | `services/project/connect_service_enablement.go` |
| 手順と補償 | `services/project/service_enablement_service.go`（`enableOne`、`rollback`） |
| 順序の決定 | `pkg/svcgraph/svcgraph.go`（`EnableOrder`） |
| サービスへの通知 | `services/project/service_operator_client.go` |
| 無効化 | `services/project/service_enablement_service.go`、`pkg/svcgraph/svcgraph.go` |

## DeleteEnvironment

Environment の行を消す前に、その Environment の状態を持つサービスへ後始末を依頼します。
依頼が失敗したら行を残すので、原因を直して同じ呼び出しを繰り返せます。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant PA as project-admin
    participant DB as project DB (Postgres)
    participant IA as iam-admin
    participant DA as database-admin
    participant AA as application-admin

    C->>PA: DeleteEnvironment(project_id, environment_id)<br/>(共通 A)
    PA->>PA: 共通 B: project_id で environment delete を検査
    PA->>DB: Environment を取得 (別の Project なら NotFound)
    PA->>DB: Project で一度でも有効化したサービスを取得
    opt database を有効化したことがある
        PA->>IA: GetTrustedSystemServiceByName(database)
        PA->>DA: OnEnvironmentDeleted(environment_id, project_id)<br/>直接 gRPC・信頼済みサービスとして
        DA-->>PA: 完了 / FailedPrecondition (保護された Database が残る)
        alt 拒否または失敗
            PA-->>C: エラー (行は残す)
        end
    end
    opt kv / workspace を有効化したことがある
        PA->>PA: database の後に、同じ形で OnEnvironmentDeleted
    end
    opt application / database / kv / workspace / function / config のどれかを有効化したことがある
        PA->>IA: GetTrustedSystemServiceByName(application)
        PA->>AA: OnEnvironmentDeleted(environment_id, project_id)
        Note over AA: Environment の CRD を消し、<br/>Namespace も一緒に消える
        AA-->>PA: 完了
        alt 失敗
            PA-->>C: エラー (行は残す)
        end
    end
    PA->>DB: Environment 行を削除
    PA-->>C: DeleteEnvironmentResponse
    PA-)PA: 監査ログ (共通 D)
```

押さえておく点:

- **無効化したサービスも対象**。`DisableService` はデータを残すので、有効化の履歴（`ListEverEnabled`）で通知先を決める（ADR-0076 決定 5）。
- **順序は Database が先、Application が後**。Namespace を消すと Database も消える。先に Database へ聞いて、保護されたものがあれば拒否させ、割り当てたクォータを返し、バックアップを削除予定にしてから消す（IMP-08）。
- **Application へ通知する条件**は、Application、Database、KV、Workspace、Function、config のどれかを有効化したことがあること。これらは自分で Environment の CRD を作るので、CRD と Namespace を消せるのは Application の削除処理だけ。
- **行を最後に消す**。先に消すと、後始末を頼む手段のない Namespace が残る。そのため通知は冪等で、失敗したら呼び直す。
- **拒否は `ErrEnvironmentDeletionRefused`**。FailedPrecondition を、行を残すという意味の拒否として扱う。
- 認可は Environment から project_id を引いて行う。リクエストの値は信用しない（confused deputy の防止）。

### 根拠

| 内容 | 場所 |
|---|---|
| ハンドラ | `services/project/connect_environment.go` |
| 手順 | `services/project/environment_service.go` |
| 通知先と順序 | `services/project/environment_deletion_hook.go`（`OnEnvironmentDeleted`、`environmentHookTargets`） |
| 通知の呼び出し | `services/project/service_operator_client.go` |
| 受ける側（database） | `services/database/service_operator_server.go`（`OnEnvironmentDeleted`） |

## DeleteProject / UndeleteProject

どちらも Project を `DELETE_REQUESTED` ↔ `ACTIVE` に切り替え、すべての Environment の workload を停止・再開します。
データは猶予期間のあいだ残しますが、動いている workload は止めます（DES-20）。実際の削除は [Project 削除の後始末](#project-削除の後始末)が猶予の後に行います。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant PA as project-admin
    participant DB as project DB (Postgres)
    participant AA as application-admin

    C->>PA: DeleteProject(project_id)<br/>(共通 A・共通 B: project delete)
    PA->>DB: DELETE_REQUESTED に遷移 (内部用 Project は拒否)
    PA-)PA: 監査ログ・通知イベント (project の削除要求)
    PA->>DB: Environment の一覧
    loop Environment ごと (1 件の失敗は他を止めない)
        PA->>AA: SetEnvironmentSuspended(suspended=true, cluster_id)<br/>直接 gRPC・信頼済みサービスとして
    end
    alt 1 件でも失敗
        PA-->>C: Unavailable (状態は保存済み。もう一度実行する)
    else
        PA-->>C: DeleteProjectResponse
    end
```

`UndeleteProject` は同じ形で、`ACTIVE` に戻して `suspended=false` を送る。

押さえておく点:

- **状態の保存が先、停止が後**。停止に失敗しても状態は戻さず、Unavailable で「もう一度実行する」と伝える。どちらの RPC も再実行できる。
- **Undelete の再試行**: 最初の試行で ACTIVE に戻した後で再開に失敗した場合、再実行は ACTIVE の Project に当たって `ErrInvalidState` になる。ACTIVE ならそれを成功とみなし、再開だけをやり直す。DELETING の Project は戻せない（後始末が始まっているため）。
- `WithEnvironmentSuspend` が未設定なら停止・再開を行わない。設定が無いと、削除を要求しても workload は動き続ける。
- 停止は Environment の CRD を持つワークロードクラスタ側にあるため、application-admin 経由で行う（`cluster_id` を渡す）。

### 根拠

| 内容 | 場所 |
|---|---|
| ハンドラ | `services/project/connect_project.go`（Delete）、Undelete |
| 状態遷移 | `services/project/project_service.go` |
| 停止・再開 | `services/project/environment_suspend.go`（呼び出し）、`setProjectSuspended`、`restoredAfterRetry` |
| 受ける側 | `services/application/platform_server.go` |

## Project 削除の後始末

猶予期間（30 日）が過ぎた Project を、各サービスの `OnProjectDeleted` を順に呼んで片付け、最後に削除済みにします（ADR-0074）。
`project-admin` の中で動くバックグラウンドのループで、呼び出し元はいません。各サービスは `OnProjectDeleted` を冪等に作るので、呼び直しが再試行と進捗確認を兼ねます。

```mermaid
sequenceDiagram
    autonumber
    participant L as project-admin<br/>(DeletionCascade)
    participant DB as project DB (Postgres)
    participant IA as iam-admin
    participant S as 各サービス<br/>(ServiceOperatorService)
    participant NW as notification-worker

    loop interval ごと
        L->>DB: アドバイザリロックを試行 (取れなければ何もしない)
        L->>DB: 猶予が過ぎた DELETE_REQUESTED を取得
        loop 期限切れの Project
            L->>DB: DELETING に遷移 (同時の Undelete が先なら飛ばす)
            L-)NW: project.deleting を通知 (RoleBinding が残るうちに)
        end
        L->>DB: DELETING の Project を取得
        loop Project ごと (1 件の失敗は他を止めない)
            L->>IA: ListRegisteredServices (依存関係と operator_endpoint)
            L->>L: 対象サービスを決める (後述)
            L->>DB: タスクを PENDING で作成 (既にあれば何もしない)
            L->>L: 依存される側が後になるようにステージへ分ける
            Note over L: 未完了のタスクがある最初のステージだけを実行する
            par そのステージの期限が来たタスク
                L->>S: OnProjectDeleted(project_id)
                S-->>L: DONE / IN_PROGRESS / FAILED
                L->>DB: タスクの状態・試行回数・理由を更新
            end
            alt すべてのタスクが DONE か SKIPPED
                L->>DB: 削除済みにする (墓標)
                L-)L: 監査ログ (project の削除完了)
            end
        end
    end
```

押さえておく点:

- **ステージの順序**: 依存する側が先、依存される側が後（IAM が最後）。あるステージに FAILED が残ると、後のステージは動かない。IAM が最後なのは、失敗の通知に使う RoleBinding を最後まで残すため。
- **対象サービス**: 削除を扱うサービスのうち、常時有効のものか、この Project で一度でも有効化したもの（無効化してもデータは残るため、`ListEverEnabled`）。それらの CLEANUP 依存先も含める。Application を有効にしていない Project でも、Function や Build があれば Application の削除処理が動く。
- **fail-closed**: 有効化したことがあるのに登録が消えたサービスがあれば、その Project の削除を保留する。後始末できないまま墓標を立てない（INV-12）。
- **再試行**: 失敗した試行は PENDING のまま、1 分から始めて倍々に、上限 1 時間まで待って再呼び出しする。5 回目の失敗で FAILED になり、`project.deletion_failed` を一度だけ通知する。FAILED のタスクは呼ばれない。
- **IN_PROGRESS**: 毎回の Tick で呼び直す。6 時間続くと FAILED にする（Namespace が Terminating のまま止まる場合など）。
- **運用での介入**: `RetryProjectDeletionTask` は FAILED を PENDING に戻し、試行回数を 0 にする。`SkipProjectDeletionTask` は FAILED を SKIPPED にする。理由は必須で、実行者と理由を残す。どちらも Operator か信頼済みサービスだけが呼べる。
- **単一のループ**: Postgres のアドバイザリロックで、同時に 1 つのレプリカだけが動く。
- 滞留はゲージ（`minerva.project.deletion.failed_tasks` など）で見える。

### 根拠

| 内容 | 場所 |
|---|---|
| ループと Tick | `services/project/deletion_cascade.go`（`Run`、`Tick`） |
| 期限切れの検出と通知 | `startExpired` |
| 対象の決定 | `snapshot` |
| 有効化の履歴 | `db/projectrepo/service_enablement_repository.go`（`ListEverEnabled`） |
| ステージの実行 | `runCurrentStage`、`callAll`、`callOne`、`due`、`deletionBackoff` |
| 失敗・完了 | `recordFailure`、`failTask`、`finishIfComplete` |
| ステージ分け | `pkg/svcgraph/svcgraph.go`（`DeletionStages`） |
| Retry / Skip | `services/project/platform_server.go`、`db/projectrepo/deletion_task_repository.go` |
| 配線 | `cmd/project-admin/main.go` |
