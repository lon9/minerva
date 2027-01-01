# Metering Service Phase 0 スパイク結果

実施日: 2026-10-22。計画は[metering-service-implementation-todo.md](../todo/metering-service-implementation-todo.md)のPhase 0、設計は[metering-service-design.md](../design/metering-service-design.md)、決定は[ADR-0123](../adr/0123-metering-service-hourly-usage-records-in-postgres-from-existing-metrics.md)。

環境: `make dev-cluster-up`のkind（Kubernetes v1.37.0、Cilium、gVisor、2ノード）、kube-state-metrics v2.20.0（`deploy/helm/kube-state-metrics`のチャートを`helm template`して適用）、Prometheus v3.14.0（`deploy/dev/cluster/prometheus.yaml`）。実Pod: Application 1、Database 1、ビルドPod（完了・失敗）13。検証用に合成したPod・Knative Serviceと、Pending Podの負荷は計測後にすべて削除し、dev clusterのPrometheus設定とkube-state-metricsも元に戻した（リポジトリの設定は変更していない）。

## 結論

| 項目 | 結果 | 設計への影響 |
|---|---|---|
| M1 | 取れる。Running Podへの絞り込みも動く | 変更なし |
| M2 | 動く（`kube_namespace_labels`との`group_left`結合） | 変更なし。結合キーはNamespaceのラベルで、`env-`接頭辞に依存しない |
| M2b | 動く。ただしビルドPodの除外に`paas.dev/build-id`のallowlistが要る。`function-schedule`という種別がある | **設計を更新**（3.0節） |
| M3 | **`avg_over_time(...)*3600`は誤り（+64.7%）**。`sum_over_time(...)*評価間隔`にする | **設計を更新**（3.1節）。空の結果の扱いも要検討 |
| M4 | storageの計測は全バージョンの列挙で重い。コレクタは`storage-controller`にあり、`storage-admin`にはない | **設計を更新**（3.2節）、Phase 1の置き場所を決める |
| M5 | 系列数は1Podあたり28→7に絞れる。kube-state-metricsのメモリはPod数に比例 | 追加コストを数値で確定（下記） |
| M6 | `/api/v1/status/flags`から取れる。devは2h、本番チャートは未設定（既定15d） | 検出方法を決定 |

## M1: kube-state-metricsとrequests

`kube_pod_container_resource_requests`と`kube_pod_status_phase`が取れる。`phase="Running"`の結合でRunning Podだけを数えられ、完了・失敗したビルドPod（13個）は計上されなかった。KSMは`--resources=namespaces,pods`と`--metric-labels-allowlist`だけで足り、既存の`deploy/helm/kube-state-metrics`チャートがそのまま使える（allowlistは下記M2/M2bのとおり拡張が要る）。

## M2: Namespaceラベルによるproject_idの結合

`--metric-labels-allowlist=namespaces=[paas.dev/project-id]`で`kube_namespace_labels{label_paas_dev_project_id}`が出る。`env-*`のNamespace 4つすべてにラベルがあり、`group_left (project_id)`で`sum by (project_id)`が取れた。

- `proj-<id>-storage`のNamespaceにも同じラベルが付いている。結合はラベルの有無で行うので、これらのNamespaceにPodが出ればそのProjectの`compute_*`に計上される。現状Podは無い
- PodにもNamespaceと同じ`paas.dev/project-id`ラベルが付いているが、結合には使わない（Namespaceのラベルのほうが、Pod側のラベル偽装を気にしなくてよい）。KSMのallowlistにも入れない

## M2b: `service`の次元

Podラベル`paas.dev/workload-kind`をKSMのallowlist（`pods=[paas.dev/workload-kind,paas.dev/build-id]`）で公開し、`paas:pod_service:info`（`service`ラベルを持つ情報メトリクス）を経由して`sum by (project_id, service)`が取れた。

| 種別 | 確認方法 | 結果 |
|---|---|---|
| `application` | 実Pod | ラベルあり |
| `database` | 実Pod（CNPG） | `inheritedMetadata.labels`で付与されている |
| `function` | 実クラスタ（Knative Serviceのtemplateにラベルを置いた検証用Service） | Podにラベルが付き、ruleで`function`として計上された |
| `job` | コード（`jobRunLabels`）と合成Pod | ラベルあり。実Jobの通しは未実施 |
| `function-schedule` | コード（`scheduleLabels`）と合成Pod | **`workload-kind=function-schedule`**。設計の`service`一覧に無い |
| ビルドPod | 実Pod | `workload-kind`は無く、**`paas.dev/build-id`のみ** |

- **`function-schedule`は`function`に写像する**（recording ruleで`label_replace`）。スケジュール起動のPodはFunctionの資源として見せる
- **ビルドPodの除外**: `paas.dev/build-id`をallowlistに足し、ruleで`service="build"`と見なして`compute_*`から外す。合成のRunningビルドPodで、`compute_*`に計上されないことを確認した。`unknown`にもならない
- **`unknown`の率**: 実Pod（Application・Database）では0。ラベルの無いPodは`unknown`として出る（合成Podで確認）
- **queue-proxyのrequests**: Knativeは`queue-proxy`を同じPodに足す（今回25m）。Pod単位でrequestsを合計するので、Functionのcomputeにqueue-proxyの分が含まれる。意図どおりとして扱う
- 未確認: Flaggerが作る`-primary`のPod（Releaseのカナリア）にラベルが引き継がれるか。Phase 1で`ReleaseReconciler`の生成物をテストで固定する

## M3: 時間積分の誤差

方法: rule間隔60秒で`paas:project_cpu_requests_cores{service="job"}`（0.1コアのPod）を、560秒の窓の途中で削除→再作成した。実測の稼働時間は、Podのphaseを1秒ごとにポーリングして求めた（独立した真値）。

| 式 | 推定 | 真値34.0 core-sに対する誤差 |
|---|---|---|
| `avg_over_time(rule[W]) * W` | 56.0 | **+64.7%** |
| `sum_over_time(rule[W]) * 60` | 30.0 | −11.8%（−40 Pod秒） |

- **`avg_over_time`は使えない**。Podが無い間は系列そのものが消える（0にならない）ので、存在するサンプルだけの平均になり、過大に出る。`deploy/helm/prometheus/rules/project-usage-rules.yml`のコメントの使用例（`avg_over_time(...[1d]) * 86400`）も同じ誤りで、Phase 1で直す
- **`sum_over_time(rule[1h]) * 評価間隔`にする**。系列が連続していれば、窓に入るサンプル数は常に`3600/間隔`になる
- 誤差の主因は評価間隔。上の−40 Pod秒は、遷移2回（削除と作成）に対してほぼ評価間隔1つ分（60秒）。遷移が多いほど積み上がるが、符号は偏らないはずなので、長期の合計では相殺する見込み（今回は1ケースのみで、偏りの有無は未検証）。**割り当て量の積分としては許容する**（設計の方針どおり）。評価間隔は30秒を推奨するが、30秒での誤差は未測定なので、Phase 1のe2eで確認する
- 評価間隔はrule側（`workloadobs-admin`が所有）と`sum_over_time`の係数で同じ値を使う必要がある。1つの定数にして、ruleファイルとPromQLテンプレートの両方がその値を使うことをテストで固定する
- 停止中（Podが無い）は系列が消える。窓全体で消えていれば、`sum_over_time`の結果も空になる

### 設計上の新しい論点: 「0」と「欠測」が空の結果で区別できない

設計は「Prometheusのデータ自体が欠落→空→欠測として扱い0にしない」（8章）と、「停止中のApplicationは自然に0」（3.0節）を並べているが、どちらも**空の結果**になるため、Meteringは区別できない。

対策案: ruleの評価自体が動いていた証拠として、**常に1を返す心拍のrule**（`paas:usage_rules_heartbeat`）を足す。`workloadobs-admin`は、窓の中の心拍サンプル数が期待数（3600/間隔）の閾値以上のクラスタだけを「カバーされている」として扱い、カバーされているクラスタでProjectの行が無ければ0、そうでなければそのクラスタの期間は`partial_failures`（欠測）にする。閾値と心拍の名前はPhase 1で決める（今回は案の段階で、実装して検証してはいない）。

## M4: snapshot型の呼び出しコスト（storage）

`storage-controller`の`UsageCollector`（`services/storage/usage.go`）は、全バケットで`ListObjectVersions`を全ページ列挙する（`S3Backend.BucketUsage`）。実装そのものを、dev clusterのSeaweedFSに対して実測した（1KBのオブジェクト、1バケット）。

| バージョン数 | `BucketUsage`の所要 |
|---|---|
| 5,000 | 約0.86秒 |
| 50,000 | 約8.6秒 |

オブジェクト数に線形（約0.17ms/バージョン）。1バケットに100万バージョンあれば約3分かかる見込み（外挿）。検証用のバケットは削除済み。

- **`GetSnapshot`の度に計測してはいけない**。既存の設計（`UsageRefreshInterval`=15分ごとに計測してスナップショットを置き、ゲージはそれを読む）のとおり、RPCは**直近の計測結果を返す**（メモリ上の読み出しだけ）
- **サンプリング間隔と計測間隔のずれ**: Meteringが約10分ごとにサンプルすると、15分周期の計測値を重複して拾う。1時間に4回の計測しか無いので、「サンプル数が期待数（約6）の半分未満なら欠測」の閾値が不適切になる。**`GetSnapshot`の応答に`measured_at`（計測時刻）を載せ**、Meteringは同じ`measured_at`を重複して数えず、時間内の計測値の平均を取る。欠測の閾値は「期待される計測の回数」に対して決める（Phase 2で調整）
- **置き場所**（決定: `storage-controller`）: 使用量のコレクタは`storage-controller`にあり、`storage-admin`には無い（`cmd/storage-controller/main.go`。`registry-admin`は自プロセス内に持つ）。`UsageSourceService`は`storage-controller`にgRPCサーバー（内部リスナーのみ）を足して載せる。`storage-admin`に同じコレクタを複製すると全バージョンの列挙が二重になるため採らない。TODOの「`storage-admin`: `GetSnapshot`」は「`storage-controller`」に読み替える
- レスポンスのサイズとRPCの呼び出しコストは未実測（`UsageSourceService`がまだ無い）。値はProject×メーターの数値だけなので小さい見込みだが、Phase 1で確認する

## M5: カーディナリティとメモリ

Pending Pod（2コンテナ、ラベル付き、ノードに載らない）を作って、PodあたりのコストをKSM・Prometheusで測った。

| 構成 | Pod数 | Prometheusの系列 | KSMのscrape | KSMのRSS | PrometheusのRSS | rule評価（4本） |
|---|---|---|---|---|---|---|
| 基準（KSM既定のpods+namespaces） | 50 | 2,982 | 535KB | 51MB | 93MB | 1.4ms |
| 同上 | 2,049 | 57,062 | 8.2MB | 76MB | 228MB | 4.0ms |
| 同上 | 3,049 | 87,152 | 12MB | 88MB | 337MB | 34.6ms |
| **縮小**（下記の2つの絞り込み） | 3,050 | 21,394 | 4.4MB | 95MB | 177MB | 32.7ms |

- 縮小前は**1Podあたり約28系列**（約4KB/scrape）。縮小後は**約7系列**（`kube_pod_labels`1 + `kube_pod_status_phase`1 + requests 4（2コンテナ×cpu/memory） + 少数）
- 縮小の方法（どちらも必要）:
  1. KSMに`--metric-allowlist=kube_namespace_labels,kube_pod_labels,kube_pod_status_phase,kube_pod_container_resource_requests`
  2. Prometheusの`metric_relabel_configs`で`kube_pod_status_phase`のRunning以外を捨てる（`regex: kube_pod_status_phase;(Pending|Succeeded|Failed|Unknown)`、`action: drop`）
- PrometheusのRSSは、系列あたり約4.6KB（縮小後、基準との差から算出）。**5万Pod（ADR-0097の上限）に外挿すると、約350k系列、Prometheusの追加は約1.6GB（縮小前は約5GB）**。ワークロードクラスタごとの数値。RSSはGCの余剰を含むので上限寄りの値
- **KSMのRSSはメトリクスを絞っても減らない**（informerのキャッシュが支配的で、1Podあたり約12KB）。5万Podで約600MBになる見込みで、チャートの既定limit（128Mi）は約4,000Podで足りなくなる。クラスタの規模に合わせてresourcesを設定するか、KSMのシャーディングを使う（Phase 1のHelm値）
- rule評価（4本合計、1回）は3,000Podで約30ms。評価間隔30秒でも十分余裕がある。5万Podの値は未測定
- ADR-0087 Risksの「追加コスト」: KSM（約12KB/Pod）とPrometheusの増分（約32KB/Pod、縮小後）。Pod数に比例し、規模の小さいクラスタではほとんど無視できる

## M6: Prometheusの保持期間の検出

- `GET /api/v1/status/flags`の`storage.tsdb.retention.time`（例: `2h`、`15d`）と`storage.tsdb.retention.size`で取れる。`GET /api/v1/status/runtimeinfo`の`storageRetention`は表示用の文字列（`2h`）で、パースしやすいのはflagsのほう
- dev cluster: `--storage.tsdb.retention.time=2h`（`deploy/dev/cluster/prometheus.yaml`）。**最低3日の要件を下回る**ので、devではcollectorが警告を出す。devで実データを溜めたければ、開発用に値を上げる
- 本番チャート（`deploy/helm/prometheus`）: 保持の設定が無く、Prometheusの既定（15d）。要件の3日は満たすが、明示した値にしたほうがよい
- **決定**: Meteringは直接読まないので、`workloadobs-admin`が`GetIntervalUsage`の応答に、クラスタごとの`retention_seconds`（`storage.tsdb.retention.time`をパースしたもの。サイズ基準の保持は`storage.tsdb.retention.size`も合わせて返す）を載せ、Meteringは3日未満のクラスタを起動時・毎時に警告する。取得可能な最古の時刻は、保持期間から導く（`/api/v1/status/tsdb`の`headStats.minTime`はheadの範囲だけで、保持全体の最古ではない）。`workloadobs-admin`の固定テンプレートに`/api/v1/status/flags`を足す（apiserver service proxy経由で届くことは未検証）
