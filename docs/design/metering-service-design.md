# Metering Service 設計（`metering-admin`）

[control-plane-architecture.md](../architecture/control-plane-architecture.md)の「Metering/Billing Service」のうち、**利用量の収集・長期保存・参照**の詳細設計。決定は[ADR-0123](../adr/0123-metering-service-hourly-usage-records-in-postgres-from-existing-metrics.md)（proposed）。Podのrequestsの時間積分の経路は[ADR-0087](../adr/0087-supply-chain-scan-sbom-and-usage-signals-without-metering-service.md)のとおり。ADR-0087の「参照API・画面を作らない」と、Build・レジストリ・ストレージのゲージ/カウンタ公開は、ADR-0123が置き換える（サービス所有のメーターは各サービスの使用量RPCから取り、Podのrequestsも`workloadobs-admin`の使用量RPC経由で取る。Meteringは直接どのPrometheusも読まず、メトリクスを他サービスとの暗黙の契約にしない）。

実装状況（2026-10-22）: 設計、Phase 0のスパイク（[metering-service-spike-results.md](../spikes/metering-service-spike-results.md)）、Phase 1（各ソースの`UsageSourceService`とrecording rule。未了は実クラスタでの確認）まで。実装計画は[metering-service-implementation-todo.md](../todo/metering-service-implementation-todo.md)。

## 1. スコープ方針

| 対象 | 扱い |
|---|---|
| Project単位の使用量の収集（1時間バケット）と長期保存 | 本設計の対象 |
| テナント向けの使用量参照（Project単位の時系列） | 本設計の対象 |
| Operator向けの使用量参照（Organization単位の集計、横断一覧、エクスポート） | 本設計の対象 |
| 欠測の明示、期間の確定、日次ロールアップ | 本設計の対象 |
| 課金・プラン・単価・請求書・決済連携 | **スコープ外**（別ADR。境界は`usage_hourly`/`usage_daily`） |
| クォータの強制 | **スコープ外**。`project_quotas`と各サービスが行う（ADR-0097） |
| 金額の表示・見積もり | **スコープ外**（単価を持たない） |
| 使用量に基づくアラート・上限通知 | **スコープ外**（v1） |
| 外向き通信量（egress）、ログ量 | **スコープ外**（ADR-0087。計測経路が無い） |
| 実際のCPU・メモリ消費量 | **スコープ外**。割り当て量（requests）の積分だけを扱う |
| Organization管理者向けのテナント表示 | **スコープ外**（v1）。Operator向けのみ（10章） |

## 2. サービス構成

| プロセス | 置き場所 | 責務 |
|---|---|---|
| `metering-admin`（`services/metering`） | Platform | gRPC（`MeteringService`、`MeteringPlatformAdminService`）、認可、`usage_hourly`/`usage_daily`の読み書き、**collector（同一プロセスのgoroutine）**、日次ロールアップ、パーティション管理、`ServiceOperatorService` |
| 使用量ソース（`registry-admin`・`storage-admin`・`build-admin`・`database-admin`・`application-admin`・`workloadobs-admin`） | Platform | 自分が正本を持つProject単位の使用量を、`UsageSourceService`（trusted system serviceのみ）で返す（6.3節）。ゲージ/カウンタは公開しない |
| Prometheus（各ワークロードクラスタ） | 各クラスタ | Pod requestsの時間積分のrecording rule（`paas:*`、`workloadobs-admin`が所有）を持つ。`workloadobs-admin`がapiserver service proxy（ADR-0099）経由で読む。**Meteringは直接読まない** |
| Postgres（`db/metering`） | Platform | 使用量の正本。他サービスのDBとは別。`project_id`/`organization_id`は文字列参照のみで、外部キー結合しない |

```mermaid
flowchart LR
    subgraph wl["ワークロードクラスタ (N個)"]
        kube["kube-state-metrics"] --> promw["Prometheus<br/>recording rule paas:*"]
    end
    subgraph cp["コントロールプレーン"]
        sto["storage-admin"]
        reg["registry-admin"]
        bld["build-admin"]
        dbs["database-admin"]
        wobs["workloadobs-admin"]
        ps["project-admin<br/>(クラスタ一覧・Project→Organization)"]
        mt["metering-admin<br/>collector(リーダー) + gRPC"]
        pg[("Postgres db/metering<br/>usage_samples / usage_hourly / usage_daily")]
    end
    mt -->|"UsageSourceService<br/>(interval: 毎時, compute_*)"| wobs
    wobs -->|"固定PromQL<br/>(service proxy, 全クラスタへfan-out)"| promw
    mt -->|"UsageSourceService<br/>(snapshot: 約10分 / interval: 毎時)"| sto
    mt --> reg
    mt --> bld
    mt --> dbs
    mt -->|"クラスタ一覧・所属"| ps
    mt --> pg
    user["利用者 / CLI / Console"] -->|"gRPC (Traefik: ForwardAuth)"| mt
    mt -->|"CheckPermission"| iam["IAM Authz"]
```

collectorは別プロセスにしない。複数レプリカで動かしても、Postgresのadvisory lock（セッション単位、専用接続）を取れた1つだけが収集・ロールアップを行い、他はAPIだけを提供する。リーダーが落ちると、次の周期で別レプリカがロックを取る。書き込みが冪等なので、切り替わりの二重実行は結果を変えない。

## 3. メーター

### 3.0 次元: `service`

行は`meter`（何の資源か）と`service`（どのサービスが使ったか）の2次元を持つ。`service`は`application`・`function`・`job`・`database`・`build`・`registry`・`storage`。

- **`compute_*`**: Podの`paas.dev/workload-kind`ラベル（[workload-observability-design.md](./workload-observability-design.md)の規約）から取る。`kube-state-metrics`のallowlistにPodラベル（`paas.dev/workload-kind`、`paas.dev/build-id`）を足し、recording ruleを`sum by (project_id, service)`にする。ラベルが無いPodは`unknown`として計上し、`unknown`が出たらアラートにする（漏れの検知）
- **種別の写像**（Phase 0で確認）: `workload-kind`の値は`application`・`job`・`function`・`function-schedule`・`database`・`kv`・`workspace`。`function-schedule`（スケジュール起動のPod）は`function`に写像する。`paas.dev/build-id`が付いたPod（ビルドPod。`workload-kind`は無い）は`build`として`compute_*`から外す
- **それ以外のメーター**: `service`はソースのサービス名で固定（`build`→`build`、`registry_storage`→`registry`、`object_storage`→`storage`、`database_storage`→`database`、`volume_storage`→`application`）
- **リソース単位（個々のApplication・Database）の内訳は持たない**。行数がProjectあたりのリソース数倍に増える。要件が出たら、別の次元かラベルとして検討する（10章）
- **`build`用のPodは`compute_*`から除外する**。`build`秒と二重に計上しないため（`paas.dev/build-id`ラベルで識別して除外。Phase 0で、Runningのビルド相当のPodが`compute_*`に入らないことを確認した）

単位は基本単位で保存する（GB時間などへの換算は表示側）。

| `meter` | 単位 | 意味 | 元データ |
|---|---|---|---|
| `compute_cpu` | `core_seconds` | Running状態のPodのCPU requestsの積分（Application・worker・Function・Job・Databaseのすべて） | `workloadobs-admin`の使用量RPC（**interval型**）。元はワークロードクラスタの`kube_pod_container_resource_requests`を`paas.dev/project-id`のNamespaceラベルで束ねたrecording rule |
| `compute_memory` | `byte_seconds` | 同、メモリrequests | 同上 |
| `build` | `seconds` | Buildの実行秒 | `build-admin`の使用量RPC（**interval型**。Buildの開始・終了時刻から、対象の1時間と重なる秒数をProject単位で返す） |
| `registry_storage` | `byte_seconds` | レジストリの保存容量 | `registry-admin`の使用量RPC（**snapshot型**。その時点のProject単位の使用バイト数）を約10分ごとにサンプリングし、1時間の平均×3600 |
| `object_storage` | `byte_seconds` | Storage Serviceのバケット容量 | `storage-admin`の使用量RPC（snapshot型）。同上 |
| `database_storage` | `byte_seconds` | Databaseのプロビジョニング済みストレージ容量 | `database-admin`の使用量RPC（snapshot型。`Database`の`storageGB`の合計）。同上 |
| `volume_storage` | `byte_seconds` | Volume（ADR-0176）のプロビジョニング済み容量 | `application-admin`の使用量RPC（snapshot型。`Volume`の`spec.sizeGB`の合計。拡張後の容量を反映）。同上。ソース名は`application` |

- 停止中のApplication/Databaseは、Podが無いので`compute_*`が自然に0になる。PVCは残るので、`database_storage`と`volume_storage`は停止中も計上される。Volumeはどのワークロードにもマウントされていなくても計上する（使用中かどうかではなく、確保している容量）
- **システムバケット**（`sys-<service>-<purpose>`、ADR-0092）は、プラットフォームの運用上の領域で、どのProjectの使用量にも含めない。ただしDatabaseのバックアップ先（`sys-database-backups`）は容量の大半を占めうるため、Project単位に配賦するかは10章の未決事項とする
- 内部用Project（予約のOrganization）の使用量は収集するが、テナント向けの参照では通常のProjectと同じ認可に従う
- メーターの追加は、`meter`のenumとcollectorの取得クエリ1本の追加で足せる。スキーマは変えない

### 3.1 Podのrequests（`compute_*`）: `workloadobs-admin`の使用量RPC

`compute_cpu`/`compute_memory`は、Kubernetesが正本（どのサービスの所有物でもない）。ワークロードクラスタのPrometheusへの窓口である`workloadobs-admin`が、`UsageSourceService.GetIntervalUsage`（6.3節）で返す。**Meteringは直接Prometheusを読まない**。`workloadobs-admin`は固定のPromQLテンプレートだけを使い、`project_id`などの値はサーバー側で埋め込み（[workload-observability-design.md](./workload-observability-design.md)と同じ姿勢）、`PLATFORM_KUBE_CLUSTERS`の全ワークロードクラスタへfan-outして、行に`cluster_id`を付けて返す。期間`[start, end)`には、終了時刻を指定した`sum_over_time(<rule>[<期間>])`を使うので、保持期間内の任意の過去の期間を何度でも再取得できる。

- recording ruleの名前は`paas:`プレフィックスで、**`workloadobs-admin`が所有し**、`deploy/helm/prometheus/rules/`で管理する。例: `paas:project_cpu_requests_cores{project_id, service}`（Running Podのrequestsの`sum by (project_id, service)`。`service`は`paas.dev/workload-kind`ラベル）
- 1時間の使用量 = `sum_over_time(<rule>[1h]) * <評価間隔(秒)>`。**`avg_over_time(...) * 3600`は使わない**: Podが無い間は系列そのものが消える（0にならない）ので、存在するサンプルだけの平均になり過大に出る（Phase 0の実測で+64.7%）。評価間隔はruleと係数で同じ定数を使い、テストで固定する（既定30秒）
- ruleの存在と出力形式は、テスト（実Prometheusに対するe2e）で固定する。kube-state-metricsのメトリクス名が変わったらテストが落ちる
- サンプリング誤差を持つ。1回の増減につき評価間隔の半分程度のずれが出る（Phase 0の1ケースで560秒の窓に対して−11.8%。ずれの方向に偏りがあるかは未検証）。許容する（割り当て量の積分であり、秒単位の正確さは要件ではない）
- **空の結果は「0」と「欠測」を区別できない**（Podが無い=系列が消える、と、Prometheusのデータ欠落が、どちらも空になる）。`workloadobs-admin`は、常に1を返す心拍のrule（`paas:usage_rules_heartbeat`）の窓内のサンプル数でクラスタの「カバー」を判定し、カバーされているクラスタのProjectの行が無ければ0、カバーされていなければそのクラスタの期間を`partial_failures`（欠測）にする
- **スクレイプ側の絞り込み**: KSMは`--metric-allowlist`で4系統（`kube_namespace_labels`・`kube_pod_labels`・`kube_pod_status_phase`・`kube_pod_container_resource_requests`）に絞り、Prometheusは`kube_pod_status_phase`のRunning以外を`metric_relabel_configs`で捨てる。1Podあたりの系列は約28→約7（Phase 0 M5）
- 保持期間は`workloadobs-admin`が`/api/v1/status/flags`から読み、クラスタごとの`retention_seconds`として`GetIntervalUsage`の応答に載せる。Meteringは3日未満のクラスタを警告する

### 3.2 使用量RPCから取るメーター

`UsageSourceService`（6.3節）の2種類の取得方法を使い分ける。

- **interval型**（`build`、`compute_*`）: 期間`[start, end)`を指定すると、ソースが正本（BuildのCRD・DB）から、その期間の使用量をProject単位で計算して返す。**任意の過去の期間を何度でも再取得できる**ので、遅延許容窓での再取得が正確になる
- **snapshot型**（容量系）: その時点のProject単位の値を返す。過去は取れない。Meteringが約10分ごとにサンプリングして`usage_samples`に置き、毎時、その時間のサンプルの平均×3600を`usage_hourly`に書く。サンプル数が期待数の半分に満たない時間は`complete=false`とする（5章）
  - **ソースは重い計測を呼び出しの度に行わない**。例えばstorageの計測は全オブジェクトバージョンの列挙で、約0.17ms/バージョン（5万バージョンで8.6秒、Phase 0 M4）かかり、周期（15分）で計測した結果を保持している。`GetSnapshot`はその**直近の計測結果**を返し、応答に`sample_time`（計測時刻）を載せる。Meteringは同じ`measured_at`を重複して数えず、時間内の計測値の平均を取る。欠測の閾値は計測の期待回数に対して決める

## 4. 収集の流れ

```
毎時 hh:05 (UTC):
  対象の1時間 T = [直前の正時-1h, 直前の正時)
  1. Project Serviceからクラスタ一覧を取得 (ADR-0097)
  2. compute_*: workloadobs-adminの使用量RPC(interval型)に[T開始, T終了)を渡す
                (全クラスタへのfan-outとPrometheusへの問い合わせはworkloadobs-admin側)
     build:     build-adminの使用量RPC(interval型)に[T開始, T終了)を渡す
     容量系:    usage_samplesのT内のサンプルから平均を計算 (snapshot型, 下記)
  3. Project→Organizationの所属を解決し、organization_idを行に写す
  4. usage_hourlyにUPSERT (complete=true)
  5. collector_runsに(source, period_start, status)を記録

約10分ごと (snapshot型のサンプリング):
  registry-admin / storage-admin / database-admin の使用量RPCを呼び、usage_samplesに追記

再取得: 直近3時間(遅延許容窓)のうち、complete=falseまたは未記録の区間を毎時やり直す
        (interval型は正本から再取得できる。compute_*はPrometheusの保持期間内。snapshot型はサンプルが無ければ取り戻せない)
```

- **遅延許容窓（既定3時間）**: Prometheusのスクレイプ遅延やrecording ruleの評価遅れを吸収する。窓を過ぎた期間は不変（`closed_at`を立てる）。窓内なら同じ値を何度書いても結果は同じ
- **所属のスナップショット**: `organization_id`は収集時点の所属を行に写す。あとからProjectが移動しても、過去の行は書き換えない
- **ソースが到達不能**: その(ソース, 期間)を`collector_runs.status=failed`で記録し、`usage_hourly`には**書かない**。窓内の再取得で回復すればそのまま書く。窓を過ぎても取れなければ、当該期間のそのソース由来のメーターを`quantity=NULL, complete=false`の行にして閉じる（0にしない）
- **Prometheusの保持期間**: 最低3日（窓+障害の猶予）を要件とする。メトリクスの保持が短い環境ではcollectorが起動時に検出して警告する
- **バックフィル**: 初回の起動、または長い停止の後は、保持期間内の未記録の期間をさかのぼって埋める。それより前は`complete=false`

### 4.1 確定後の補正（DES-12、2026-11-20決定。実装は課金開始まで見送り）

前提: 使用量を課金に使い始めるのは**当面先**（REQ-6）。ここで決めるのは、Billingが前提にできる形であり、補正の実装は課金開始の判断まで着手しない。

- **closed行は書き換えない。** `closed_at` が立った`usage_hourly`は不変とする。窓を過ぎて取れた分・誤りの訂正は、別テーブルの**補正行**として追記する
- **補正行**（`usage_adjustments`、追記のみ）: `(project_id, service, meter, cluster_id, period_start)` に `delta`（符号つき差分。`NULL`だった欠測を埋める場合は全量）、`reason`（`late_recollect` / `source_correction` / `operator_override`）、`created_at`、`created_by`（`system` かOperatorのprincipal）を持つ。行の取り出しは常に`project_id`で絞る
- **読み出し**: `GetProjectUsage`は、closed行の`quantity`に補正行の合計を足した値を返す。補正があった期間は `adjusted=true` を返し、画面で注記する。`ExportUsage`は元の行と補正行を別々に出し、請求側が監査できるようにする
- **再収集RPC**（`MeteringPlatformAdminService.RecollectUsage`、Operatorのみ。`reason`必須、監査記録）: 期間・ソースを指定して再取得する。closed済みの期間は、取得値と既存値（補正を含む）の差を補正行に書く。差が無ければ何も書かない。Prometheus側の保持期間（最低3日、既定の遅延許容窓を超える）を過ぎた`compute_*`は復元できないので、`failed`のまま理由を返す
- **欠測の記録**: `collector_runs` が既に(ソース, 期間)単位で成否を持つ。クラスタ×時間の欠測は、ソース=`cluster:<id>` の `failed` 行と、閉じた行の `complete=false` から読める。専用のテーブルは足さない
- **欠測は請求しない・補間しない。** `quantity=NULL, complete=false` のままにし、再収集で埋められた場合だけ補正行で確定させる（前後からの補間は、利用者に実測でない値を請求することになるので採らない）
- **Prometheus停止**: 保持期間内の停止は再収集で復元できる。保持期間を超える停止（3時間の窓＋3日）は復元できず、欠測として残す。Prometheusの冗長化は課金開始の判断と合わせて決める（それまでは単一）
- **IMP-27との関係**: 時間の途中で作成・削除されたProjectは欠測でなく`incomplete`のままrunを`ok`にする（実装済み）。補正の対象は「ソースの障害による欠測」だけで、この種のincompleteは補正しない

## 5. データモデル（`db/metering`）

```sql
-- 1時間粒度。period_startで月次パーティション
CREATE TABLE usage_hourly (
  project_id       text        NOT NULL,
  cluster_id       text        NOT NULL,  -- コントロールプレーン由来のメーターは 'platform'
  service          text        NOT NULL,  -- 内訳の次元 (3.0節)
  meter            text        NOT NULL,
  period_start     timestamptz NOT NULL,  -- UTCの正時
  organization_id  text        NOT NULL,  -- 収集時点のスナップショット
  quantity         numeric,               -- 欠測(complete=false)のときNULL
  unit             text        NOT NULL,
  complete         boolean     NOT NULL,
  closed_at        timestamptz,           -- 遅延許容窓を過ぎて不変になった時刻
  collected_at     timestamptz NOT NULL,
  PRIMARY KEY (project_id, service, meter, cluster_id, period_start)
) PARTITION BY RANGE (period_start);

-- 日次ロールアップ。period_dayはUTCの日
CREATE TABLE usage_daily (
  project_id text NOT NULL, cluster_id text NOT NULL, service text NOT NULL, meter text NOT NULL,
  period_day date NOT NULL, organization_id text NOT NULL,
  quantity numeric, unit text NOT NULL,
  complete boolean NOT NULL,          -- 24時間すべてcompleteのときだけtrue
  incomplete_hours smallint NOT NULL, -- 欠測の時間数
  PRIMARY KEY (project_id, service, meter, cluster_id, period_day)
);

-- snapshot型のサンプル。毎時のロールアップ(遅延許容窓を過ぎた後)で不要になり、保持は3日
CREATE TABLE usage_samples (
  project_id text NOT NULL, meter text NOT NULL,
  sampled_at timestamptz NOT NULL,
  organization_id text NOT NULL,
  value numeric NOT NULL,            -- その時点の値 (バイト)
  PRIMARY KEY (project_id, meter, sampled_at)
);

CREATE TABLE collector_runs (
  source text NOT NULL,            -- 'cluster:<id>' | 'platform'
  period_start timestamptz NOT NULL,
  status text NOT NULL,            -- ok | failed
  attempts int NOT NULL, last_error text, updated_at timestamptz NOT NULL,
  PRIMARY KEY (source, period_start)
);
```

- **索引**: Organization集計用に`usage_hourly (organization_id, period_start)`と`usage_daily (organization_id, period_day)`を足す。Project単位の時系列は主キーで足りる
- **パーティション管理**: `metering-admin`が翌月分を先に作る。1時間粒度のパーティションは、日次ロールアップが済んでいる月に限り、保持期間（既定13か月）を過ぎたら`DROP`する（行`DELETE`はしない）
- **ロールアップ**: 日が閉じた（その日の24時間すべてが`closed_at`済み）時点で、`usage_daily`を1回計算してUPSERTする。`quantity`は`complete`な時間の合計で、欠測があれば`complete=false`と`incomplete_hours`を立てる
- 実装は`db/metering`（スキーマ・マイグレーション）と`db/meteringrepo`（リポジトリ）に置く。マイグレーションはgolang-migrate（他のPostgresのサービスと同じ）
- 行数の概算は1,000 Project×約8メーター×24時間≈19万行/日、約7,000万行/年（停止中・未使用のメーターは行を書かないので実際はこれより少ない。未実測）

## 6. API

### 6.1 `paas.metering.v1.MeteringService`（テナント向け）

| RPC | 権限 | 概要 |
|---|---|---|
| `GetProjectUsage` | `metering.usage.read` | Project・期間・粒度（`HOUR`/`DAY`/`MONTH`）・メーター（任意）を指定して、時系列を返す |
| `ListMeters` | `metering.usage.read` | 利用可能なメーターと単位の一覧（表示用メタデータ） |

`GetProjectUsage`のレスポンス:

- リクエストの`group_by`（`NONE`｜`SERVICE`、既定は`NONE`）で内訳の粒度を選ぶ。`NONE`は`service`を合算し、`SERVICE`はサービス別に分ける。`services[]`で対象のサービスを絞れる
- `series[]`: `meter`、`service`（`group_by=SERVICE`のときのみ）、`unit`、`points[]`（`start_time`、`quantity`、`complete`）
- `incomplete_periods`: 欠測を含む期間の件数（画面で注記するため）
- `HOUR`は直近の期間のみ（1時間粒度の保持期間まで）。`MONTH`は`usage_daily`の合計
- 期間の上限（`HOUR`は7日、`DAY`は400日など）を超えるとき`INVALID_ARGUMENT`。ページングは不要な範囲に収める
- **金額は返さない**。換算（GB時間）は表示側

### 6.2 `paas.metering.v1.MeteringPlatformAdminService`（Operator向け、内部リスナーのみ）

| RPC | 概要 |
|---|---|
| `GetOrganizationUsage` | Organization単位の合計（Projectごとの内訳付き） |
| `ListUsageAcrossProjects` | 期間・メーターで全Projectを横断して並べる（上位N件、ページング） |
| `ExportUsage` | 期間（DAY/HOUR）と任意のOrganization/Project絞り込みで、使用量の行を型付きレコードのサーバーストリームで返す（整形はクライアント側。`reason`必須、`metering.usage.export`を監査記録） |
| `GetCollectorStatus` | 直近の収集の成否、欠測の期間、遅れ |

ガードは`DatabasePlatformAdminService`と同じ**Operator（`is_operator`）のみ**（運営の画面から使うため）。信頼済みサービスは通さない。

### 6.3 `paas.metering.v1.UsageSourceService`（各ソースサービスが実装、内部のみ）

`registry-admin`・`storage-admin`・`build-admin`・`database-admin`・`workloadobs-admin`が、それぞれ自分のgRPCサーバー（内部リスナーのみ）に載せる。Meteringはクライアントとして呼ぶ。

| RPC | 型 | 概要 |
|---|---|---|
| `GetSnapshot` | snapshot | `meters[]`を指定して、その時点のProject単位の値（`project_id`、`meter`、`value`、`unit`）を返す。ページング付き |
| `GetIntervalUsage` | interval | `meters[]`と期間`[start, end)`を指定して、期間内のProject単位の使用量を、正本から計算して返す。同じ期間を何度呼んでも同じ結果になる |

- どのメーターをどのRPCで返せるかは、各サービスが`ListSupportedMeters`で宣言する（Meteringは宣言されたものだけを呼ぶ）
- ガードは`requireTrustedSystemService`のみ（`metering`が信頼済みサービスとして登録されていること）。テナント・Operatorには公開しない。拒否のテストを最初に書く（既存の`IamPlatformAdminService`系と同じパターン）
- 戻りに**Projectの内部情報は載せない**（`project_id`と数値のみ）。システムバケットは含めない
- 複数クラスタに跨るソース（`workloadobs-admin`）は、戻りの行に`cluster_id`を付け、レスポンスに`partial_failures[]`（`cluster_id`、理由）を持たせる。1クラスタが不達でも全体を失敗させず、Meteringは失敗したクラスタの期間だけを`failed`として記録する
- protoは1か所（`proto/paas/metering/v1/usage_source.proto`）に置き、各サービスが同じ定義を実装する。メトリクス名のような暗黙の契約を持たず、フィールド名の変更はコンパイルエラーになる

## 7. 認可

- 権限: `metering.usage.read`（reader tierに含める）。Operator向けAPIはIAMの権限ではなくclaim（`is_operator`）で守る
- 全RPCは先頭で`project_id`に対して`CheckPermission`する。IAM Authzに届かないときは拒否する（fail-closed）
- **テナント境界**: 返す行は、リクエストの`project_id`に等しいものだけ。Organization単位の集計はテナントに公開しない（10章）
- `ServiceOperatorService`: `OnProjectServiceEnabled`での自己RoleBinding付与は不要（Metering自体はProjectのリソースを持たない）。`handles_project_deletion`は`false`。**Project削除後の使用量は削除しない**（課金の根拠として残す）。削除済みProjectに対しては認可が失敗するので、テナントからは見えなくなる。Operator向けでは読める
- 内部の読み取り元への到達は、`metering-admin`のサービスアカウントだけが持つ。Project Service、各ソースの`UsageSourceService`（`workloadobs-admin`を含む。信頼済みサービスとして認可される）が対象。Prometheusと各ワークロードクラスタには直接到達しない

## 8. 整合性と障害時の挙動

| 事象 | 挙動 |
|---|---|
| collectorの二重実行（リーダー切り替え） | UPSERTが冪等なので結果は変わらない |
| あるクラスタのPrometheusが到達不能（`workloadobs-admin`の`partial_failures`） | そのクラスタの(ソース, 期間)だけ`failed`。他のクラスタ・ソースは進む。窓内に回復すれば書く |
| 使用量RPCのソースが到達不能 | interval型（build・compute_*）は窓内に回復すれば同じ期間を再取得できる。snapshot型（容量）はその間のサンプルが欠ける。時間内のサンプル数が期待数（約6）の半分未満なら`complete=false`にし、残りのサンプルの平均は`quantity`に置かない（`NULL`） |
| ソースが期待しない形式を返す（`ListSupportedMeters`にないメーター等） | その呼び出しを`failed`として記録し、行を書かない。破棄はしない |
| 窓を過ぎても取れない | `quantity=NULL, complete=false`で閉じる。0で埋めない |
| Project Serviceが到達不能 | 所属が解決できず収集を保留（リトライ）。窓を過ぎたら`organization_id`を`unknown`として`complete=false` |
| Postgres不達 | 収集を保留し、APIは`UNAVAILABLE`。Prometheusの保持期間内なら回復後に補完 |
| Prometheusのデータ自体が欠落 | 結果が空になる。空だけでは停止中の0と区別できないので、心拍のruleのサンプル数でクラスタのカバーを判定し、カバーされていない期間は欠測として扱い、0にしない（3.1節） |
| ロールアップの失敗 | 次の周期で再実行（冪等）。1時間粒度は日次が済むまで破棄しない |

## 9. 横断的関心事

- **監査ログ**: 参照系は記録しない（量が多く、読み取りの機微が低い）。`ExportUsage`（Operator）は`metering.usage.export`を記録する。アクション名は`service.resource.verb`（audit-log-design.md 4.1節）
- **通知**: v1では出さない。収集の遅れ・欠測は運営向けにPrometheusのアラートで検知する
- **メトリクス**: 収集の成否（ソース別、Prometheus・使用量RPC別）、収集の遅れ（現在時刻−最新の閉じた期間）、欠測の期間数、ロールアップの遅れ、行数（パーティション別）
- **セキュリティ**: PromQLはサーバー側の固定テンプレートのみ（クライアント入力を埋め込まない）。Operator APIは外部に出さない。使用量は他テナントの活動を推測できる情報なので、行の取り出しは常に`project_id`で絞る
- **ローカルdev**: `make dev FEATURES=application`のPrometheusを使う。Procfileの`metering-admin`はopt-in。kube-state-metricsが無い環境ではPod系のメーターを空として扱い、起動時に警告する

## 10. 未決定・要検討事項

- **snapshot型のサンプリング間隔**: 約10分を既定案とした（1時間に約6サンプル）。容量は緩やかにしか変わらないので足りるはずだが、短時間に大きく増減するケース（大きなオブジェクトをアップロード→削除）の誤差は未検討。間隔と「サンプル数が期待数の半分未満なら欠測」の閾値は、Phase 2で調整する
- **`database_storage`の定義**: プロビジョニング済み（`storageGB`）と実使用量（ファイルシステムの使用バイト）のどちらを課金の元にするか。v1は、割り当て量の積分という他のメーターとの一貫性から、`storageGB`とする。実使用量はCNPGのメトリクスにあるが、Prometheus経由の暗黙の契約になるので使わない
- **リソース単位の内訳**: 個々のApplication・Databaseごとの使用量は持たない。見せたい要件が出たら、行数（Projectあたりのリソース数倍）に対して、別テーブル・短い保持期間・Project単位の上限のどれで抑えるかを決める
- **Flaggerの`-primary`のPodのラベル**: Releaseのカナリアで作られるPodに`paas.dev/workload-kind`が引き継がれるか（未確認。Phase 1で`ReleaseReconciler`の生成物をテストで固定する）。他の種別は、Phase 0で確認済み（[metering-service-spike-results.md](../spikes/metering-service-spike-results.md) M2b）
- **storageの使用量RPCの置き場所**（決定済み 2026-10-22）: `storage-controller`に`UsageSourceService`を載せる。使用量のコレクタ（`UsageCollector`）が既にそこにあり、`storage-admin`に複製して二重に全バージョンを列挙する必要がないため。内部リスナーのみで、`requireTrustedSystemService`で守る
- **`sys-database-backups`の配賦**: DatabaseのバックアップのS3容量を、Project単位に配賦してテナントに見せるか。配賦するには、システムバケットのプレフィックス（`<project>/<database>/`）別の容量をStorage Serviceが公開する必要がある。v1は含めない案を既定とする
- **Organization管理者向けの表示**: Organization Adminは自前のメンバーテーブルで認可する（ADR-0058）。`MeteringService`は`pkg/authz`を使うため、Organizationの合計をテナントに出すには、Organization Adminを経由する別経路が要る。要件が出てから決める
- **実メトリクスとの差**: requestsの積分は割り当て量で、実使用量ではない。「使っていないのに計上される」という見え方になるため、画面とドキュメントに明記する
- **タイムゾーン**: 保存はUTC。日・月の境界は表示側でUTC固定とする（課金サイクルをどうするかは課金のADRで決める）
- **保持期間**: 1時間粒度13か月・日次は無期限を既定とする。日次の保存期間（法令・契約上の保持）は、課金の要件が出てから決める
- **規模の再検討条件**: 行数が約10億を超える、または使用量グラフのp95が目標を超えたら、保存先を再検討する（ClickHouse等、ADR-0123 Alternative 2）
- **egress・ログ量**: 計測経路が無い（ADR-0087）。要件が出たら、Traefikのメトリクス等から導けるか調べる

## 11. リポジトリ構成への追加

```
cmd/metering-admin/
services/metering/                # gRPC、認可、collector、ロールアップ、パーティション管理
db/metering/                      # スキーマ・マイグレーション
db/meteringrepo/                  # usage_hourly / usage_daily / collector_runs
proto/paas/metering/v1/metering.proto
proto/paas/metering/v1/metering_platform_admin.proto
proto/paas/metering/v1/usage_source.proto   # 各ソースサービスが実装するUsageSourceService
deploy/helm/metering-admin/       # 後続
deploy/helm/prometheus/rules/          # paas:* recording rule（ワークロードクラスタ用）
```

## 12. 他サービスとの関係

| 相手 | 関係 |
|---|---|
| IAM | `metering.usage.read`の`DescribeCatalog`登録、`CheckPermission` |
| Project Service | クラスタ一覧（ADR-0097）、Project→Organizationの所属の解決 |
| workloadobs-admin | `compute_*`を返す`UsageSourceService`を実装する。各ワークロードクラスタのPrometheusへの窓口で、kube-state-metrics＋recording ruleを所有する（Meteringは直接Prometheusを読まない） |
| Storage Service / Registry / Build / Database | `UsageSourceService`を実装し、Project単位の使用量を返す（6.3節）。メトリクスの公開は求めない |
| Orchestrator（`EnvironmentReconciler`） | `env-*` Namespaceへ`paas.dev/project-id`ラベルを付ける（ADR-0087） |
| Web Console / CLI / SDK / MCP | 使用量の参照（Phase 5） |
| 課金（将来） | `usage_hourly`/`usage_daily`を読む。本サービスは課金の詳細を知らない |
