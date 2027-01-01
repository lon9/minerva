# Workload Observability Service

最終確認: 2026-11-21（main の `216d905a` 時点のコード）

`workloadobs-admin`（`cmd/workloadobs-admin`、実装は `services/workloadobs`）は、Application / Function のログとメトリクスを、そのワークロードが動いているクラスタの VictoriaLogs と Prometheus から読んで返します。
**DB もコントローラも持たない読み取り専用のサービス**です。状態を持たないので、図にする価値があるのは「どのクラスタのどこへ、どの資格情報で届くか」と「認可と存在確認の順序」です。
共通の認証・認可・記録は [00-common-flows.md](./00-common-flows.md) を参照します。

## RPC 一覧

`workloadobs-admin` は 2 つのリスナーを持ちます。`WorkloadObservabilityService` は public（既定 `:8109`）、`ServiceOperatorService` と `UsageSourceService` は internal 専用（既定 `:8110`）で、public に載せない（ADR-0029）。

| RPC | 認可 | 他サービス・外部呼び出し | 図 |
|---|---|---|---|
| WorkloadObservabilityService.GetWorkloadLogs（server stream） | 共通 B（`workloadobs.logs.read`） | project-admin、application-admin / function-admin、workload クラスタの VictoriaLogs | [あり](#ログの読み取り) |
| WorkloadObservabilityService.QueryWorkloadLogs | 共通 B（`workloadobs.logs.read`） | 同上（follow なしの unary 版） | [あり](#ログの読み取り) |
| WorkloadObservabilityService.GetWorkloadMetrics | 共通 B（`workloadobs.metrics.read`） | project-admin、application-admin / function-admin、workload クラスタの Prometheus | [あり](#メトリクスの読み取り) |
| UsageSourceService.ListSupportedMeters / GetIntervalUsage / GetSnapshot | 信頼済み呼び出し元は `metering` のみ（既定拒否、ADR-0125） | 全 workload クラスタの Prometheus | [あり](#metering-への使用量の提供) |
| ServiceOperatorService.OnProjectServiceEnabled | 共通 C | iam-admin（`IamPlatformAdminService`） | [あり](#project-の有効化) |
| ServiceOperatorService.DescribeCatalog | 共通 C | なし | 表のみ |

- 権限キーは `workloadobs.logs.read` と `workloadobs.metrics.read` の 2 つ。どちらも tier は reader で、`application.*` とは別に決める（ログには機微な値が載りうるため）（`services/workloadobs/permissions.go`）。
- `OnProjectDeleted` は実装していません。Project が消えても持つ状態がないので後始末は要りません。
- 拒否の監査は共通 D の `WithDeniedAudit` が `outcome=denied` で記録する。成功した読み取りは監査しない。

## 全体像

```mermaid
flowchart LR
    C[クライアント<br/>CLI / SDK / Console]
    T[Traefik]
    W[workloadobs-admin]
    PA[project-admin<br/>ProjectService.GetEnvironment]
    AA[application-admin<br/>ApplicationPlatformService]
    FA[function-admin<br/>FunctionPlatformService]
    IA[iam-authz]
    K[(各 workload クラスタの apiserver)]
    VL[VictoriaLogs<br/>monitoring ns]
    PR[Prometheus<br/>monitoring ns]
    M[metering-admin]

    C --> T --> W
    W -- "CheckPermission" --> IA
    W -- "Environment → cluster_id" --> PA
    W -- "VerifyApplication/FunctionOwnership" --> AA
    W --> FA
    W -- "service proxy (GET のみ)" --> K
    K --> VL
    K --> PR
    M -- "UsageSourceService (internal)" --> W
```

- ログとメトリクスは **workload クラスタの apiserver の service proxy**（`/api/v1/namespaces/<ns>/services/<svc>:<port>/proxy/...`）経由で読む（ADR-0099）。クラスタごとの kubeconfig は `kubeclient.Registry` が持ち、資格情報の RBAC は「この 2 つの Service への proxy」だけに絞ってある。
- 接続先の既定は `monitoring` namespace の `victorialogs:9428` と `prometheus:9090`。`WORKLOADOBS_ADMIN_{VICTORIALOGS,PROMETHEUS}_{NAMESPACE,SERVICE,PORT}` で変えられる。
- project-admin / application-admin / function-admin / iam-admin は Hydra の Client Credentials で取った Bearer トークンによる **直接 gRPC**。IAM の認可は node agent の UDS 優先で、だめなら直接 gRPC（共通 B）。

## ログの読み取り

`GetWorkloadLogs` と `QueryWorkloadLogs` は同じ前処理（`planLogs`）を通ります。**順序が設計の要点**で、認可より前には Environment やワークロードの存在を一切明かしません。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant WO as workloadobs-admin
    participant IA as iam-authz
    participant PA as project-admin
    participant OW as application-admin /<br/>function-admin
    participant K as workload クラスタの apiserver
    participant VL as VictoriaLogs

    C->>WO: GetWorkloadLogs(project, environment, workload_kind, workload_id, pod, container, contains, 期間, limit, follow)
    WO->>IA: ① 共通 B (workloadobs.logs.read)
    Note over WO: 拒否なら PermissionDenied (+ denied 監査)。以降の確認は実行しない
    WO->>WO: ② 入力検証: kind と DNS ラベル、contains は 256 バイトまで<br/>LogsQL フィルタを組み立て (値は引用符付き。contains は正規表現エスケープ)
    WO->>WO: ③ 期間の検証: 既定 1 時間・最大 24 時間・保持窓 31 日以内
    WO->>PA: ④ GetEnvironment(project_id, environment_id)
    PA-->>WO: cluster_id
    Note over WO: 見つからない / Project が違う → NotFound<br/>cluster_id は (project, environment) ごとにプロセス内キャッシュ
    opt 存在確認が有効 (APPLICATION_PLATFORM_ADDR が設定済み)
        WO->>OW: ⑤ VerifyApplicationOwnership / VerifyFunctionOwnership
        OW-->>WO: OK / NotFound
        Note over WO: NotFound・InvalidArgument → NotFound
    end
    opt follow = true
        WO->>WO: ⑥ Project ごとの同時 follow 数を確認 (最大 5)<br/>超過なら ResourceExhausted
    end
    WO->>K: ⑦ GET .../services/victorialogs:9428/proxy/select/logsql/query (10 秒でタイムアウト)
    K->>VL: 転送
    VL-->>WO: 行 (新しい方から limit 件、古い順に整列)
    WO-->>C: LogEntry を順に Send
    opt follow = true
        WO->>K: ⑧ GET .../select/logsql/tail (最大 15 分)
        loop 新しい行
            VL-->>WO: 行
            WO-->>C: 履歴の終端より新しい行だけ Send (重複を除く)
        end
    end
```

押さえておく点:

- **フィルタは必ず `namespace` / `workload_kind` / `workload_id` の完全一致から始める**。namespace は `NamespaceName(environment_id)` から作り、呼び出し側の値をそのまま入れない。pod / container も DNS ラベルしか通さない。他の Environment のログは構造上クエリに乗らない（`services/workloadobs/query.go`）。
- **存在確認が無効だと、未知のワークロードは空の結果**になる。起動時に警告ログを出す。確認が有効なときだけ NotFound を返す（IMP-40）。確認は Environment の確認の **後**なので、読めない Environment のワークロードの有無も漏れない。
- **Environment の解決と所属確認は project-admin が兼ねる**。`GetEnvironment` が NotFound、または返った `project_id` が違えば `ErrScopeNotFound` → NotFound。権限不足や障害は NotFound に潰さず、そのまま返す（欠けたロール付与を「存在しない」と誤解しないため）。
- **バックエンドの詳細は返さない**。proxy が非 200、接続失敗、本文の上限超過のどれでも `Unavailable` に丸め、内部アドレスやクエリ文字列を含む詳細はログにだけ残す（`connectError`）。
- **proxy クライアントの安全策**: リダイレクトは追わない（資格情報が狙った先にしか行かない）、本文には上限を付ける（超えたら切らずにエラー）、クライアント側でレート制限をかける。follow は開始時に 1 回だけ数える。
- **proxy の宛先は検証する**。namespace・service は DNS ラベル、port は数字だけ。`/` や `?` で RBAC に無い Service へ向けられないようにする（`ProxyTarget.Validate`）。
- **follow の終了条件**は、15 分経過、クライアント切断、バックエンド失敗、プロセスの停止（SIGTERM で全 follow を打ち切り、HTTP のドレインを待たせない）のどれか。

## メトリクスの読み取り

ログと同じ順序ですが、フィルタの代わりに **固定の PromQL テンプレート**を選びます。呼び出し側が PromQL を送ることはできません。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant WO as workloadobs-admin
    participant IA as iam-authz
    participant PA as project-admin
    participant OW as application-admin /<br/>function-admin
    participant K as workload クラスタの apiserver
    participant PR as Prometheus

    C->>WO: GetWorkloadMetrics(project, environment, kind, workload_id, metric, start, end, step)
    WO->>IA: 共通 B (workloadobs.metrics.read)
    WO->>WO: 入力検証 + metric と kind から PromQL を選ぶ<br/>start / end は必須。期間は最大 7 日、step は 15 秒以上、点数は 11,000 まで
    WO->>PA: GetEnvironment → cluster_id
    opt 存在確認が有効
        WO->>OW: VerifyApplication/FunctionOwnership
    end
    WO->>K: GET .../services/prometheus:9090/proxy/api/v1/query_range
    K->>PR: 転送
    PR-->>WO: 系列
    WO-->>C: MetricPoint (最初の系列、NaN を除く)。何も合わなければ空
```

- 指標は 8 種類: REQUEST_RATE / ERROR_RATE / LATENCY_P50・P95・P99 / CPU_USAGE / MEMORY_USAGE / READY_REPLICAS。
- **Application と Function でクエリの元が違う**。Application のリクエスト系は Traefik のサービス別メトリクス（`traefik_service_*`、Flagger の canary / primary のサービス名にも合わせる）、Function は Knative の `kn_serving_invocation_duration_seconds_*`。CPU・メモリ・レプリカは両方とも cAdvisor と kube-state-metrics から、Pod 名やデプロイ名のパターンだけ変える（`services/workloadobs/query.go`）。
- 値はすべて `namespace` と `workload_id` で絞る。ここも呼び出し側の文字列を PromQL に直接入れず、識別子の検証を通したものだけを使う。

## Metering への使用量の提供

metering-admin が **引く**側で、workloadobs-admin は `compute_cpu` と `compute_memory` の 2 つの interval ソースになります。全 workload クラスタを対象にします。詳しい集め方は [metering.md](./metering.md) の「収集 Tick」にあります。

```mermaid
sequenceDiagram
    autonumber
    participant M as metering-admin
    participant WO as workloadobs-admin<br/>(internal listener)
    participant K as 各 workload クラスタの apiserver
    participant PR as 各クラスタの Prometheus

    M->>WO: GetIntervalUsage(meters, start, end)<br/>Bearer トークン・直接 gRPC (サービス名 metering のみ許可)
    Note over WO: 窓は 1 秒以上 24 時間以下。範囲外は InvalidArgument
    par クラスタごと (並列・各 30 秒でタイムアウト)
        WO->>K: 保持期間を問い合わせ (RetentionSeconds)
        WO->>PR: sum(sum_over_time(paas:usage_rules_heartbeat[窓]))
        alt heartbeat が期待値の 90% 未満 / Prometheus が応答しない
            Note over WO: そのクラスタは PartialFailure にする (値は返さない)
        else 十分
            WO->>PR: sum by (project_id, service)<br/>(sum_over_time(paas:project_cpu_requests_cores[窓])) × 30
            WO->>PR: 同様に paas:project_memory_requests_bytes
        end
    end
    WO-->>M: values + partial_failures + cluster_retentions
```

- 使用量の元は、各クラスタの Prometheus に置いた **recording rule**（評価間隔 30 秒）。`resources.requests` を project_id と service ごとに足したもので、実際の使用量ではなく **要求量**を課金の根拠にしている。
- **「ルールが動いていなかった時間」を 0 と区別するために heartbeat を見る**。窓の中で heartbeat が期待回数の 90% に届かなければ、そのクラスタは「欠測」として PartialFailure に入れる。空の結果を 0 と読ませない。
- 1 クラスタの失敗が他を止めない。失敗したクラスタは `partial_failures` に載り、metering-admin 側が失敗した時間を再試行する。
- `GetSnapshot` は snapshot meter を持たないので常にエラーを返す。

## Project の有効化

```mermaid
sequenceDiagram
    autonumber
    participant PA as project-admin
    participant WO as workloadobs-admin<br/>(ServiceOperatorService)
    participant IA as iam-admin<br/>(IamPlatformAdminService)

    PA->>WO: OnProjectServiceEnabled(project_id)<br/>共通 C
    WO->>WO: RequireTrustedSystemService
    WO->>IA: サービスグループ workloadobs に Environment Reader ロールを付与<br/>(GrantRolesToServiceGroup)
    IA-->>WO: OK
    WO-->>PA: 成功
```

- workloadobs-admin が project-admin を呼んで Environment を引けるのは、このロール付与があるため。付与が無いと `GetEnvironment` が `PermissionDenied` になり、NotFound ではなくそのままエラーで返る。
- 有効化は opt-in（`ENABLEMENT_OPT_IN`）。付与するロールは `svcoperator.EnvironmentReaderRole` だけ。

## 関連: alertmanager-bridge

Alertmanager の webhook を Operator 向け通知に変える別バイナリ（`cmd/alertmanager-bridge`、実装は `services/alertbridge`）。workloadobs とは別物ですが、観測まわりでこの資料に収録する先が他に無いのでここに書きます。

```mermaid
sequenceDiagram
    autonumber
    participant AM as Alertmanager
    participant B as alertmanager-bridge
    participant N as notification-admin<br/>(NotificationPlatformAdminService)

    AM->>B: POST webhook (Authorization: Bearer <token>)
    B->>B: トークンを定数時間で比較 (不一致は 401)<br/>本文は 1 MiB まで
    loop alert ごと (最大 20 件)
        B->>N: SendNotification(scope=OPERATOR, severity, message)<br/>platform-automation の SA・直接 gRPC
    end
    Note over B: 20 件を超えた分は「[ALERTS] N more alerts not listed」の 1 件に畳む
    alt 1 件でも失敗
        B-->>AM: 502 (Alertmanager が group ごと再送する)
    else
        B-->>AM: 200
    end
```

- Traefik には載せない。到達できるのは Alertmanager の Pod だけ（NetworkPolicy）で、そのうえで Bearer トークンを要求する。
- **Alertmanager 直結の Discord / Slack 通知の代わりではなく、上乗せ**。通知サービスや Postgres が止まっていても、直結の経路は動き続ける。
- severity は `critical` → ERROR、`warning` → WARNING、それ以外 → INFO。`resolved` は INFO。メッセージは 128 バイトで切る（`event_type` として表示されるため）。
- 失敗時の再送で一部のイベントが重複しうるが、アラートでは欠落より重複を選ぶ。

## 根拠

| 内容 | 場所 |
|---|---|
| リスナー構成、依存先の接続、存在確認の有無 | `cmd/workloadobs-admin/main.go`、`config.go` |
| 認可 → 入力検証 → 期間 → Environment → 存在確認 → follow 上限の順序、エラー写像 | `services/workloadobs/connect_server.go` |
| LogsQL / PromQL の組み立てと入力検証 | `services/workloadobs/query.go` |
| 上限値（行数・期間・step・follow） | `services/workloadobs/limits.go` |
| service proxy、リダイレクト拒否、本文上限、宛先検証、レート制限 | `services/workloadobs/proxy.go` |
| proxy 上のパス | `services/workloadobs/victorialogs.go`、`prometheus.go` |
| 存在確認の RPC | `services/workloadobs/platform_verifier.go`、`verifier.go` |
| Project ごとの follow 同時数 | `services/workloadobs/limits.go` |
| 使用量の提供（heartbeat、クラスタ別の部分失敗） | `services/workloadobs/usage_source.go` |
| Environment → cluster_id の解決 | `pkg/kubeclient/cluster_lookup.go`、`pkg/envensure/project_directory.go` |
| Project の有効化、DescribeCatalog | `services/workloadobs/service_operator_server.go` |
| 権限キー | `services/workloadobs/permissions.go` |
| alertmanager-bridge | `cmd/alertmanager-bridge/main.go`、`services/alertbridge/bridge.go` |

補足（コードで確認した点）:

- recording rule は `deploy/helm/prometheus/rules/project-usage-rules.yml` の group `paas-project-usage`（`interval: 30s`）にある。PrometheusRule CRD ではなく、Prometheus chart の rules ファイル。間隔は `workloadobs.RuleEvaluationInterval`（30 秒）と同じ値でなければならず、ファイル内のコメントと `usage_source_test.go` がそれを固定している。
- alertmanager-bridge は `svcauth.DialClient` で Hydra の Client Credentials Grant（audience は `minerva-gateway`、`client_secret_basic`）を取り、`NotificationPlatformAdminService` へ直接 gRPC する（`cmd/alertmanager-bridge/main.go`、`pkg/svcauth/svcauth.go`）。
