# ワークロードクラスタの自動スケールと作成 設計

ワークロードクラスタを満杯になる前に増やすための設計と、クラスタを作って接続する手順の設計。対象にはクラウドとオンプレミスの両方を含む。

- [ADR-0146](../adr/0146-cluster-capacity-two-lines-standby-clusters-and-node-autoscaling.md)（accepted）: 容量の線、予備クラスタ、自動の切り替え、ノードの自動増減
- [ADR-0147](../adr/0147-create-and-join-workload-clusters-from-the-operator-side-cli.md)（accepted）: クラスタの作成と接続
- 前提: [ADR-0097](../adr/0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)（複数クラスタ、配置、クォータ）、[ADR-0099](../adr/0099-multi-cluster-observability-data-stays-in-workload-clusters.md)（観測データはクラスタ内）
- 実装の進み具合: [cluster-autoscaling-implementation-todo.md](../todo/cluster-autoscaling-implementation-todo.md)

**実装状況（2026-11-30）: 3章（容量の線）、4章（状態のDB管理とRPC）、5.1〜5.3と5.5の通知の部分（指標とアラート）は実装済み。5.4の自動の切り替え（Phase 7）も実装した。6章のうち、設定ファイルの読み込み（6.2）、`preflight`（6.7）、各サービスの到達の指標（6.5）、admin系のトークンの分離（6.6）と、自動化の資格情報（4.4）は実装済み。`join`（6.3）は、適用前の確認と工程1〜9を実装した（`distribution: existing`だけ。コマンドの通しの実行は実機で未確認）。`verify`（6.4）は全分類を実装し、全部が合格すれば記録する（実際のクラスタで全部が合格した確認はしていない）。** 本書の未実装の部分の列名、RPC名、指標名、コマンド名、設定の形式は案で、実装時に確定する。決定を変える場合はADRも直す。

## 1. 範囲

| 対象 | 扱い |
|---|---|
| ワークロードクラスタのスケールアウト（検知、予備への切り替え） | 本設計の対象 |
| クラスタの作成と接続のコマンド | 本設計の対象 |
| ノードの自動増減 | 既存の仕組みを使う。条件と監視を本設計で扱う |
| Podの自動増減（HPA） | 対象外（[scalability-design.md](../architecture/scalability-design.md)） |
| ワークロードクラスタの自動撤去、Projectのクラスタ間移動 | 対象外 |
| 外部接続の無い環境 | 対象外（別に判断する） |

## 2. 全体像

```
運用者の端末 / CI                  Platform                           ワークロードクラスタ
-----------------                  --------                           --------------------
clusters create  ──────────────────── SSH ──────────────────────────▶ k3s + Cilium + gVisor
clusters join    ── 設定を適用 ──▶ 登録（STANDBY） ◀── 信頼と接続 ──▶ コンポーネント
clusters verify  ── 合格を記録 ──▶ 登録情報        ──── 検査 ──────▶

                                   予約データを監視                   Prometheus / Alertmanager
                                     │ 残りが少ない                      │ etcd・Pod・ノード
                                     ▼                                   ▼
                                   STANDBY → ACTIVE                    通知先へ直接
                                   「次の予備を用意」の通知 ──▶ 運用者 / 外部の自動化
```

稼働中のPlatformはクラスタを作らない。通知を受けて、運用者または外部の自動化がコマンドを実行する。

## 3. 容量のモデル

### 3.1 実装前の状態

`clusters.capacity_units`（既定40,000）を、`ProjectRepository.Create`（新規Projectの配置）と`QuotaRepository.Reserve`（予約の拡張）の両方が見る。どちらも、そのクラスタの生きているProjectの全種別の予約の合計と比べる。Projectは作成時に何も予約しない。Functionの上限は無い。

### 3.2 線

次元は、全種別の合計（単位）とFunction数の2つ。それぞれに配置の線と予約の線を持つ。

設定（`PROJECT_ADMIN_CLUSTERS`）では、予約の線を省略（または`0`）すると既定値になる。配置の線を省略（または`0`）すると、予約の線の80%（切り捨て）になる。配置の線が予約の線を超える設定は、起動時にエラーにする。

| 列 | 意味 | 暫定の既定値 |
|---|---|---|
| `placement_units`（新設） | 合計がこの値に達したら新規Projectを配置しない | 40,000 |
| `capacity_units`（意味を変更） | 合計がこの値を超える予約を拒否する | 50,000 |
| `function_placement`（新設） | Functionがこの数に達したら新規Projectを配置しない | 2,400 |
| `function_capacity`（新設） | Functionがこの数を超える予約を拒否する | 3,000 |

制約: `0 <= placement_units <= capacity_units`、`0 <= function_placement <= function_capacity`。

`database`の重みは現状の1単位のままにする。

### 3.3 判定

- **配置:** `state = 'ACTIVE'`で、`合計 < placement_units`かつ`Function数 < function_placement`のクラスタのうち、`position`が最も小さいもの。該当が無ければ`ErrNoClusterCapacity`。
- **予約:** `合計 + delta <= capacity_units`。`kind = 'function'`の場合は、加えて`Function数 + delta <= function_capacity`。超える場合は`ErrClusterFull`（`RESOURCE_EXHAUSTED`）。クラスタの状態は見ない（現状どおり、`DRAINING`でも既存Projectは拡張できる）。
- 返却（`delta < 0`）は常に通す。
- ロックは取らない（現状どおり）。
- `ReconcileQuota`による実数への修正は、線に関係なく反映する（現状どおり）。このため、合計が線を超えることはある。残りの計算では負の値を0にする。

## 4. クラスタの状態

### 4.1 状態と遷移

| 状態 | 新規Projectの配置 | 既存Projectの予約 | IAMのissuerの信頼 |
|---|---|---|---|
| `STANDBY`（新設） | しない | 対象のProjectは無い（一度も`ACTIVE`にしていない） | する |
| `ACTIVE` | する | 通る | する |
| `DRAINING` | しない | 通る | する |

| 遷移 | 操作する主体 | 条件 |
|---|---|---|
| （登録）→ `STANDBY` | `join`（起動時の同期） | なし |
| `STANDBY` → `ACTIVE` | 自動の切り替え、または運用者（`minerva-operator clusters activate`） | 受け入れ検査の合格が有効 |
| `ACTIVE` → `DRAINING` | 運用者 | なし |
| `DRAINING` → `ACTIVE` | 運用者 | 受け入れ検査の合格が有効 |
| `STANDBY` → `DRAINING` | 運用者（予備を対象から外す） | なし |

上の表に無い遷移は拒否する。project-adminは、`default`と、クラスタの一覧（`PROJECT_ADMIN_CLUSTERS`）にあるクラスタだけを`ACTIVE`にする。一覧に無い予備は、自動の切り替えも選ばない（削除の途中のクラスタ。6.8）。現在と同じ状態の指定は、何も変えずに成功する（コマンドを再実行できるようにするため）。自動の切り替えは`STANDBY`だけを選ぶので、運用者が`DRAINING`にしたクラスタが自動で戻ることはない。

### 4.2 設定とDBの分担

| 項目 | 正 | 起動時の同期の動き |
|---|---|---|
| `id`、`arch`、`api_server_url`、`oidc_issuer`、`jwks_url` | 設定（`PROJECT_ADMIN_CLUSTERS`） | 上書きする |
| 状態 | DB | 追加する行は`STANDBY`。既存の行は変えない |
| 各線 | DB | 追加する行は、設定の値（無ければ既定値）を初期値にする。既存の行は変えない |
| 検査の合格の記録 | DB | 上の接続の項目が変わった行は、合格を無効にする（4.3） |

- 設定の`state`は廃止した。`ParseClusters`は未知の項目を拒否するので、古い設定は起動時にエラーになる。
- 同梱の`default`は、マイグレーションで`ACTIVE`かつ合格済みとして入れる（単一クラスタ構成が追加の操作なしで動くようにする）。起動時の同期で接続の項目が埋まっても合格が無効にならないように、要約値の代わりに「同梱」を表す値（`bundled`）を入れる。この値は接続の項目によらず有効で、RPCからは書き込めない。`RecordClusterVerification`で記録し直すと、通常の規則に戻る。
- Platformにワークロードを置かない構成（OCIの検証環境）は、`PROJECT_ADMIN_DEFAULT_CLUSTER_UNUSED=true`（chartの`defaultClusterUnused`）を指定する。起動時の同期の後、リクエストを受ける前に`default`を`DRAINING`にし、この指定がある間は`default`の`ACTIVE`化を拒否する。

### 4.3 検査の合格の記録

`verified_at`と、検査した時点の接続の項目の要約値（案: `verified_fingerprint`）を持つ。現在の接続の項目の要約値と一致する場合だけ有効とする。証明書の更新やコンポーネントの更新は要約値に含まれないので、それらの後の再検査は運用者が`verify`を実行する。

### 4.4 API

`ProjectPlatformAdminService`にある。呼べる主体は`PlatformBindingPolicy`で決める（下記）。

| RPC | 内容 | 主なエラー |
|---|---|---|
| `SetClusterState` | 4.1の遷移を行う | 許されない遷移と、検査に合格していないクラスタの`ACTIVE`化は`FAILED_PRECONDITION` |
| `UpdateClusterLimits` | `update_mask`に挙げた線だけを、`resource`の値で変える | 指定が無い場合、大小の制約に反する値は`INVALID_ARGUMENT` |
| `RecordClusterVerification` | 検査の合格を記録する | 要約値が現在の接続の項目と違う場合は`FAILED_PRECONDITION` |
| `RemoveCluster` | 一度もProjectを持っていないクラスタの登録を消す（6.8） | `default`、一覧に残っているクラスタ、`STANDBY`でないクラスタ、Projectが参照するクラスタは`FAILED_PRECONDITION` |

`ClusterInfo`は、各線、Function数、検査の合格の状態（`verified`、`verified_at`、`connection_fingerprint`）を持ち、`state`に`STANDBY`がある。`ListClusters`は全状態のクラスタを返す。CLIは`minerva-operator clusters`（`projects clusters`から移した）の`set-state`、`set-limits`、`record-verification`で、どれも確認を求める。Operator Consoleは状態の変更だけを行え、線の変更と検査の記録はCLIで行う。

`RecordClusterVerification`は、コマンドが実行した検査の結果を受け取るもので、Platformが内容を確認し直すものではない。呼べるのは上の主体だけにする。`verify`は、全部の検査が合格した場合にこのRPCを呼ぶ（6.4）。

**呼べる主体（2026-11-29、ADR-0147の更新。実装済み）:** `join`と`verify`はCIからも実行する（ADR-0147の1）。CIと外部の自動化には、サービスグループ`cluster-automation`（`caller.ClusterAutomation`）の信頼済みシステムサービスを登録する。人のOperatorの資格情報はCIに置かない。

| RPC | 人のOperator | `cluster-automation` | `platform-automation` |
|---|---|---|---|
| `ListClusters` | 可 | 可 | 可 |
| `SetClusterState`、`RecordClusterVerification` | 可 | 可 | 不可 |
| `UpdateClusterLimits`、`RemoveCluster` | 可 | 不可 | 不可 |

- 表のほかに`ListClusters`を呼べる信頼済みシステムサービスは`iam`だけである。
- `verify`の「身元」が使う`IamPlatformAdminService.CheckClusterTokenTrust`は、人のOperatorと`cluster-automation`が呼べる。何も作らず、何も発行しない。
- サービス名を指定する`ServiceBindingPolicy`で`cluster-automation`を挙げるのは、この表のRPCと`CheckClusterTokenTrust`だけである。
- **ただし、この資格情報でできることは、表のRPCだけではない。** 全信頼済みシステムサービスに共通の次のものは、このグループも使える（2026-11-29、コードで確認。Kindでは試していない）。
  - Storageのシステムバケットの3つのRPC（`AnyService`）。自分のグループ名のバケットの範囲に限るが、作成と読み書きができる。
  - 監査と通知の取り込み。`ServiceBindingPolicy`の対象外である。信頼済みシステムサービスは登録の時点で取り込み用のaudienceが付くので、送信元が`cluster-automation`のイベントを送れる。他のサービスの名前は使えない。通知がどの範囲の宛先に届くかは確かめていない。
  - IAMの自分のサービスグループとProject agentへの付与の2つのRPC（`AnyService`）も呼べるが、付与できるのはサービスのカタログが宣言したロールだけで、このグループにはカタログが無いので拒否される。
- 監査ログの実行者の種別は、自動化の操作では`service_account`になる。
- CLIは環境変数`MINERVA_SERVICE_ACCOUNT_CLIENT_ID`と`MINERVA_SERVICE_ACCOUNT_CLIENT_SECRET`で認証する。

**決定（2026-11-29、ADR-0147の更新）:** 登録の工程（6.3の7）は人のOperatorが実行し、自動化のサービスには許さない。信頼済みシステムサービスの登録は権限を与える操作で、許すと自分より強い権限を作れるためである。CIから実行した`join`はこの工程で止まり、人が登録してから再実行する。

## 5. 検知、通知、自動の切り替え

### 5.1 情報の流れ

物理的な指標はADR-0099のとおり集約しない。

| 情報 | 出どころ | 判定 | 結果 |
|---|---|---|---|
| クラスタごとの合計、Function数、各線、状態 | ProjectのDB | project-adminの定期処理と、PlatformのPrometheusのルール | 自動の切り替え、予備と機材の通知 |
| etcdの使用量、Pod数、スケジュールできないPod、ノードプールの上限 | 各クラスタのPrometheus | 各クラスタのAlertmanager | 通知先へ直接送る。運用者が`DRAINING`にする |

### 5.2 指標

project-adminが出力する（OpenTelemetry。Prometheusでの名前は`.`が`_`になる）。収集のたびにDBを読み、読めないときは何も出力しない（`0`は「残りが無い」と読めるため、出力しない）。全レプリカが同じ値を出すので、ルールは`max`で重複を除いてから集計する。

| 指標 | ラベル | 内容 |
|---|---|---|
| `minerva.project.cluster.reserved_units`、`.reserved_functions` | `cluster` | 予約単位とFunction数 |
| `minerva.project.cluster.placement_units`、`.capacity_units`、`.function_placement`、`.function_capacity` | `cluster` | 4本の線 |
| `minerva.project.clusters` | `state`、`verified` | クラスタ数。全組み合わせを`0`も含めて出す。`state="STANDBY",verified="true"`が予備の数 |
| `minerva.project.capacity.placeable` | `dimension`（`units`、`functions`）、`source`（`active`、`standby`） | 配置できる残り。計算は5.3 |
| `minerva.project.capacity.setting` | `setting` | 5.5の設定の値 |

配置できる残りは、PromQLではなくGoで計算する（`ComputePlaceableCapacity`）。クラスタごとの状態と線の結合が要らなくなり、5.4の自動の切り替えも同じ計算を使えるためである。

増加の速さと満杯までの日数は、コードで履歴を持たず、PlatformのPrometheusの記録ルール（`deploy/helm/prometheus/rules/cluster-capacity-alerts.yml`）で計算する。

- 増加の速さは、予約の合計（全クラスタ、全状態）の直近7日の`deriv`を1日あたりに直した値。単位とFunctionのそれぞれで計算する。
- 3日前のデータが無い間は計算しない（`offset 3d`）。データが少ないと、短い増加を長期の傾向と見誤るためである。
- 増加が0以下の次元は、日数を出さない。
- 保持期間は観測する7日より長くする。chartは指定していないので、Prometheusの既定の15日である。

### 5.3 通知

「満杯までの日数」は、配置できる残りを、予約の合計の1日あたりの増加で割った値とする。単位とFunction数のそれぞれで計算し、短い方を使う。

配置できる残りは、`ACTIVE`の配置の線までの残りと、合格した`STANDBY`の配置の線までの残りの和である。どちらかの配置の線に達したクラスタは新規Projectを受けないので、もう一方の次元の残りも数えない。

| 通知 | アラート | 条件 | 続く時間 |
|---|---|---|---|
| 次の予備を用意する | `ClusterStandbyNeeded`（`reason="below_target"`） | 合格した予備が目標の数より少ない | 15分 |
| 同上 | `ClusterStandbyNeeded`（`reason="growth"`） | 満杯までの日数が「予備の準備日数 + 余裕」を下回った | 1時間 |
| 機材を調達する | `ClusterHardwareNeeded` | 満杯までの日数が「機材の調達日数 + 余裕」を下回った | 1時間 |
| 残りが固定のしきい値を下回った（急な増加への備え） | `ClusterCapacityLow` | 配置できる残りが、固定のしきい値を下回った | 5分 |
| 判定できない | `ClusterCapacityMetricsMissing` | 容量の指標が無い（project-adminの停止、収集の失敗、DBが読めない） | 15分 |

予備の目標が`0`の場合、1行目は出ない。Prometheus自体の停止は、アラートでは分からないので、常に発火する`Watchdog`の通知が届かなくなることで気付く。

容量のルールはPlatformのPrometheusだけが読み込む。chartは全クラスタで同じなので、ワークロード専用のクラスタは`platformAlerts.enabled=false`にする。この指定は、meteringのルールも外す。どちらもPlatformのサービスの指標を読むので、ワークロード専用のクラスタでは`ClusterCapacityMetricsMissing`と`MeteringCollectionMetricsMissing`が発火したままになる（meteringは2026-11-29にKindの`wl2`で確認した）。

物理的な指標のアラート（`cluster-physical-alerts.yml`）は全クラスタが読み込む。

| アラート | 条件 |
|---|---|
| `ClusterPodsUnschedulable` | スケジュールできないPodが15分続く |
| `ClusterPodCountNearLimit` | `Running`のPodが、全ノードの受け入れ可能なPod数の80%を15分超える（taintやcordonのあるノードも数えるので、実際の余地より大きく出ることがある） |
| `PaasEtcdDatabaseNearQuota`（既存） | etcdが上限の70%を超える。`etcd.enabled=true`で、指標に到達できる場合だけ働く |

ノードプールの上限のアラート`ClusterNodePoolAtMaximum`は、Cluster Autoscalerがある環境だけで読み込む（`prometheus`chartの`clusterAutoscaler.enabled`。既定は無効）。式は、`cluster_autoscaler_node_group_target_count`が`cluster_autoscaler_node_group_max_count`以上で、`cluster_autoscaler_unschedulable_pods_count`の合計が0より大きい状態が10分続くこと。ノードグループごとの指標は、Cluster Autoscalerを`--emit-per-nodegroup-metrics`で動かさないと出ない。`ClusterAutoscalerMetricsMissing`は、有効なのに指標が10分取れない場合に出る。promtoolのテストと、実際のCluster Autoscaler（kwokプロバイダ、2026-12-03）の指標での発火を確認した。上限に達した状態は`ClusterPodsUnschedulable`にも現れる。全クラスタの通知が同じ宛先に届くので、Prometheusに外部ラベル`minerva_cluster`（値は`clusterID`）を付け、物理的なアラートは`summary`にもクラスタ名を入れる。`alertmanager-bridge`が通知に載せるのは`summary`だけだからである。ラベル名を`cluster`にしないのは、容量の指標が「対象のクラスタ」にそのラベルを使うためである。

### 5.4 自動の切り替え

project-adminの定期処理（1分間隔。`services/project`の`ClusterActivator`）が行う。複数のレプリカで同時に動いても二重に切り替えないように、1回の判定と変更を1つのトランザクションにし、最初にトランザクション単位のadvisory lockを取って直列にする（`db/projectrepo`の`AutoActivate`）。

1. 自動の切り替えが無効（既定）なら、定期処理を起動しない。通知は5.3と同じくアラートが出す。
2. 残りを計算する。5.3の「配置できる残り」の`ACTIVE`の分で、同じ関数（`ComputePlaceableCapacity`）を使う。合計とFunctionのそれぞれで、どちらかの配置の線に達した`ACTIVE`のクラスタは数えない。
3. どちらの残りもしきい値以上なら、何もしない。しきい値が`0`の次元は、不足と判定しない。
4. 不足なら、`position`（登録順）が最も小さい予備を`ACTIVE`にする。予備は、検査の合格が有効な`STANDBY`のうち、どちらの配置の線にも達していないものである。配置できないクラスタ（配置の線が`0`など）は、切り替えても不足が解消せず、次の判定で別の予備まで切り替わるので選ばない。1回の判定で切り替えるのは1つまでにする。
5. 該当が無ければ、状態を変えない。
6. 切り替えたら、切り替えた時刻（`clusters.auto_activated_at`）を同じトランザクションで記録し、監査ログに残す（`project.clusters.stateChange`、実行者は`project-service`、`automatic: true`と判定した時点の残り）。

- **アーキテクチャは見ない（2026-11-30に利用者が選択、ADR-0146の更新）。** 配置もアーキテクチャを見ないので、予備はアーキテクチャによらず共通にする。混在する環境では、予備を登録する順と、止めておく予備で運用者が決める（RUNBOOK）。
- 予備を止めておくには、配置の線を`0`にするか、`DRAINING`にする。
- 判定はDBを直接読む。読めないときは何も変えずにログに残し、通知は`ClusterCapacityMetricsMissing`（同じDBを読む指標が無くなる）が出す。
- `ACTIVE`が1つも無い構成（`defaultClusterUnused`で最初の有効化の前）は不足と判定するので、最初に検査に合格したクラスタが切り替わる。
- 配置はfill-firstで`position`順なので、前の位置のクラスタを後から`ACTIVE`にすると、そちらが先に埋まる。自動の切り替えは`position`順に選ぶので、通常は問題にならない。
- 1クラスタの配置の線より大きいしきい値を設定すると、判定のたびに予備が1つずつ切り替わる。起動時に、該当する`ACTIVE`と`STANDBY`のクラスタを警告のログに出す（拒否はしない。線はDBにあり、稼働中に変えられる）。
- しきい値は、次の判定までに増える量より十分大きくする。残りが0になると、`CreateProject`は`ErrNoClusterCapacity`で失敗する。

通知は、他の容量の通知と同じくアラートで送る。project-adminからOperatorへ直接送る経路は無く、直接送ると不足が続く間の再送の抑制も作ることになるためである。切り替えた時刻は指標`minerva.project.cluster.auto_activated_timestamp`（ラベル`cluster`。一度も自動で切り替えていないクラスタは出さない）にする。カウンタにしないのは、新しい系列の最初の1回を`increase()`が数えず、再起動やレプリカをまたぐと取りこぼすためである。

| アラート | 条件 | 続く時間 |
|---|---|---|
| `ClusterAutoActivated` | 自動で切り替えてから1時間以内 | 0 |
| `ClusterActivationNeeded` | `ACTIVE`の残りが、切り替えのしきい値を下回っている（予備が無い、自動の切り替えが無効、切り替えが失敗している） | 10分 |

予備が目標の数を下回ったときの通知は、5.3の`ClusterStandbyNeeded`（`reason="below_target"`）である。

### 5.5 設定

通知の設定はproject-adminが持ち、指標`minerva.project.capacity.setting`として出力する（chartの`capacity.*`、環境変数`PROJECT_ADMIN_CAPACITY_*`）。ルールのファイルは固定のままpromtoolで検査でき、5.4の切り替えの設定も同じ場所に置けるためである。値は暫定で、環境ごとに指定する。どれも`0`を指定できる。

| 設定（chart） | 内容 | 既定値 |
|---|---|---|
| `capacity.standbyTarget` | 予備の目標数 | 1（予備を持たないKindの開発スタックは0） |
| `capacity.standbyLeadDays` | 予備の準備日数 | 7 |
| `capacity.hardwareLeadDays` | 機材の調達日数 | 60 |
| `capacity.marginDays` | 余裕 | 7 |
| `capacity.minRemainingUnits`、`.minRemainingFunctions` | 固定の通知のしきい値。`0`で無効 | 8,000、480（1クラスタの配置の線の20%） |

自動の切り替えの設定（chartの`capacity.autoActivate.*`、環境変数`PROJECT_ADMIN_CAPACITY_AUTO_ACTIVATE`、`_ACTIVATE_BELOW_UNITS`、`_ACTIVATE_BELOW_FUNCTIONS`）。指標の`setting`は`auto_activate`、`auto_activate_below_units`、`auto_activate_below_functions`である。値は暫定である。

| 設定（chart） | 内容 | 既定値 |
|---|---|---|
| `capacity.autoActivate.enabled` | 自動の切り替えの有効・無効 | **無効**（2026-11-30に利用者が選択、ADR-0146の更新）。`verify`の全部の検査が実際のクラスタで合格した確認ができるまで、既定では有効にしない。有効にした場合に切り替わるのは検査の合格が有効なクラスタだけだが、合格は記録を信じる。`verify`は人かCIが実行したときだけ動き、証明書やコンポーネントの更新、クラスタの故障では無効にならない。`record-verification`による手動の記録も合格になる |
| `capacity.autoActivate.belowUnits`、`.belowFunctions` | `ACTIVE`の残りがこれを下回ったら切り替える。`0`でその次元は切り替えない | 8,000、480 |

## 6. 作成と接続

この章は約950行のため [cluster-autoscaling-create-and-join-design.md](cluster-autoscaling-create-and-join-design.md) に移した。節番号は変えていない。

- 6.1 段階
- 6.2 設定ファイル
- 6.3 `join`の工程（案）（[さらに別ファイル](cluster-autoscaling-join-design.md)）
- 6.4 `verify`の検査項目
- 6.5 今の手順の調査（Phase 5、2026-11-29）
- 6.6 admin系のトークン（Phase 0、2026-11-29）
- 6.7 `preflight`（2026-11-29、実装済み）
- 6.8 `remove`（2026-11-30、実装済み）
- 6.9 再起動なしの追加（Phase 10、設計の案。2026-12-01）

## 7. ノードの自動増減

| 環境 | 動き |
|---|---|
| ノードを増減できる | Cluster Autoscalerなど既存の仕組みを使う。minervaは実装しない。使えるプロバイダは未確認 |
| 台数が固定 | 空きリソースとスケジュールできないPodを監視して通知する。余地が無ければ`DRAINING` |

- 使えるプロバイダの調査（2026-12-02、公式文書の検索だけ。実際には動かしていない）:
  - Cluster Autoscalerは、上流にOCIのプロバイダがあり、自前のKubernetes（Instance PoolとInstance Configuration）とOKE（Node Pool）を対象にする。OKEの仮想ノードプールは対象外。
  - 基盤を問わない経路は、Cluster Autoscalerの`clusterapi`プロバイダである。Cluster API（CAPI）のMachineDeploymentを増減させる。
  - OCIのCAPIプロバイダ（CAPOCI）はある。文書の例はkubeadmが中心である。K3sのブートストラップとコントロールプレーンのプロバイダはCAPIの一覧にあるが、CAPOCIとの組み合わせの確認例は見つからなかった。
  - オンプレは、基盤に合うCAPIのインフラプロバイダが要る。台数が固定の環境は、この表の下の行（監視と`DRAINING`）で扱う。
  - 未確認: 実際にk3sのノードをCAPOCIかOCIのプロバイダで自動に増減できること。縮小の扱い（次の項）。
- 対象の基盤（2026-12-02に利用者が決定）: OCI以外の基盤でも構築できるようにする。OCI専用のプロバイダ（Instance Pool）には依存せず、基盤を問わない経路（Cluster Autoscalerの`clusterapi`プロバイダとCluster API）を採る。OCIは最初の検証基盤である。基盤ごとに、CAPIのインフラプロバイダが要る。k3sのブートストラップとコントロールプレーンのプロバイダとの組み合わせは未確認。
- 公式構成のOS（2026-12-02に利用者が決定）: Ubuntu 24.04 LTSのみ。`create`と`join`の検査は、aptを使うDebian系かだけを見て、OSの固定は強制しない（運用の条件）。自動で増えるノードの初期化も、この前提で書く。
- Cluster APIとk3sの組み合わせの調査（2026-12-02、検索した公式文書とリポジトリの記述だけ。**実際には動かしていない**）:
  - k3sのプロバイダは`k3s-io/cluster-api-k3s`。ブートストラップ（CABP3。`KThreesConfig`、`KThreesConfigTemplate`）とコントロールプレーン（CACP3。`KThreesControlPlane`）の2つで、`clusterctl init --bootstrap k3s --control-plane k3s --infrastructure <基盤>`で入れる。文書の例の基盤は`docker`である。ワーカーは`MachineDeployment`と`KThreesConfigTemplate`で作り、e2eにも、ノードがMachineに対応してReadyになるまでの確認がある。
  - OCI（CAPOCI）の文書にはk3sの例が無く、k3sのプロバイダ側にもOCIの例が見つからなかった。LinodeのCAPIプロバイダには、k3sのflavorの文書がある。組み合わせの可否は、基盤ごとに実際に試すしかない。
  - Cluster Autoscalerの`clusterapi`プロバイダは、`MachineDeployment`（か`MachineSet`）に、`cluster.x-k8s.io/cluster-api-autoscaler-node-group-min-size`と`...-max-size`の両方のアノテーションがあるものを対象にする。0台からの増加には、インフラプロバイダの対応か、`capacity.cluster-autoscaler.kubernetes.io/`のアノテーション（cpu、memoryなど）が要る。
  - **構成上の問題（未解決）:** Cluster APIは管理クラスタが要り、CACP3がコントロールプレーンの`server`を所有する形が基本である。`create`が作る、Cluster APIの外にあるk3sの`server`に、ワーカーだけをCluster APIで足せるかは、調べた範囲では例が無かった。`KThreesConfigTemplate`のエージェントの設定にはサーバーのURLとトークンがあるが、既存のクラスタのトークン（最初の`server`の`node-token`）を渡して足せるかは未確認。管理クラスタをどこに置くか（Platformのクラスタか、別か）も未決。
  - 次の確認: Kind（またはDockerのインフラプロバイダ）で、Cluster APIのCAPDとk3sのプロバイダを入れ、(1) CACP3の`server`と、(2) 既存のk3sの`server`の2つで、`MachineDeployment`の増減とCluster Autoscalerの拡張を確かめる。
- 管理クラスタの置き場所（2026-12-10）: Vultr の検証の窓では Platform に置く（利用者の決定）。本番は未決で、推奨は Platform（クラスタの管理権限を持つ場所で、止まっても既存のノードは動く。事業者の API キーが Platform に置かれる）。本番化の前に要るもの: 参加トークンの自動更新、増えたノードへの Firewall の自動適用（Vultr の CAPI プロバイダは適用しない）。[準備と確認した範囲](../../deploy/infra/vultr/autoscaling/README.md)
- 自動で増えるノードのイメージや初期化の手順には、gVisor（[ADR-0070](../adr/0070-build-execution-pod-sandbox-mandatory-gvisor.md)）とCiliumの前提を含める。アーキテクチャはクラスタに合わせる（[ADR-0144](../adr/0144-one-architecture-per-cluster-with-multiarch-platform-images.md)）。
- 手で台数を変える場合の手順は、RUNBOOKの「Adding a node to a workload cluster」にある。RuntimeClass `gvisor`にも、これを使うPod（Application、Function、Job、Build）にもノードの指定が無く、`verify`はノードごとのgVisorを確かめないので、追加したノードはノードを指定したPodで確かめる。
- ノードの公開アドレスに依存する設定がある構成（6.3）では、ノードの自動追加がその設定の更新を伴う。出口アドレスを固定するなどで依存を無くせない環境では、自動増減を有効にできない可能性がある（未確認）。
- 縮小の扱い（2026-12-02に利用者が決定）:
  - 自動の縮小（Cluster Autoscalerのscale-down）は、最初は無効にして、拡張だけを自動にする。実際のクラスタで退避の動きを確かめてから有効にするかを決める（Phase 7の自動の切り替えと同じ方針）。
  - 単一レプリカの部品（`orchestrator`、`build-controller`、`routing-controller`、`storage-controller`）は、退避を許す。PodDisruptionBudgetはレプリカが2以上の時だけ作る（chartの既存の条件）ので、退避を止めない。reconcileの部品なので、再スケジュールの間だけ止まる。
  - テナントのDatabase（CNPG）のインスタンスには、`cluster-autoscaler.kubernetes.io/safe-to-evict: "false"`を付ける（Orchestratorが`inheritedMetadata.annotations`で付ける）。このPodがあるノードは自動で縮小されない。データがノードのボリュームにあり、単一インスタンスには切り替え先が無いからである。この種のノードの縮小は、運用者が`DRAINING`にして手で行う。
  - 未確認: 縮小を有効にした時の、PDBを持つレプリカ2以上の部品の退避の動き。
- ノードプールが最大に達すると、単位が残っていても実質は満杯になる。この状態は5.1の物理的な指標のアラートで扱う。
- 縮小の動きの確認（2026-12-03、使い捨てのKind（`kindest/node:v1.37.0`）にkwok v0.8.0とCluster Autoscaler v1.36.2の`kwok`プロバイダを入れた。fakeのノードで、実際のCNPGやPDBは使っていない）:
  - 上流のmasterから`kwok`プロバイダは削除されている（リリース1.36.xにはある）。この確認はリリース1.36.2のイメージで行った。
  - 拡張: スケジュールできないPodが5つで、`pool-a`（最大2）が2台に増え、`target_count`が`max_count`に達した。残りのPodは`Pending`のまま、`unschedulable_pods_count{type="unschedulable"}`が5になり、`ClusterNodePoolAtMaximum`が発火した（確認のため`for`を30秒にした写しで）。
  - 縮小の対象: `safe-to-evict: "false"`を付けたPod（ConfigMapを`controller: true`の所有者にして、CNPGのPodのように、Cluster Autoscalerが知らない種類の所有者を持たせた）と、付けないPodを、別のノードに置いた。`--skip-nodes-with-custom-controller-pods=false`で、付けないPodのノードだけが縮小され（`reason="underutilized"`が1）、付けたPodのノードは`cannot be removed: pod annotated as not safe to evict present`のログで残った。
  - 既定の`--skip-nodes-with-custom-controller-pods=true`では、アノテーションの有無によらず、Cluster Autoscalerが知らない種類の所有者を持つPodのノードは`is not replicated`で縮小されなかった（CNPGのPodも同じと考えられるが、実際のCNPGのPodでは確認していない）。つまりアノテーションは、このフラグを`false`にした環境の備えになる。
  - **未確認:** 実際のDatabaseのPod、PDBを持つ部品の退避（kwokのノードの上のPodは本物の実行ではなく、PDBのある実際のworkerでの退避は見ていない）、実際のノード（`clusterapi`プロバイダ）での拡張と縮小。
  - 罠: `helm upgrade --reuse-values`は、chartの`kwok-provider-templates`のConfigMapを既定に戻す。Cluster Autoscalerを再起動するとkwokのノードは全部消える。縮小の判定は、直前の失敗を5分間覚えている（`RecentlyUnremovable`）。
- `clusterapi`プロバイダでの増減の確認（2026-12-04、使い捨てのKind（`capi-mgmt`）にCluster API v1.14.4、CAPD、`cluster-api-k3s` v0.5.1と、Cluster Autoscaler v1.31.1（`clusterapi`プロバイダ）を入れた。Cluster API外の`rancher/k3s:v1.31.4-k3s1`の`server`1台を相手にし、ワーカーはCAPDのコンテナ。確認後に全て削除した）:
  - 構成: `controlPlaneRef`の無いClusterに`DockerCluster`、`controlPlaneEndpoint`、Secret `<名前>-token`と`<名前>-kubeconfig`（Machineより先に置く）を作り、`status.initialization.controlPlaneInitialized`を手で書いた。`MachineDeployment`に`min-size`、`max-size`と、0台から増やすための`capacity.cluster-autoscaler.kubernetes.io/{cpu,memory,maxPods}`を付けた。`KThreesConfigTemplate`の`preK3sCommands`で、`kubelet-arg+: provider-id=...`を書いた。
  - **拡張は動く:** スケジュールできないPodから、`MachineDeployment`のreplicasが0→1になり、ノードが`Ready`になってPodが載った。外部の`server`は`machine not found for node`の警告になるだけで、増減の対象にならない。
  - **縮小で、Machineは消えるが、Nodeオブジェクトは消えない:** Podを外すと、約70秒後に`Scale-down: removing empty node`でreplicasが1→0になり、Machineとコンテナは消えた。**Nodeは`NotReady`のまま残った。** 原因は、Cluster APIの`machine_controller`の`Skipping deletion of Kubernetes Node associated with Machine as it is not allowed`、`cause="no control plane members"`である。Cluster APIは、`cluster.x-k8s.io/control-plane`ラベルのMachineが1つも無いクラスタでは、Nodeを消さない。`create`が作る、Cluster API外の`server`はこのMachineを持たない。
  - 残ったNodeは、後の拡張を妨げなかった（もう一度Podを作ると、別のMachineとNodeが増えて`Ready`になった）。Nodeは溜まり続け、`kubectl get nodes`と`verify`の`composition.nodes`の見え方に影響する可能性がある（未確認）。
  - **対応（2026-12-04に利用者が決定: (a)を採る）。** 下の候補のうち、OCIはCCMに消させる。CCMを入れない基盤では、縮小時のNode削除が成立せず、`NotReady`のNodeが溜まる（その基盤では縮小を有効にしない）。CCMとの組み合わせは窓Bで確認する。(b)と(c)は採らない。
  - **対応の候補:** (a) OCIはCCM（cloud-controller-manager）を入れ、消えたインスタンスのNodeをCCMに消させる（`providerID`もCCMが入れる）。CCMを入れない基盤では、増減が成立しない。(b) 古い`NotReady`のNodeを、minervaかCronJobで掃除する。(c) `control-plane`ラベルのMachineを、`server`の代わりに置く（インフラの参照が要るため、基盤ごとに変わる。未確認）。CCMとの組み合わせは、OCIの実機でしか確認できない。
- 追加ノードの初期化の確認（2026-12-04、上と同じ使い捨てのKind。外部の`server`は`pkg/k3snode`の設定で作ったUbuntu 24.04のコンテナ）:
  - **動いたもの:** `KThreesConfigTemplate`の`files`でcontainerdのテンプレート（runsc）を置き、`preK3sCommands`でgVisorを入れ、`provider-id`を書くと、ワーカーは`Running`、`nodeRef`付き、Nodeは`Ready`になり、`gvisor`のRuntimeClassのPodが動いた。アーキテクチャ（amd64）は`server`と一致した。gVisorの入れ方（`uname -m`でアーキテクチャ別のtarballを取り、sha512を確かめる）は`pkg/k3snode/files/install.sh`の前半と同じで、agent用に分けて使える。
  - **`cilium.yaml`は、agentで動かなかった（2026-12-04に修正）:** `k8sServiceHost: 127.0.0.1`は、自分がapiserverである`server`でだけ届く。agentではCiliumの`config`initコンテナが`https://127.0.0.1:6443`への接続を繰り返し、Nodeが`NotReady`のまま止まった。DaemonSetの`KUBERNETES_SERVICE_HOST`を`server`のアドレスに変えると`Ready`になった。**修正:** `install.sh`が、ノード自身のプライマリIPv4を`HelmChartConfig`（`03-cilium-apiserver.yaml`）で渡す。公開アドレスや名前（`@@API_HOST@@`）にしなかったのは、`server`が自分の公開アドレスへ折り返す経路（ファイアウォールが6443を同居元から許すか）が実機で未確認なことと、OCIではTofuの描画時にプライベートIPが決まっていないことによる。`Files`の外に置いたのは、`create`が書いたファイルとノード上のファイルを比べるため。`server`が複数になると、このアドレスは1台を指すので、冗長化が要る（未決）。
  - **限界:** ワーカーのOSはDebian bookworm（`kindest/node:v1.31.4`）。Ubuntu 24.04のイメージを`customImage`にすると、DockerMachineが`WaitingForCGroups`で止まった（原因は未調査）。arm64、実機、Cluster Autoscalerが増やしたノードでの確認は残る。

- 手順の順序の確認（2026-12-04、使い捨てのKind。`pkg/k3snode`と修正後の`install.sh`で作ったUbuntu 24.04の`server`1台）:
  - `status.initialization.controlPlaneInitialized`を先に書き、その後で`MachineDeployment`を作ると、`KThreesConfig`の手動の再reconcileは要らない。値は、`capi-controller-manager`を再起動しても保持された。replicasを1→2にしても同じである。つまり`create`の後の手順は、「Secretと`Cluster`、`DockerCluster`（基盤のクラスタ）、`KThreesConfigTemplate`を作る → 値を書く → `MachineDeployment`を作る」の順にする。
  - ワーカーの初期化（gVisor、containerdのテンプレート、`provider-id`）は`KThreesConfigTemplate`の`files`と`preK3sCommands`に書く。agentのCiliumは、`install.sh`が書く宛先（`server`のプライマリIPv4）で、手作業なしに起動した。

## 8. セキュリティ

- **作成と接続の権限:** SSH鍵、管理者のkubeconfig、DNSなどのトークンは実行する側に置き、Platformに保存しない。CIで実行する場合は、CIの秘密の管理がこの権限を持つことになる。
- **admin系のトークン:** クラスタごとに別のaudience（`<接頭辞>-<クラスタID>`）のトークンを送り、各クラスタは自分のaudienceだけを信頼する（ADR-0147の5）。分ける前は、侵害されたクラスタが受け取ったトークンを他のクラスタに使えた（2026-11-29にKindで再現した）。構成は6.6。
- **`STANDBY`の信頼:** 登録した時点でissuerが信頼される。登録は、そのクラスタを信頼する操作として扱う。`DRAINING`にしてもissuerの信頼は残る。起動時の同期は行を削除しない。一度もProjectを持っていないクラスタは`clusters remove`で登録を消せる（6.8）。それ以外の撤去の手順は無いので、決めるときに扱う。
- **監査:** 状態と線の変更、検査の記録、自動の切り替えを監査ログに残す。
- **JWKSのURLを書ける主体:** project-adminの`clusters`の値、ProjectのDB、project-adminそのものを書ける主体は、iam-adminが登録済みのissuerの鍵を取るURLを差し替えられ、Workload Identityを偽れると考えられる（コードを読んだ判断で、再現していない。扱いは未決。6.9）。

### 8.1 Public Suffix List（2026-12-01の調査）

ADR-0080の6が求めるのは、同じクラスタのテナントのアプリが、親ドメインのCookieを共有できないことである。

**Cookieの挙動の確認。** PlaywrightのChromium 153（headless）で、要求を全部`page.route`で応答して確かめた（外部への通信なし。`document.cookie`で設定）。ワイルドカードのルールには、リストにある`*.awsapprunner.com`を使い、比較にはリストに無いドメインを使った。

| Cookieを設定するホストと`Domain` | 結果 |
|---|---|
| ルールなし: `a.c1.apps.<親>`が`c1.apps.<親>` | `b.c1.apps.<親>`に見える（共有される） |
| ルールなし: 同じホストが`<親>` | 同じく共有される。**クラスタごとに別の登録ドメインにしても、同じクラスタの中は分離されない** |
| ルールあり: `a.c1.<P>`が`c1.<P>` | 拒否される |
| ルールあり: `a.c1.<P>`が`<P>` | 拒否される |
| ルールあり: `x.<P>`（1段下のホスト）が`<P>` | 拒否される |
| ルールあり: `x.<P>`が`x.<P>`（自分自身） | 保存されるが、そのホストだけに送られる（`sub.x.<P>`にも送られない） |

- `*.apps.<domain>`の1行で、今後追加する全部の`<クラスタID>.apps.<domain>`が公開サフィックスになる。クラスタごとの登録は要らない。
- 公開サフィックスのリストの形式の定義では、`*.apps.<domain>`は`apps.<domain>`自体に一致しない。同じ形式の説明は、`*.foo.com`が`foo.com`も含むと解釈するライブラリが多いと注意している（[format.md](https://github.com/publicsuffix/list/blob/main/docs/format.md)）。上の`<P>`を指定した拒否はChromiumの実装の結果で、**FirefoxとSafariは確かめていない。**
- `apps.<domain>`を直接使う構成（兼任の`default`）では、ルールがワイルドカードだけだと、アプリのホスト名そのものが公開サフィックスになる。`apps.<domain>`の行も足すかは、決めていない。2026-12-01のリスト（commit `5859c65`）のPRIVATE節には`*.`のルールが306行あり、`x`と`*.x`の両方を持つ登録は見つからなかった（両方の登録が認められるかは未確認）。

**登録の条件**（[guidelines.md](https://github.com/publicsuffix/list/blob/main/docs/guidelines.md)、[PRのテンプレート](https://github.com/publicsuffix/list/blob/main/.github/pull_request_template.md)、[submitのページ](https://publicsuffix.org/submit/)。2026-12-01に読んだ。条件は変わりうる）:

- ドメインの所有者がGitHubのプルリクエストで申請する。登録する名前ごとに、`_psl`のTXTレコードにプルリクエストのURLを置き、掲載の間は残す。ワイルドカードの場合は、`*.`を除いた名前に置く。
- 申請の時点で、ドメインの登録の残りが2年を超えていること。その後も1年を超える残りを保つ。
- 数千人を超える利用者がいないプロジェクトは、断られる可能性が高い。小規模、一時的、テストや実験の用途は断る方針である。社内だけで使う用途は、目的を問われる。外部サービスのレート制限を避ける目的は受け付けない。
- 審査の期限は無く、急がせる方法も無い。ブラウザやOSに反映される時期は保証されない。取り下げは優先度が低い。

**証明書の発行。** PSLに`*.apps.<domain>`を載せても、クラスタごとの`*.<cluster>.apps.<domain>`の証明書は、この登録を理由には拒否されない見込みである。Let's Encryptの実装（Boulderの[policy/pa.go](https://github.com/letsencrypt/boulder/blob/main/policy/pa.go)と[iana/iana.go](https://github.com/letsencrypt/boulder/blob/main/iana/iana.go)。2026-12-01に`main`を読んだ）は、PSLのICANN節だけを使う。CA/B ForumのBaseline Requirements 3.2.2.6も、PRIVATE節でなくICANN節を参照することを推奨（SHOULD）している（この節は要約で読み、原文の文言は確かめていない）。他の認証局と、実際の発行は確かめていない。

**影響の範囲。** minervaの`IAM`モードの認証はBearerトークンで、アプリのホストにCookieを置かない（[ADR-0122](../adr/0122-application-access-auth-iam-or-public-via-forwardauth.md)）。影響を受けるのは、テナントのアプリ自身のCookieである。同じ親ドメインの別のアプリは、親ドメインを指定したCookieを置いて、他のアプリに送らせることができる。読めるのは、相手が親ドメインを指定して設定したCookieだけで、`Domain`を指定しないCookie（host-only）は読めない。`__Host-`で始まる名前のCookieは、別のホストから設定できない（ブラウザの仕様。上の確認には含めていない）。ConsoleとIAMのセッションは、ADR-0080の4（別の登録ドメインか、host-onlyのCookie）を守る場合の話である。

**影響:**

- 公開を始める前の新しいインストールは、利用者の数の条件で断られる見込みである。`verify`にPSLの検査は無く、コードでは何も強制していない。

**扱い（2026-12-01に利用者が選択）:** PSLに登録が無ければ、公開の有無によらず、アプリをデプロイできる全員が互いに信頼できる利用に限り、アプリ用には専用のドメインを使う。互いに信頼できないテナントは、登録がブラウザに反映されてから受け入れる。条件の全体は[ADR-0080](../adr/0080-tenant-default-hostname-and-wildcard-tls-on-dedicated-entrypoint.md)の6の同日の決定にある。信頼できないテナントを同居させてリスクを文書で知らせる案は、採らなかった。運用の条件であり、検査も防止もしない。

## 9. 失敗と対応

| 状況 | 動き |
|---|---|
| 予備が無いまま残りがしきい値を下回る | 状態を変えずに通知する。全`ACTIVE`が配置の線に達すると`CreateProject`が失敗する。既存Projectは予約の線まで拡張できる |
| クラスタの合計が予約の線に達する | そのクラスタのProjectのリソース作成が`RESOURCE_EXHAUSTED`になる。Projectは移せないので、線を上げる前に実際の余地を確認する |
| 切り替えた直後のクラスタに問題がある | 運用者が`DRAINING`にする。配置済みのProjectは残る |
| `join`が途中で失敗する | 再実行する。諦める場合は、`clusters remove`で取り除く（6.8） |
| project-adminの定期処理が止まる、または失敗し続ける | 切り替えが行われない。失敗はログに出る。定期処理の指標は作らず、不足が10分続けば`ClusterActivationNeeded`が出る。不足していない間に止まっていても、分からない |
| PlatformのPrometheusが使えない | 容量の通知が出ない。`Watchdog`の通知が届かなくなることで気付く。自動の切り替えはDBだけを使うので動く |
| ProjectのDBが使えない | 状態は変わらない。配置も予約もできない（現状どおり） |

## 10. 未決事項

| 項目 | 決める時期 |
|---|---|
| `join`の工程の順序（6.3の案）の確認（実際にクラスタを追加して確かめる） | Phase 6 |
| 本番向けの構成（冗長化、バックアップ、更新、ノード交換）と支援の範囲 | Phase 8の前（別のADR） |
| ノードの自動増減に使えるプロバイダ（縮小の扱いは7章で決定済み） | Phase 9 |
| 再起動なしの追加（実装は後回し）の接続情報の渡し方、トークン、project-adminの反映（6.9） | Phase 10の実装の前 |
| `apps.<domain>`を直接使うクラスタに要るPSLの行と、FirefoxとSafariでの挙動 | PSLに登録を申請する前 |
| `ACTIVE`にしたことがあるクラスタの撤去（Workload IdentityのHydraの付与の取り消しを含む） | 撤去が必要になった時 |
