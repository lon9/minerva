# Config Service

最終確認: 2026-12-09（`feat/secret-service` ブランチの `97aa50fa` 時点のコード）

`config-admin`（`cmd/config-admin`、実装は `services/config`）は、Environment ごとの設定値とシークレットを **不変な ConfigRevision** として保管します。
DB を持ちません。正本はワークロードクラスタの Environment Namespace にある ConfigRevision CRD と、同じ Namespace の K8s Secret です（ADR-0078、ADR-0082）。
共通の認証・認可・記録は [00-common-flows.md](./00-common-flows.md) を参照します。

## RPC 一覧

| RPC | 認可 | 他サービス・外部呼び出し | 図 |
|---|---|---|---|
| ConfigService.CreateConfigRevision | 共通 B（`config.configs.create`）。`secret_refs` があれば呼び出し元の `secret.versions.access` も要る | project-admin、secret-admin（`secret_refs` があるとき）、ワークロードクラスタ | [あり](#createconfigrevision) |
| ConfigService.DeleteConfigRevision | 共通 B（`config.configs.delete`） | ワークロードクラスタ | [あり](#deleteconfigrevision-と-gc) |
| ConfigService.GetConfigRevision | 共通 B（`config.configs.read`） | project-admin（クラスタ解決）、ワークロードクラスタ | 表のみ |
| ConfigService.ListConfigRevisions | 共通 B（`config.configs.read`） | project-admin、ワークロードクラスタ | 表のみ |
| ServiceOperatorService.OnProjectServiceEnabled / DescribeCatalog | 共通 C | iam-admin | [あり](#project-の有効化) |

- シークレットの値を返す RPC はありません。値の正本は [Secret Service](./secret.md) で、config-admin は `secret_refs` の指す版を **呼び出し元のトークンで** 読み、K8s Secret に複写します（ADR-0153）。複写した K8s Secret は読み戻しません。読むのは Pod（Orchestrator が `envFrom` で注入）だけです。
- config-admin は Secret を読むための資格情報や内部 RPC を持ちません。
- 権限キーの定義は `services/config/permissions.go`。`OnProjectDeleted` / `OnEnvironmentDeleted` は実装していません。ConfigRevision と Secret は Environment の Namespace にあり、Application 側の削除処理が Namespace ごと消すためです。

## クラスタの振り分け

Environment は Project に割り当てられたワークロードクラスタ上にあり、config-admin は DB を持たないので、リクエストごとに project-admin へクラスタを聞いて K8s クライアントの向き先を決めます。手順は [共通 E](./00-common-flows.md#共通-e-ワークロードクラスタの振り分け) のとおりです。以降の図では、この問い合わせを省いています。

- 認可は常にリクエストの `project_id` に対して行い、その後で Environment がその Project のものか確認します。権限のない呼び出し元には、ID の存在を漏らしません（`connect_server.go` の `requirePermission`）。
- 別 Project の Environment は、存在しないものと同じ `NotFound` で返します（`envensure.ErrProjectMismatch` を `ErrConfigRevisionNotFound` に写像）。

## CreateConfigRevision

参照している値を先にすべて読み、次のリビジョン番号を採番して、K8s Secret → CRD の順に書きます。複数オブジェクトにまたがりトランザクションが無いので、書く順序と後始末で整合を保ちます。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant T as Traefik (public)
    participant CA as config-admin
    participant PA as project-admin
    participant SA as secret-admin
    participant K as ワークロードクラスタ<br/>(kube API)
    participant AW as audit-writer

    C->>T: CreateConfigRevision(project, environment, config_name,<br/>data, secret_refs, database_refs, kv_refs)
    T->>CA: 共通 A
    CA->>CA: 共通 B (config.configs.create)
    CA->>CA: 入力検証 (名前・キー・サイズ・各 refs)
    CA->>PA: GetEnvironment (Environment の存在確認)
    CA->>K: Environment CRD を冪等に作成 (envensure.Ensure)
    alt Namespace が未作成 (Orchestrator が未処理)
        CA-->>C: Unavailable (再試行可)<br/>NamespaceReady 条件の理由を添える
    end
    CA->>K: database_refs の Database と kv_refs の KVStore が<br/>同じ Namespace に存在するか確認
    alt 存在しない
        CA-->>C: InvalidArgument
    end
    opt secret_refs がある
        alt CONFIG_ADMIN_SECRET_PLATFORM_ADDR が未設定
            CA-->>C: Unavailable
        else Authorization ヘッダーが無い
            CA-->>C: Unauthenticated
        end
        loop 参照している (secret, version) ごとに 1 回
            CA->>T: AccessSecretVersionOnBehalf (内部entryPoint。config のトークンで呼び、<br/>呼び出し元のトークンを Minerva-Subject-Authorization で渡す)
            T->>SA: 共通 A
            SA-->>CA: 値 (呼び出し元のトークンを検証し、権限確認・監査・レート制限は呼び出し元に対して)
        end
        alt 1 つでも失敗 / UTF-8 でない・NUL を含む / 合計サイズ超過
            CA-->>C: エラー (何も作らない)
        end
    end
    CA->>K: 同じ config の既存リビジョンを List → 最大 + 1
    opt secret_refs がある
        CA->>K: Secret "cfg-<config>-<n>" を Create (不変・上書きしない)
        alt 名前が既存
            CA->>K: 対応する ConfigRevision があるか確認
            Note over CA,K: CRD が無く、Secret が 2 分以上前のもの = 途中で止まった<br/>Create の残骸 → 削除して作り直す。<br/>それ以外は Aborted (競合)
        end
    end
    CA->>K: ConfigRevision "<config>-<n>" を Create
    alt 同名が先に作られていた
        CA->>K: 自分が作った Secret を削除 (補償)
        CA-->>C: Aborted (再試行可)
    end
    CA-)AW: 監査 config.configs.create (共通 D)<br/>キー名のみ。値は記録しない
    CA-->>C: ConfigRevision
```

押さえておく点:

- **fail-closed**。すべての参照を読めるまで、何も書かない。
- **版は固定**。`latest` は指定できない。後で版を無効化・破棄しても、複写済みの値は残る。
- **内部 RPC で読む**（[ADR-0156](../../adr/0156-config-reads-secret-values-on-the-users-behalf-over-an-internal-rpc.md)）。`CONFIG_ADMIN_SECRET_PLATFORM_ADDR` は Traefik の内部 entryPoint。MCP クライアントのトークンは `AccessSecretVersion` を呼べないが、`secret_refs` は指定できる。
- **Secret Service のエラー**は文面を引き継がず、`PermissionDenied`・`FailedPrecondition`（無効・破棄した版）・`ResourceExhausted`・`Unavailable` などに写し替える。存在しない版は `InvalidArgument`。
- **K8s Secret を先に書く**。CRD を先に作ると、Release がそのリビジョンを参照した瞬間に存在しない Secret を指してしまうため。
- **競合は楽観的**。リビジョン番号は `List` の最大値 + 1 で、同名の CRD が先に作られたら `Aborted` を返し、呼び出し側が再試行する。ロックは使わない。
- **失敗時に Secret が残りうる**。CRD の作成失敗時は補償で削除するが、補償自体が失敗した場合や、Secret の後でプロセスが落ちた場合は孤児 Secret が残る。これは次節の GC が回収する。
- **database_refs は参照だけ**。Database の資格情報そのものはここに入らない。Orchestrator が Pod 生成時に、Database の Secret を指す `secretKeyRef` を環境変数に展開する。同じ Environment の Database だけを許す。

## DeleteConfigRevision と GC

手動削除と定期 GC は、どちらも `removeRevision`（Secret → CRD の順）を使います。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant CA as config-admin
    participant K as ワークロードクラスタ<br/>(kube API)
    participant AW as audit-writer

    C->>CA: DeleteConfigRevision(project, environment, name)
    CA->>CA: 共通 B (config.configs.delete)
    CA->>K: Environment CRD を読み、その Project のものか確認<br/>ConfigRevision を取得
    alt Environment が無い・別 Project のもの・Revision が無い
        CA-->>C: NotFound (どれも同じ応答)
    end
    CA->>K: Release を List し ConfigRef を照合
    alt Release が参照している
        CA-->>C: FailedPrecondition (そのリビジョンを使う Release がある)
    end
    CA->>K: Secret を削除
    CA->>K: ConfigRevision を削除
    CA-)AW: 監査 config.configs.delete (共通 D)
    CA-->>C: 空の応答

    loop GC (config-admin 内、GCInterval ごと)
        CA->>K: 全クラスタについて (クラスタごとにタイムアウトを分ける)<br/>ConfigRevision と Release を全件 List (ページング)
        CA->>CA: config ごとに新しい順に KeepPerConfig(既定 10) 件を除外<br/>Release が参照するものも除外 (Rollback 先を守る)
        CA->>K: 対象の Secret → CRD を削除
        CA->>K: Environment ごとに管理下の Secret を List
        CA->>K: どの ConfigRevision も参照せず、作成から 1 時間以上の Secret を削除
    end
```

- **削除順は Secret → CRD**。Secret の削除に失敗しても完全なリビジョンが残るだけ。CRD を先に消すと、値が残るのに再試行の手がかりが消えるため。
- GC は 1 クラスタが固まっても他に影響しないよう、クラスタごとにタイムアウトを持つ。失敗は集めて返すだけで、掃除は止めない（`services/config/gc.go`）。
- 孤児 Secret の猶予は GC が 1 時間、Create の再試行時の置き換えが 2 分。前者は「Create が進行中かもしれない」安全側の値。
- GC は Environment の Namespace 内の Secret だけを List する。クラスタ全体の Secret 読み取り権限は持たない（IMP-14）。
- GC は各レプリカのループで、リーダー選出はない。同時に走っても、削除は冪等で `NotFound` を無視するだけなので安全側に倒れる。

## Project の有効化

Config は Project ごとに有効化するオプトインのサービスです（ADR-0076）。

```mermaid
sequenceDiagram
    autonumber
    participant PA as project-admin
    participant CA as config-admin<br/>(ServiceOperatorService)
    participant IA as iam-admin<br/>(IamPlatformAdminService)

    PA->>CA: OnProjectServiceEnabled(project_id)<br/>operator_endpoint を動的に dial (共通 C)
    CA->>CA: 信頼済みサービスか検査
    CA->>IA: 自分のサービスグループへ<br/>"project.environments.reader" を付与<br/>(付与先は呼び出し元トークンから IAM が解決)
    IA-->>CA: 付与済み (AlreadyExists は成功扱い)
    CA-->>PA: 成功
```

- この権限があるので、config-admin は project-admin の `GetEnvironment`（テナント RPC）を呼べる。
- `DescribeCatalog` は IAM（信頼済みサービス）か Operator だけが呼べる。依存は `iam`・`application` が HARD、`database`・`kv`・`secret` が SOFT。

## 利用側（このサービスの外）

config-admin は ConfigRevision を作るだけです。どこで使われるかは次のとおりです。

| 利用者 | 使い方 | 場所 |
|---|---|---|
| release-admin | Release の `ConfigRef` に ConfigRevision 名を保持する。作成時に config-admin は呼ばない | `services/release/release_service.go` |
| orchestrator | Release / Job / Function Version の `ConfigRef` から ConfigRevision を読み、Pod の環境変数と `envFrom`（Secret）に展開する | `services/orchestrator/application_workload.go`、`application_rollout.go` |

詳細は [application-release.md](./application-release.md) と [function.md](./function.md) を参照します。

## 根拠

| 内容 | 場所 |
|---|---|
| RPC ハンドラと認可・エラー写像 | `services/config/connect_server.go` |
| 採番・Secret 先書き・孤児の置き換え・削除 | `services/config/config_service.go` |
| Secret ストア（K8s Secret・不変・List） | `services/config/secret_store.go` |
| `secret_refs` の解決とエラーの写し替え | `services/config/secret_refs.go`（`resolveSecretRefs`、`PlatformSecretAccessor`） |
| GC | `services/config/gc.go` |
| 監査イベント | `services/config/audit.go` |
| Project 有効化と DescribeCatalog | `services/config/service_operator_server.go` |
| Environment の確認・CRD の冪等作成 | `pkg/envensure/` |
| クラスタ振り分け | `pkg/kubeclient/interceptor.go`、`cluster_lookup.go` |
| 配線 | `cmd/config-admin/main.go` |
