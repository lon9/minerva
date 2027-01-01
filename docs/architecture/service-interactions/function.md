# Function

最終確認: 2026-11-21（main の `216d905a` 時点のコード）

Function Service（`function-admin`）と、実体を作る Orchestrator の `FunctionReconciler`、ソースからのデプロイを仕上げる `DeployReconciler`（build-controller 内）、PubSub トリガーを配る `function-trigger-dispatcher`、公開エンドポイントの認証を行う `workload-auth` の連携を図にします。
共通の認証・認可・記録は [00-common-flows.md](./00-common-flows.md) を参照します。Build の実行そのものは [build.md](./build.md)、Topic / Subscription と資格情報は [pubsub.md](./pubsub.md) を参照します。

## 先に押さえる構造

`function-admin` は DB を持ちません。正本は、環境の Namespace にある **Function CRD** と **FunctionVersion CRD** です（`services/function/function_service.go` の `Service` のコメント）。

| 役割 | 担当 | 呼ぶ相手 |
|---|---|---|
| Function / FunctionVersion の作成・更新・削除、有効化、ソースからのデプロイ開始、エンドポイントの試し呼び出し | function-admin（`FunctionService`） | IAM Authz、Project Service、Project Platform（クォータ）、Kubernetes API、Function の公開エンドポイント |
| Function を Knative Configuration・Traefik の経路・CronJob に変換し、状態を書き戻し、通知 | Orchestrator（`FunctionReconciler`） | Kubernetes API、notification-worker |
| Build が成功したら FunctionVersion を作って有効化する | build-controller（`DeployReconciler`） | Kubernetes API、notification-worker |
| PubSub トリガーのメッセージを Function に配る | function-trigger-dispatcher | PubSub Service、NATS、Function（クラスタ内） |
| 公開エンドポイント（IAM モード）の認証・認可 | workload-auth（Traefik の ForwardAuth 先） | IAM Authz |
| 定期実行の 1 回分の HTTP 呼び出し | function-invoker（CronJob の Pod） | Function（クラスタ内） |

重要な点が 4 つあります。

- `function-admin` と Orchestrator は **gRPC で互いを呼びません**。Function CRD を介して連携します。Knative の Configuration と Traefik の経路を作るのは Orchestrator だけです。
- **有効化は `Function.spec.activeVersionRef` の書き換えだけ**です。デプロイもロールバックも同じ操作で、Function Service は FunctionVersion が Ready になるのを待ちません。
- `DeployFunction` は Build を起こして **すぐ戻ります**。FunctionVersion の作成と有効化は、Build 成功後に build-controller が行います。
- `function-admin` は **通知を送りません**。監査ログだけを記録します。`function.deployed` / `function.failed` は Orchestrator と `DeployReconciler` が送ります。

Environment を持つ RPC は、最初の kube 呼び出しの前に project-admin へクラスタを問い合わせます（[共通 E](./00-common-flows.md#共通-e-ワークロードクラスタの振り分け)）。以降の表の「他サービス呼び出し」は、この問い合わせを除いた呼び出しを指します。

## RPC 一覧

### `FunctionService`（テナント向け）

| RPC | 認可（permission_key） | 他サービス呼び出し | 図 |
|---|---|---|---|
| CreateFunction | `function.functions.create` | Project Service（環境の確認）、Project Platform（クォータ） | [あり](#function-の作成) |
| DeleteFunction | `function.functions.delete` | Project Platform（クォータ返却） | [あり](#function-の削除と-project-削除) |
| DeployFunction | `function.versions.create`と`function.versions.update` | なし（Build CRD を書く。Build Service の処理は同じプロセス内） | [あり](#ソースからのデプロイ) |
| CreateFunctionVersion | `function.versions.create` | なし | [あり](#バージョンの作成と有効化) |
| ActivateFunctionVersion | `function.versions.update` | なし | [あり](#バージョンの作成と有効化) |
| InvokeFunction | `function.functions.invoke` | Function の公開エンドポイント（Traefik 経由） | [あり](#invokefunction管理画面からの試し呼び出し) |
| UpdateFunction | `function.functions.update` | なし | 表のみ（制約は下記） |
| GetFunction / ListFunctions | `function.functions.read` | なし | 表のみ |
| GetFunctionVersion / ListFunctionVersions | `function.versions.read` | なし | 表のみ |
| GetFunctionSource | `function.sources.read` | なし | 表のみ（Inline ソースだけ。ソースはコードそのものなので writer 階層の権限） |

UpdateFunction の主な制約（`function_service.go` の `updateOnce`）:

- 変更できるのは `settings` 配下だけ。名前は変えられない。`activeVersionRef` には触れない。
- etag が古いと拒否する。Orchestrator も同じ Function を書くため、書き込みが衝突したら読み直して再試行する。

### `FunctionPlatformService` / `FunctionPlatformAdminService`（内部）

| RPC | 呼び出し元の制限 | 備考 |
|---|---|---|
| VerifyFunctionOwnership | 信頼済みサービス（`iam`、`workloadobs`、自動化） | Function がその Project の環境にあるかだけを返す。Function 自体は返さない。Workload Identity の Binding を作る前に IAM が呼ぶ（[iam.md](./iam.md)） |
| ListFunctionsAcrossProjects | Operator または信頼済みサービス（自動化） | 全 Project 横断の一覧 |

### `ServiceOperatorService`（内部）

| RPC | 呼び出し元の制限 | 備考 |
|---|---|---|
| OnProjectServiceEnabled | Project Service（信頼済みサービス） | Function 用サービスグループに、環境の読み取りロールと PubSub の subscriber ロールを付与する（呼び出し側の流れは [project.md](./project.md)） |
| DescribeCatalog | IAM または Operator | 権限とロールの宣言を返す |

## Function の作成

`function-admin` は、環境の Namespace を確認し、名前を予約し、ホスト名を決め、クォータを確保してから、Function CRD を 1 つ書きます。この時点では何も動きません。FunctionVersion を有効化するまで、Orchestrator は経路もワークロードも作りません。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant FA as function-admin
    participant P as project-admin<br/>(GetEnvironment)
    participant PP as Project Platform<br/>(ReserveQuota)
    participant K as Kubernetes API
    participant O as Orchestrator<br/>(FunctionReconciler)

    C->>FA: CreateFunction(project_id, environment_id, name, settings)<br/>(共通 A・共通 B: function.functions.create)
    FA->>FA: 名前・設定を検証し、既定値を補う
    FA->>P: GetEnvironment(project_id, environment_id)
    P-->>FA: 環境 (Project が違えば NotFound 扱い)
    FA->>K: Environment CRD を作成 (無ければ)
    alt Namespace が未準備
        FA-->>C: 再試行可能なエラー (NamespaceNotReady)
    end
    FA->>K: 同名の Function / Application が無いか確認
    FA->>K: 名前を予約 (namereserve)
    FA->>K: ホスト名ラベルを選ぶ (hostalloc)
    FA->>PP: ReserveQuota(kind=function, delta=1)
    alt 上限超過 / Project が非アクティブ
        PP-->>FA: ResourceExhausted / FailedPrecondition
        FA->>K: 名前の予約を解放
        FA-->>C: 上限エラー / 状態エラー
    end
    FA->>K: Function CRD を作成
    alt 作成または予約の紐付けに失敗
        FA->>PP: ReserveQuota(delta=-1) で返却
        FA->>K: 名前の予約を解放
    end
    FA-)FA: 監査イベント function.functions.create (共通 D)
    FA-->>C: Function (status は空)

    Note over O,K: ここから非同期 (Function CRD の変更で起動)
    K-)O: Function 作成イベント
    O->>K: ServiceAccount を作成 (Pod のトークンの発行先)
    O->>K: status.hostname と Ready=False (NoActiveVersion) を書く
```

押さえておく点:

- **クォータの単位**は Function 1 つにつき 1。Project Platform の `ReserveQuota` を呼ぶ。返却の失敗はログに残すだけで、リクエストは失敗させない（次の Project 削除まで確保されたままになる）。
- **名前の予約**は、同名の Function / Application が同時に 2 つ作られないようにする仕組み。ホスト名も同じ名前から作る。先に作られた方が優先で、後から来た方は Orchestrator が `HostnameConflict` にして経路を作らない（`function_ingress.go` の `losesHostname`）。
- Orchestrator は Knative が無い（`PLATFORM_KNATIVE_ENABLED` オフ）クラスタでは `FunctionReconciler` の代わりに `FunctionUnavailableReconciler` が動き、`KnativeUnavailable` と書くだけになる。

## ソースからのデプロイ

`DeployFunction` は Build を起こすだけで、その場では何も有効化しません。「Build が成功したら FunctionVersion を作って有効化する」という意図を、Build の annotation に書いておきます。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant FA as function-admin
    participant K as Kubernetes API
    participant BC as build-controller<br/>(BuildReconciler)
    participant DR as build-controller<br/>(DeployReconciler)
    participant O as Orchestrator<br/>(FunctionReconciler)
    participant NW as notification-worker

    C->>FA: DeployFunction(project_id, environment_id, function_id,<br/>source, runtime, entry_point, container, config_ref)<br/>(共通 A・共通 B: function.versions.create、function.versions.update)
    FA->>FA: ソース・runtime・entry_point を検証
    alt tarball ソース
        FA-->>C: InvalidArgument (Build Pod が未対応)
    end
    FA->>K: Function を取得 (存在確認)
    FA->>K: Build を作成 (build.Service.TriggerBuild をプロセス内で呼ぶ)<br/>annotation function-deploy に意図 (function_id, entry_point, ...) を記録<br/>git / inline は Buildpacks (function プロファイル)
    FA-)FA: 監査イベント function.functions.deploy (共通 D)
    FA-->>C: build_id (すぐ返す)

    Note over BC,K: Build の実行は build.md を参照 (数分かかる)
    BC->>K: Build.status を Succeeded / Failed / Cancelled に更新

    K-)DR: Build の変更イベント
    alt Succeeded かつ未デプロイ
        DR->>K: FunctionVersion を作成 (名前は Build 名から決まる。再実行しても 2 つにならない)
        DR->>K: Function.spec.activeVersionRef を新バージョンに書き換え<br/>(有効なバージョンの Build の方が新しければ書き換えない)
        DR->>K: Build に function-deployed annotation を付ける (最後)
    else Failed / Cancelled
        DR->>K: Build に function-deploy-failed annotation を付ける (先)
        DR-)NW: function.failed (reason / message、1 回だけ)
    end

    Note over O,K: ここから Orchestrator (次の節)
    K-)O: Function の変更イベント
```

押さえておく点:

- **Build は function-admin が作りますが、実行は build-controller** です。`function-admin` は `build.Service` をライブラリとして持ち、Build CRD を直接書きます（`cmd/function-admin/main.go`）。`FUNCTION_ADMIN_REGISTRY_HOST` が未設定だと `DeployFunction` は `UNIMPLEMENTED` を返し、手動の経路（Build を作ってから `CreateFunctionVersion` と `ActivateFunctionVersion`）を案内する。
- **すべての手順が冪等**で、Build への印を最後に付けるため、途中で止まっても再実行で完了する。失敗の通知は逆に、印を先に付けてから送る。クラッシュすると通知は失われるが、重複はしない。
- **遅れて完了した古い Build は有効化しない**。有効なバージョンの Build の方が新しければ、古いコードに戻してしまうため `activeVersionRef` を書き換えない（`deployer.go` の `activeVersionIsFromNewerBuild`）。
- Inline ソースは `TriggerBuild`（Build Service の RPC）では拒否され、`DeployFunction` だけが受け付ける（ADR-0114、[build.md](./build.md)）。

## バージョンの作成と有効化

手動の経路です。`DeployFunction` を使わず、すでにあるイメージの Build から FunctionVersion を作ります。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant FA as function-admin
    participant K as Kubernetes API
    participant O as Orchestrator<br/>(FunctionReconciler)
    participant NW as notification-worker

    C->>FA: CreateFunctionVersion(function_id, build_id, entry_point, container, config_ref)<br/>(共通 A・共通 B: function.versions.create)
    FA->>K: Function と Build を取得
    alt Build が Application のもの / 成功していない / イメージが無い
        FA-->>C: InvalidArgument / FailedPrecondition / NotFound
    end
    FA->>K: FunctionVersion を作成 (Function を所有者にする。不変)
    FA->>K: Build がまだあるか再確認
    Note right of FA: Build の保持期限による削除と競合するため。<br/>消えていたら Version を Failed にして NotFound
    FA-)FA: 監査イベント function.versions.create (共通 D)
    FA-->>C: FunctionVersion (トラフィックはまだ受けない)

    C->>FA: ActivateFunctionVersion(function_id, function_version_id)<br/>(共通 A・共通 B: function.versions.update)
    FA->>K: Function.spec.activeVersionRef = function_version_id
    alt 書き込みが衝突
        FA-->>C: Conflict (クライアントが再試行)
    end
    FA-)FA: 監査イベント function.versions.activate (共通 D)
    FA-->>C: Function

    Note over O,K: ここから非同期 (Function の変更で起動。ロールバックも同じ)
    K-)O: Function 更新イベント
    O->>K: ServiceAccount を確認
    O->>K: Build からイメージ参照、ConfigRevision から設定を取得
    alt Build にイメージが無い / ConfigRevision が無い
        O->>K: Function.status に BuildMissing / ConfigNotFound
    end
    O->>K: Knative Configuration を作成・更新 (テンプレートが変わったときだけ。新しい Revision ができる)
    K-)O: Configuration の状態変化
    O->>K: FunctionVersion.status を Pending → Ready / Failed に更新
    opt Ready になった
        O->>K: Function.status.currentVersionRef を進める
        O->>K: 前の Ready なバージョンを Superseded にする
        O->>K: 経路を新しい Revision に向ける (別図)
        O->>K: 古い Revision と古い FunctionVersion を削除 (保持数を超えた分)
    end
    O-)NW: function.deployed / function.failed (Version の phase が変わったとき)
```

押さえておく点:

- **トラフィックは `currentVersionRef` に従います**。有効化した直後は `activeVersionRef` だけが変わり、新しい Revision が Ready になるまで経路は古い Revision に向いたままです。デプロイ中も止まりません（`function_reconciler.go` の `setStatus`）。
- Pod の起動失敗（root で動かせないイメージ、Pod の crash loop）は、Knative が「準備中」のままにするため、Orchestrator が Pod を見て `Pending` のまま理由だけを詳しくする（`diagnosePreparing`）。
- 通知は FunctionVersion の phase が **変わったとき** だけ。Ready や Failed のまま再収束しても重複しない。

## 公開エンドポイントと呼び出し

Orchestrator は Function が Ready になると、Traefik の経路を 2 つ作ります。

| 経路 | 入口 | 認証 | 使う側 |
|---|---|---|---|
| 公開 | `apps` entryPoint、`<ホスト名>.<apps ドメイン>` | IAM モード（既定）は `workload-auth`。`PUBLIC` は認証なし | 外部のクライアント、InvokeFunction |
| クラスタ内 | `fninternal` entryPoint、`<function-id>.<namespace>.svc` | なし（境界は Environment の NetworkPolicy） | 定期実行の Pod、トリガー配信 |

```mermaid
sequenceDiagram
    autonumber
    participant C as 呼び出し元
    participant T as Traefik<br/>(apps entryPoint)
    participant WA as workload-auth
    participant IA as iam-authz<br/>(CheckPermission)
    participant F as Function の Pod<br/>(Knative Revision)

    C->>T: HTTPS (Host: <hostname>, Authorization: Bearer JWT)
    T->>T: X-Minerva-Principal-Id を消す → レート制限 → body 上限 (10 MiB)
    Note over T: 拒否されたリクエストは認証の前に止まる。<br/>ゼロにスケールした Function を起こさない
    alt IAM モード
        T->>WA: ForwardAuth /function/projects/<project_id> (Authorization を転送)
        WA->>WA: JWT をローカルで検証 (JWKS)
        alt Bearer 無し / 検証失敗
            WA-->>T: 401
            T-->>C: 401
        end
        WA->>WA: 結果のキャッシュを確認 (許可 30 秒 / 拒否 5 秒)
        opt キャッシュに無い
            WA->>IA: CheckPermission(project_id, principal, function.functions.invoke)
            IA-->>WA: allowed
        end
        alt 拒否
            WA-->>T: 403
            T-->>C: 403
        else IAM に聞けない
            WA-->>T: 503 (fail-closed)
            T-->>C: 503
        end
        WA-->>T: 200 + X-Minerva-Principal-Id
    end
    T->>F: リクエスト (X-Minerva-Principal-Id 付き)
    F-->>T: 応答
    T-->>C: 応答
```

押さえておく点:

- **`workload-auth` は Traefik の ForwardAuth ですが、共通 A の `iam-authz` ではありません**。Project ID は、Orchestrator が Middleware に書いたアドレスのパスから決まり、クライアントは選べない（`function_ingress.go` の `buildFunctionAuth`）。IAM モードで `workload-auth` のアドレスが未設定のときは、経路を作らず公開しない（fail-closed）。
- 呼び出しに必要な権限は `function.functions.invoke`。`function.invoker` ロールだけがこの権限を持ち、他は何も読み書きできない（`permissions.go`）。
- 環境が停止中（suspended）の間は、公開経路・定期実行の CronJob を外す。再開すると戻る（DES-20）。
- カスタムドメインは `Function.status.route` を見て同じ Middleware の並びを使う（ADR-0112）。

## InvokeFunction（管理画面からの試し呼び出し）

`function-admin` が、呼び出し元のトークンをそのまま使って、Function の **公開エンドポイント** を叩きます（ADR-0113）。内部経路は使いません。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant FA as function-admin
    participant K as Kubernetes API
    participant T as Traefik<br/>(apps entryPoint)
    participant WA as workload-auth
    participant F as Function の Pod

    C->>FA: InvokeFunction(function_id, method, path, headers, body)<br/>(共通 A・共通 B: function.functions.invoke)
    FA->>FA: method・path・headers・body (1 MiB まで) を検証<br/>Host / Authorization / X-Minerva-* は捨てる
    FA->>K: Function を取得
    alt status.hostname が空
        FA-->>C: FailedPrecondition (まだ公開されていない)
    end
    alt IAM モードなのに Bearer が無い
        FA-->>C: Unauthenticated
    end
    FA->>T: HTTPS を 1 つのアドレスに接続し、Host と SNI は Function のホスト名<br/>(Authorization は呼び出し元のもの、リダイレクトは追わない)
    T->>WA: ForwardAuth (前の図と同じ)
    T->>F: リクエスト
    F-->>T: 応答
    T-->>FA: 応答 (本文は 1 MiB で切る)
    FA-)FA: 監査イベント function.functions.invoke (共通 D、クエリは含めない)
    FA-->>C: status_code, headers, body, truncated, duration_ms
```

押さえておく点:

- **Function が返した HTTP ステータスはデータ**で、そのまま `status_code` に入る。RPC のエラーになるのは、届けられなかったとき（接続失敗は `Unavailable`、タイムアウトは `DeadlineExceeded`）だけ。
- タイムアウトは Function 自身のタイムアウトに、コールドスタート用の 30 秒を足し、5 分で頭打ちにする。
- `FUNCTION_ADMIN_INVOKE_ADDR` が未設定だと、この RPC は `FailedPrecondition` を返す。

## トリガー

Function の `spec` には 2 種類のトリガーを書けます（ADR-0110）。

### 定期実行（schedule）

Orchestrator が、スケジュール 1 つにつき CronJob を 1 つ作ります。CronJob の Pod が `function-invoker` で、クラスタ内の経路を 1 回呼び、2xx 以外なら失敗として終わります。

```mermaid
sequenceDiagram
    autonumber
    participant O as Orchestrator<br/>(FunctionReconciler)
    participant K as Kubernetes API
    participant CJ as CronJob コントローラ
    participant I as function-invoker<br/>(Pod)
    participant T as Traefik<br/>(fninternal)
    participant F as Function の Pod

    O->>K: CronJob を作成・更新・削除 (有効なバージョンがあるときだけ。環境が停止中なら削除)
    CJ->>K: 時刻が来たら Job を作る (同時実行は禁止、再試行はしない)
    K->>I: Pod を起動 (トークン無し、gVisor)
    I->>T: HTTP (Host: <function-id>.<namespace>.svc, メソッド・パス・ヘッダー・本文)
    T->>F: リクエスト (認証なし)
    F-->>T: 応答
    T-->>I: 応答
    alt 2xx
        I-->>K: 成功で終了
    else それ以外
        I-->>K: 失敗で終了 (Job の履歴に残る。次の時刻が再試行になる)
    end
```

### PubSub トリガー

`function-trigger-dispatcher` が、Function の PubSub トリガーを **クラスタ全体で 1 か所に集めて** 配信します。Orchestrator は関与しません。

```mermaid
sequenceDiagram
    autonumber
    participant K as Kubernetes API
    participant D as function-trigger-dispatcher
    participant PS as pubsub-admin
    participant N as NATS (JetStream)
    participant T as Traefik<br/>(fninternal)
    participant F as Function の Pod

    K-)D: Function の追加・削除・spec 変更 (Informer)
    D->>D: トリガーの一覧を作り直し、起動・停止・再起動 (一定間隔の再同期もある)
    D->>PS: ListTopics / ListSubscriptions (名前を ID に解決)
    alt 見つからない
        D->>K: Function.status.triggers に SubscriptionNotFound
        Note over D: 作られるまで再試行する
    end
    D->>PS: IssueCredentials(role=SUBSCRIBER, 新しい NKey, 短い TTL)
    PS-->>D: ユーザー JWT と NATS のアドレス
    D->>N: 接続して Consumer を開く
    D->>K: Function.status.triggers に Running
    loop 配信
        D->>N: メッセージを取得
        D->>T: POST (CloudEvents のバイナリモード)
        T->>F: リクエスト (認証なし)
        F-->>T: 応答
        alt 2xx
            D->>N: ack
        else それ以外
            D->>N: nak (Consumer が再配信。最大回数を超えたら捨てる)
        end
    end
    Note over D: 資格情報の期限の少し前に、新しい資格情報で接続し直す
```

押さえておく点:

- **dispatcher は特別な経路を持たない普通の subscriber** です。`OnProjectServiceEnabled` が Function 用サービスグループに付けた `pubsub.subscriber` ロールで、PubSub の `IssueCredentials` を通ります（共通 B。ADR-0110）。
- 配信は **少なくとも 1 回**。同じメッセージが重複して届き得る。
- 状態（`Running` / `SubscriptionNotFound` / `Error`）は dispatcher が Function の `status.triggers` に書く。Orchestrator は書かない。

## Function の削除と Project 削除

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant FA as function-admin
    participant PP as Project Platform<br/>(ReserveQuota)
    participant K as Kubernetes API
    participant O as Orchestrator<br/>(FunctionReconciler)

    C->>FA: DeleteFunction(function_id)<br/>(共通 A・共通 B: function.functions.delete)
    FA->>K: Function を取得して削除 (Function CRD だけ)
    alt この呼び出しが実際に削除した
        FA->>PP: ReserveQuota(kind=function, delta=-1)
    end
    FA-)FA: 監査イベント function.functions.delete (共通 D)
    FA-->>C: 成功
    K->>K: 所有者参照をたどって FunctionVersion、ServiceAccount、CronJob、Knative Configuration、Traefik の経路を削除 (ガベージコレクション)
    Note over O: 削除中の Function は Orchestrator が何もしない
```

- Function Service は **削除の後始末を自分で行いません**。Function が所有するものはすべて所有者参照を持ち、Kubernetes が消します（`DeleteFunction` のコメント）。
- **Project 削除に専用のハンドラはありません**。Application の `OnProjectDeleted` が Environment を消すと、Namespace ごと Function が消えます。クォータは Project Service が自分で解放します。Function は Application を CLEANUP 依存として宣言しているため、Application を有効にしていない Project でもこの呼び出しは行われます（`service_operator_server.go` の `lifecycleSpec`）。Application 側の削除処理は [application-release.md の「Project 削除時の後始末」](./application-release.md#project-削除時の後始末)にあります。
- 同時に 2 つの削除が来ても、クォータを返すのは実際に削除した方だけ（NotFound のときは返さない）。

## 根拠

| 内容 | 場所 |
|---|---|
| Function の作成・更新・削除・取得 | `services/function/function_service.go` |
| FunctionVersion の作成・有効化、Build の再確認 | `services/function/version_service.go` |
| DeployFunction、デプロイの意図の annotation | `services/function/deploy.go` |
| Build 成功後の FunctionVersion 作成と有効化、失敗通知 | `services/function/deployer.go`、`cmd/build-controller/main.go`（配線） |
| クォータの確保と返却 | `services/function/quota.go` |
| 認可・監査・エラーの写像 | `services/function/connect_server.go`、`services/function/audit.go` |
| 権限キーとロール | `services/function/permissions.go` |
| InvokeFunction | `services/function/invoke.go`、`services/function/invoke_http.go`、`services/function/connect_server.go` |
| Platform の内部 RPC と呼び出し元の制限 | `services/function/platform_server.go`、`services/function/platform_admin_server.go`、`services/function/platform_binding.go` |
| Project でサービスを有効にしたときの権限付与、依存の宣言 | `services/function/service_operator_server.go` |
| Namespace の確認と Environment CRD の作成 | `pkg/envensure/envensure.go` |
| 収束、状態の写像、通知、Version の入れ替え | `services/orchestrator/function_reconciler.go`、`function_notify.go`、`function_revisions.go`、`function_versions.go` |
| Knative Configuration の組み立て | `services/orchestrator/function_workload.go` |
| Traefik の経路・Middleware、ホスト名の競合、停止中の扱い | `services/orchestrator/function_ingress.go` |
| 定期実行の CronJob | `services/orchestrator/function_schedule.go`、`services/function/invoker/invoker.go`、`cmd/function-invoker/main.go` |
| Knative が無いクラスタでの扱い | `services/orchestrator/function_unavailable.go` |
| 公開エンドポイントの認証 | `services/workloadauth/handler.go`、`cmd/workload-auth/main.go` |
| PubSub トリガーの配信 | `services/function/trigger/`（`specs.go`、`syncloop.go`、`manager.go`、`connector.go`、`delivery.go`、`status.go`）、`cmd/function-trigger-dispatcher/` |
| 呼び先の配線 | `cmd/function-admin/main.go` |

本書では確認していない点: Traefik での `function-admin` の経路、`function-admin` を呼ぶ側のクライアント（CLI / SDK / Console）、複数のワークロードクラスタをまたぐときの Function の扱い（ADR-0097）、Function の Pod が Workload Identity で IAM のトークンを得る流れ（[iam.md](./iam.md) の Workload Identity 交換）、Knative 側の Revision の作成とスケールの詳細、ConfigRevision の作り方（config サービス）。
