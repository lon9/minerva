# Metering Service

最終確認: 2026-11-21（main の `216d905a` 時点のコード）

`metering-admin`（`cmd/metering-admin`、実装は `services/metering`）は、Project ごとの使用量を各サービスから集めて Postgres に保存し、照会 API として返します（ADR-0123）。
RPC を受ける側と、バックグラウンドで集める側が同じプロセスにあります。主役は後者です。
共通の認証・認可・記録は [00-common-flows.md](./00-common-flows.md) を参照します。

## RPC 一覧

`metering-admin` は 2 つのリスナーを持ちます。`MeteringService` は public、`ServiceOperatorService` と `MeteringPlatformAdminService` は internal 専用です。

| RPC | 認可 | 他サービス・外部呼び出し | 図 |
|---|---|---|---|
| MeteringService.GetProjectUsage | 共通 B（`metering.usage.read`） | なし（自前の Postgres のみ） | 表のみ |
| MeteringService.ListMeters | 共通 B（`metering.usage.read`） | なし（コード内のカタログ） | 表のみ |
| MeteringService.GetOrganizationProjectUsage | Organization の Owner（`CheckPermission` は使わない） | organization-admin | [あり](#getorganizationprojectusage) |
| MeteringPlatformAdminService.GetOrganizationUsage / ListUsageAcrossProjects / ExportUsage / GetCollectorStatus | 共通 C（Operator か信頼済みサービス）＋ RPC ごとの許可表（`platform-automation` のみ） | なし | 表のみ |
| ServiceOperatorService.DescribeCatalog | 共通 C | なし | 表のみ |

- Metering は Project ごとのリソースを持たないので、`OnProjectServiceEnabled` / `OnProjectDeleted` は実装していません（`Unimplemented`）。Project が消えても使用量は課金の根拠として残します。
- 権限キーは `metering.usage.read` の 1 つだけ（`services/metering/permissions.go`）。
- `GetOrganizationProjectUsage` は、`METERING_ADMIN_ORGANIZATION_PLATFORM_ADMIN_ADDR` が未設定だと `Unimplemented` を返します。

## 全体像: 集める側

使用量は、各サービスが公開する `UsageSourceService` を `metering-admin` が **引く（pull）** 形で集めます。サービス側から押し込む経路はありません。

```mermaid
flowchart LR
    subgraph sources["UsageSourceService を公開するサービス (internal)"]
        W[workloadobs-admin<br/>compute_cpu / compute_memory]
        B[build-admin<br/>build]
        R[registry-admin<br/>registry_storage]
        S[storage-controller<br/>object_storage]
        D[database-admin<br/>database_storage]
    end
    M[metering-admin<br/>リーダーのレプリカだけが収集]
    P[project-admin<br/>ProjectPlatformAdminService]
    DB[(metering DB<br/>usage_samples / usage_hourly<br/>usage_daily / collector_runs)]

    M -- "ListSupportedMeters / GetIntervalUsage / GetSnapshot" --> W
    M --> B
    M --> R
    M --> S
    M --> D
    M -- "GetProjectOrganizations" --> P
    M --> DB
```

- 呼び出しは Hydra の Client Credentials で取った Bearer トークンで行い、直接 gRPC で接続する。接続先は `METERING_ADMIN_<SOURCE>_ADDR` 系の環境変数で決まり、**未設定のソースは収集せずに警告ログだけ出す**。
- 受ける側は `usagesource.BindingOption()` で、3 つの RPC を **サービス名 `metering` の信頼済み呼び出し元だけ** に絞る（既定拒否、ADR-0125）。
- ソースは 2 種類あります。値の取り方が違うので、収集の仕方も分かれます。

| 種類 | 例 | 取り方 | 時間粒度 |
|---|---|---|---|
| interval | compute_cpu、compute_memory、build | 1 時間分の合計を `GetIntervalUsage` で問い合わせる | 1 時間ごとに 1 回 |
| snapshot | registry_storage、object_storage、database_storage | 現在値を `GetSnapshot` で取り、10 分ごとに `usage_samples` へ貯めて、1 時間に畳む | 10 分ごとに採取 → 1 時間に集約 |

meter とソースの対応表は `services/metering/catalog.go`。

## 収集 Tick

リーダーのレプリカだけが動かします。`TickInterval`（既定は snapshot の採取周期と同じ 10 分）ごとに 1 回の Tick を実行します。

```mermaid
sequenceDiagram
    autonumber
    participant L as リーダー選出<br/>(Postgres のロック)
    participant M as metering-admin<br/>(Runner.Tick)
    participant DB as metering DB
    participant SRC as 各 UsageSource
    participant PA as project-admin

    loop TickInterval ごと (全レプリカが試行)
        M->>L: ロックの取得を試す (ブロックしない)
        alt 取れなかった (他のレプリカがリーダー)
            Note over M: 何もせず次の周期へ
        else リーダー
            M->>DB: ① 月次パーティションの確認<br/>(今月と来月が無ければ作る)
            loop snapshot ソースごと
                M->>SRC: ② GetSnapshot
                SRC-->>M: 値 + sample_time
                M->>PA: GetProjectOrganizations (500 件ずつ)
                PA-->>M: project → organization
                M->>DB: usage_samples に追加<br/>(Organization が引けなくても捨てず "unknown" で残す)
            end
            loop interval ソースごと
                M->>DB: ③ 未完了の時間を古い順に確認 (collector_runs)
                M->>SRC: GetIntervalUsage(その 1 時間)
                SRC-->>M: 使用量 + 取れなかったクラスタ
                M->>PA: GetProjectOrganizations
                M->>DB: usage_hourly に upsert (冪等)<br/>collector_runs に ok / failed を記録
            end
            loop snapshot ソースごと
                M->>DB: ④ usage_samples を 1 時間に畳む<br/>→ usage_hourly (平均 × 3600 秒)
                M->>DB: 72 時間より古い samples を削除
            end
            M->>DB: ⑤ 確定した日を usage_hourly から usage_daily へ
        end
    end
```

押さえておく点:

- **リーダー選出は DB のロック**。ロックを持つセッションが切れたら、リーダーは直ちに作業を止めて再び競う。ロックのために 1 コネクションを専有する（`poolReservedConnsForLeader`）。Tick の各ステップは冪等なので、リーダー交代時の重複実行も問題ない（`services/metering/leader.go`、`runner.go`）。
- **1 つのソースが落ちても他は止まらない**。エラーは集めて返すだけで、Tick は続く。止まるのは ctx が終わったときだけ。
- **取れなかった時間を 0 で埋めない**。取得に失敗したら何も書かず、`collector_runs` に `failed` を残す。次の Tick が再試行する。
- **遅延書き込みの窓（late window）**。時間が終わってからも `LateWindow` の間は書き直しを許す。それを過ぎても集まらない時間は **gap で閉じる**: 前の時間にあった系列のうち今回無いものを `quantity = NULL, complete = false` の行で埋める（0 にはしない）。クラスタ単位で失敗が続いたものも gap にする（`closeGap`）。
- **起動直後と長い停止後は補完になる**。各 Tick は `Horizon`（既定は Prometheus 保持期間の下限）まで遡って「ok でも gap でもない時間」を全部集め直す。
- **Organization が引けない場合**。interval は、窓の内側では失敗扱いにして再試行する。窓を過ぎたら `unknown` で書く。snapshot は再取得できないので、最初から `unknown` で残す。`unknown` の行は complete にならず、Organization 別の集計に混ざらない。
- **マルチクラスタの部分失敗**。ソースが一部のクラスタだけ読めなかったときは、読めた分を書き、その時間を失敗として残す。クラスタごとの実行記録（`<source>/cluster:<id>`）も残る（ADR-0097）。
- **Prometheus の保持期間が短いと警告**。ソースが返すクラスタ別の保持期間が下限を下回ると、警告ログを出す（`RetentionWarner`）。

## GetOrganizationProjectUsage

Project を削除すると RoleBinding が消えるため、`GetProjectUsage` では元メンバーが過去の使用量を引けません。そこで、使用量の行に記録した Organization の Owner を見て認可する別 RPC を用意しています（DES-20）。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant T as Traefik (public)
    participant MA as metering-admin
    participant OA as organization-admin<br/>(OrganizationPlatformAdminService)
    participant DB as metering DB

    C->>T: GetOrganizationProjectUsage(organization_id, project_id, 期間, 粒度)
    T->>MA: 共通 A (principal ヘッダー付き)
    MA->>OA: CheckMembership(organization_id, principal_id)<br/>直接 gRPC・信頼済みサービスとして
    OA-->>MA: is_member + role
    alt メンバーでない / Owner でない
        MA-->>C: PermissionDenied
    end
    MA->>DB: usage_hourly / usage_daily を問い合わせ<br/>organization_id で絞り込む
    MA-->>C: 系列 (meter ごと・日 / 時間ごと)
```

- メンバーの確認自体がエラーのときは、拒否ではなくエラーとして返す（`connectError`）。Owner だけが見られる。
- `GetProjectUsage` の期間・粒度の上限は `services/metering/usage_query.go` の定数。応答はページングしない。

## 根拠

| 内容 | 場所 |
|---|---|
| 配線（接続先・リーダー・Runner・リスナー） | `cmd/metering-admin/main.go`、`config.go` |
| Tick の順序（パーティション → 採取 → 収集 → 畳み込み → 日次） | `services/metering/runner.go` |
| リーダー選出 | `services/metering/leader.go`、`db/meteringrepo` の `LeaderLocker` |
| interval 収集と gap の閉じ方 | `services/metering/collector.go`（`CollectHour`、`hourLedger`） |
| snapshot の採取と時間への畳み込み | `services/metering/sampler.go` |
| 日次の畳み込み | `services/metering/rollup.go` |
| meter とソースの対応 | `services/metering/catalog.go` |
| ソース側の client | `services/metering/source_client.go` |
| ソース側の許可表 | `pkg/usagesource/binding.go` |
| Project → Organization の解決 | `services/metering/org_resolver.go` |
| Organization Owner の確認 | `cmd/metering-admin/organization_roles.go`、`services/metering/connect_server.go` |
| Operator 向け RPC の許可表 | `services/metering/platform_binding.go`、`platform_admin_server.go` |
| ソースを公開するサービスの配線 | `cmd/workloadobs-admin`、`build-admin`、`registry-admin`、`database-admin`、`storage-controller` |
