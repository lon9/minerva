# ワークロードクラスタの自動スケールと作成 実装TODO

[ADR-0146](../adr/0146-cluster-capacity-two-lines-standby-clusters-and-node-autoscaling.md)（容量、予備クラスタ、ノードの自動増減）と[ADR-0147](../adr/0147-create-and-join-workload-clusters-from-the-operator-side-cli.md)（クラスタの作成と接続）の実装チェックリスト。決定はADR、詳細な設計は[cluster-autoscaling-design.md](../design/cluster-autoscaling-design.md)を正とし、本書は「何が済んで何が残っているか」を扱う。2026-11-28起草。

**状態: Phase 1と3は完了（2026-11-28）。Phase 4は2026-11-29に実装し、容量とPodのアラートがDiscordに届くことを確認した。ワークロード専用クラスタも確認した。etcdの指標でのアラートの発火は、2026-11-30にKindの`default`で確認した（ノードプールの上限はPhase 9）。Phase 5は決定まで済み、実機でのクラスタ追加の確認が残る。Phase 6は、到達の指標、設定ファイルの読み込み、コマンドの移動、自動化の資格情報、SA作成の再実行、`preflight`、`join`が使うクラスタ固有の値の生成まで。接続情報だけを書く`record-connection`と、`join`の工程1・5・6・9の前の決定も済んだ。`join`は適用前の確認と工程1〜9を実装した。コマンドの通しの実行と、稼働するPlatformへの工程6の適用は、2026-11-30にKindで`wl2`を接続し直して確認した（素のクラスタと実機では未確認）。接続済みのワークロードクラスタへの工程9の適用は未確認である。`verify`は受け入れ検査の全分類を実装し、全部が合格すれば記録する（全部が実際のクラスタで合格した確認はしていない）。`join`の`distribution: k3s`は実装した（2026-11-30）。ノードの事前確認と工程2は、2026-12-02にコンテナで動かした実際のk3s（2台）で確認した（`join`のコマンド全体と、実機は未確認）。`join`の工程6の途中の失敗で稼働中のPlatformがどうなるかと、直接戻す手順を、Kindで確認した（2026-11-30。工程の処理を一時的なテストから実行）。新しいクラスタの追加が途中で失敗すると登録の行が残る。取り除く`clusters remove`を実装した（2026-11-30）。公開アドレスがあるクラスタも削除できるようにした（2026-12-01、Kindで確認）。テナントが自分のクラスタの公開する80と443に届く許可（SEC-018）は、`workload-rbac`に既定で無効の設定として足した（2026-12-01、Kindで確認。公開アドレスがノードに付いた環境では未確認）。テナントが8000で転送ヘッダを偽れる条件は、2026-12-01にKindで再現した（対策は文書だけ。検査する仕組みは無い）。Phase 7は実装し、Kindで自動の切り替えを確認した。`default`以外のクラスタ（`wl2`）へ切り替えた後のデプロイも確認した（2026-11-30）。Phase 9は、台数が固定の環境のノード追加の手順をRUNBOOKに書いた（2026-11-30。2026-12-01にKindの`wl2`でノードを足し、手順1と4を確認した。`verify`と`join`の再実行、実機は未確認。自動増減は未着手）。Phase 0は完了（2026-11-29。OCIでは未確認）。Phase 2（実測）は未実施で、暫定値のまま進める。** PSLは2026-12-01に調査し、登録が無ければ互いに信頼できる利用者に限ると決めた。Phase 10は2026-12-01に設計の案を書き、後回しにすると決めた（実装は未着手。設計書6.9）。ADR-0146とADR-0147は`accepted`である。

## 順序と依存

| Phase | 内容 | 前提 |
|---|---|---|
| 0 | admin系トークンのaudienceの分離 | なし（他と独立） |
| 1 | 容量の線を2本にする | なし（自動化と独立の修正） |
| 2 | 容量の実測 | 1（Functionの上限の値を確かめる） |
| 3 | `STANDBY`と、状態のDB管理 | 1 |
| 4 | 指標と通知 | 1、3 |
| 5 | 接続手順の調査 | なし |
| 6 | `preflight`・`join`・`verify` | 3、5 |
| 7 | `activate`と自動の切り替え | 4、6 |
| 8 | `create` | 6 |
| 9 | ノードの自動増減 | 4 |
| 10 | 再起動なしの追加（後の改善） | 6 |
| 11 | OCIでの実機検証（8と9の実機項目、課金あり） | 8、9の手元で確かめられる範囲 |

実装はテストを先に書く（RED → GREEN）。`go build`・`go test`は変更したパッケージに限る。protoを変えたら`buf generate`を実行する。互換性のためのコードは書かない（未リリース）。

## 着手前に決めること

- [x] ADR-0146の受理（2026-11-28に受理）
- [x] ADR-0147の受理（2026-11-28に受理）。audienceの分離（0147の5）は、再現しなければContextと5を直す（Phase 0）。受理したらStatusと[ADRの索引](../adr/README.md)を更新し、ADR-0097の更新節の「受理されるまで」を直す

## Phase 0: admin系トークンのaudienceの分離（ADR-0147の5）

- [x] 現在の構成で、あるワークロードクラスタ向けのトークンが別のクラスタで通ることを再現する（ワークロードクラスタが2つ必要）。再現しなければ、理由を記録してADR-0147のContextと5を直す（2026-11-29に再現した。ADR-0147の更新）
- [x] トークンの用意の方法を決める（クラスタの数だけのprojected token / TokenRequest API）。ADR-0147の5に追記する（2026-11-29にprojected tokenに決めた。ADR-0147の更新）
- [x] テスト: クラスタA向けのaudienceのトークンを、クラスタBが拒否する（各クラスタに自分のaudienceだけを信頼させることをGoのテストで確かめ、拒否はKindで確認した）
- [x] `deploy/infra/vultr/wire/lib.sh`（`mc_auth_config`、`mc_kube_clusters_values`、`mc_kubeconfig`）と`wire/wire.sh`の`step_trust`
- [x] `deploy/dev/cluster/oidc-trust.sh`と`kube-clusters.sh`
- [x] `kubeClusters`を持つchart（`deploy/dev/cluster/stack-values/kube-clusters.tsv`の9リリース）と、そのchartのテスト
- [x] Kindで確認する: 各admin系が全クラスタに到達でき、別クラスタ向けのトークンは拒否される

分離の後に確認した内容（Kind、`default`と`wl2`、2026-11-29）: `wl2`に`oidc-trust.sh`を実行してから`DEV_WORKLOAD_CLUSTERS=minerva-dev-wl2 DEV_PG_TX_POOLER=1`で`stack.sh up`を実行した / 9リリースのDeploymentのトークンは`wl2`向けの1つだけになった / 全Podが`minerva_kube_cluster_reachable`で`default=1`、`wl2=1`を出した / `wl2`は、`application-admin`の`minerva-workload-api-wl2`のトークンを認証し、`minerva-workload-api-wl3`と、分離前の共通のaudience（`minerva-workload-api`）を拒否した。`wl3`は作らず、別クラスタ向けのaudienceを指定して発行したトークンで確かめた。OCI（k3s）では実行していない（`step_trust`と`step_secrets`は、ノードを差し替えたGoのテストだけ）。

再現の手順（Kind、2026-11-29）: `wl2`を起動し、`service-account-issuer`を固有の値にした単一ノードの`wl3`を作った。`wl3`の信頼設定は`DEV_CLUSTER_STATE_DIR`を一時ディレクトリに、`DEV_PLATFORM_KUBECONFIG`をPlatformのkubeconfigにして`oidc-trust.sh minerva-dev-wl3`で入れた（`wl3`のkubeconfigは`<一時ディレクトリ>/kubeconfig-minerva-dev-wl3`に置く）。`kubectl create token --audience`で発行したトークンを、`KUBECONFIG=/dev/null`と`--server`、`--certificate-authority`、`--token`で使った（通常のkubeconfigはクライアント証明書がトークンより優先される）。`wl3`は削除し、`wl2`は停止に戻した。`wl2`と`wl3`を同時に起動した直後は、ホストのロードアベレージが140まで上がり、トークンの発行がタイムアウトした。

## Phase 1: 容量の線を2本にする（設計書3章）

- [x] テスト（`db/projectrepo`、Dockerが要る）: 配置の線に達したクラスタに新規Projectを配置しない / 配置の線を超えても既存Projectの予約は通る / 予約の線を超える予約は`ErrClusterFull`
- [x] テスト: Functionの上限を超える予約を拒否する / FunctionがFunctionの配置の線に達したクラスタに新規Projectを配置しない
- [x] `db/project/migrations/000008_create_clusters.up.sql`を直接編集する: 線の列、大小の制約、seedの値
- [x] `db/projectrepo/cluster_repository.go`、`project_repository.go`の`Create`、`quota_repository.go`の`Reserve`
- [x] `services/project/cluster_registry.go`: 線の読み込みと検証、既定値、`DefaultClusterCapacityUnits`のコメントの修正
- [x] `proto/paas/project/v1/project_platform.proto`の`ClusterInfo`とMCPの説明、`services/project/platform_server_clusters.go`（`ClusterInfo`に`placement_units`、`reserved_functions`、`function_placement`、`function_capacity`を追加）
- [x] 利用側: `cli-operator/internal/projects`、`sdk/go/projectplatform`、`web/operator-console/src/features/clusters`（とdashboardのテスト）
- [x] `deploy/helm/project-admin/values.yaml`のコメント、`deploy/infra/vultr/wire/lib.sh`の`mc_project_admin_clusters`（`lib.sh`は線を指定せず既定値になるので、変更なし）
- [x] 生成物（`docs/guides/rpc-reference.md`、`web/packages/docs-content/generated`）を作り直し、`docs/guides/RUNBOOK.md`を直す
- [x] Kindの既存のDBへの反映方法を確認する（マイグレーションを直接編集するため）

直接編集した`000008`は、適用済みのDB（`schema_migrations`が10）には反映されない。2026-11-28のKindでは、DBを作り直さず、次のSQLを`project`のDBで実行してから、`make dev-stack-redeploy SVC=project-admin`で入れ替えた。起動時の同期が、設定にあるクラスタの線を上書きする。

```sql
BEGIN;
ALTER TABLE clusters
  ADD COLUMN placement_units INTEGER NOT NULL DEFAULT 40000 CHECK (placement_units >= 0),
  ADD COLUMN function_placement INTEGER NOT NULL DEFAULT 2400 CHECK (function_placement >= 0),
  ADD COLUMN function_capacity INTEGER NOT NULL DEFAULT 3000 CHECK (function_capacity >= 0);
UPDATE clusters SET capacity_units = 50000 WHERE capacity_units = 40000;
ALTER TABLE clusters
  ALTER COLUMN placement_units DROP DEFAULT,
  ALTER COLUMN function_placement DROP DEFAULT,
  ALTER COLUMN function_capacity DROP DEFAULT,
  ADD CONSTRAINT clusters_placement_within_capacity CHECK (placement_units <= capacity_units),
  ADD CONSTRAINT clusters_function_placement_within_capacity CHECK (function_placement <= function_capacity);
COMMIT;
```

確認した内容（Kind、`default`と`wl2`の2クラスタ）: 起動時の同期で4つの線が既定値になる / `minerva-operator projects clusters list`に4つの線とFunction数が出る / `default`をFunctionの配置の線にすると新しいProjectは`wl2`、戻すと`default`に配置される / `default`を予約の線にするとApplicationの作成が`RESOURCE_EXHAUSTED`になり、戻すと作成できる。Functionの予約の線はKindでは確認していない（`db/projectrepo`のテストで確認）。

## Phase 2: 容量の実測

- [ ] TST-09（20,000件規模の負荷計測）を実施する。etcdのdbSize、informerのメモリ、大量listのレイテンシを測る
  - 縮小計測（2026-12-03、Kind `minerva-dev`、利用者が選択: 5,000 Application）: `MINERVA_ETCD_CAPACITY_APPS=5000 MINERVA_ETCD_CAPACITY_QPS=300`（QPSの環境変数を追加）。1 Application = 24オブジェクト、計120,000オブジェクトを5分32秒で作成し、書き込みタイムアウトは出なかった（2026-10-06の10,000件は800 QPSで失敗）。
    - etcd: dbSizeInUse 35MB→449MB、**1オブジェクト3,448バイト、1 Application 82,769バイト**（2026-10-05の2,000件の実測3.3KB／79KBと一致。件数に対して線形）。外挿: 20,000 Applicationで約1.6GB（2.1GBのクォータの約79%で、70%のアラートを超える）。50,000 Applicationは約4.1GBで、クォータ引き上げが要る。
    - informerのキャッシュ（4種のCRD）: 318MB、**1オブジェクト2,655バイト**。外挿: 20,000 Applicationで約1.3GB、50,000 Applicationで約3.2GB（履歴を保持上限いっぱいまで持つ場合）。
    - 大量list（Kindの1ノードetcd、キャッシュを通さない直接のList）: 全クラスタのApplication 5,009件 385ms、全Release 50,005件 3.39秒。クラスタ横断のラベルList（ホスト名の確認）は147ms、1 namespaceのListは40ms。
    - 限界: WSL2の1ノードetcdで、全件reconcileの所要時間とcontrollerのメモリは測っていない（テスト内のキャッシュのみ）。**20,000件の実測と、50,000件の目標の判断は、本番相当のディスクを持つ環境が要る**ため、この項目は未完了のままにする。
- [ ] Functionのクラスタあたり上限3,000（Phase 1で予約の時点の強制を実装済み）を見直す
- [ ] 計測結果で各線の値を決め直し、ADR-0097とADR-0146に追記する

Phase 3以降は、この計測を待たずに暫定値で進められる。

## Phase 3: `STANDBY`と状態のDB管理（設計書4章）

- [x] テスト: 登録したクラスタは`STANDBY`で始まる / `STANDBY`には新規Projectを配置しない / 起動時の同期が既存の行の状態と線を上書きしない
- [x] テスト: 状態の遷移表のとおりに遷移する / 検査に合格していないクラスタは`ACTIVE`にできない
- [x] DB: `STANDBY`、受け入れ検査の合格の記録、状態の制約
- [x] `ClusterState`と`ParseClusters`。設定を正とする項目と、DBを正とする項目を分ける
- [x] 同梱の`default`クラスタ（単一クラスタ構成）が、追加の操作なしで`ACTIVE`のままであることをテストする
- [x] Operator向けRPC: 状態の変更、線の変更、検査結果の記録。呼び出し元の制限（`pkg/caller`。まず人のOperator。自動化用の資格情報はPhase 6で決める）、監査ログ、MCPの注釈（変更系の確認）
- [x] CLI、SDK、Operator Console
- [x] テスト: `STANDBY`のクラスタもIAMのissuer一覧に含まれる
- [x] 状態を設定で指定しているOCIと開発用の設定（`mc_project_admin_clusters`など）と、RUNBOOKを直す
- [x] 追加する行が`STANDBY`になるので、Kindの複数クラスタ構成とOCIの手順に、検査の記録と有効化の工程を足す（無いと`CreateProject`の配置先が無くなる）

Kindの既存のDBには、Phase 1と同じく次のSQLを`project`のDBで実行してから、project-adminを入れ替えた（2026-11-28）。`default`以外の既存の行には、現在の接続の項目と一致しない記録が入るので、`ACTIVE`のまま未検査になる。

```sql
BEGIN;
ALTER TABLE clusters
  ADD COLUMN verified_at TIMESTAMPTZ,
  ADD COLUMN verified_fingerprint TEXT NOT NULL DEFAULT '';
UPDATE clusters SET verified_at = now(),
  verified_fingerprint = CASE WHEN id = 'default' THEN 'bundled' ELSE 'before-adr-0146' END;
ALTER TABLE clusters
  DROP CONSTRAINT clusters_state_check,
  ADD CONSTRAINT clusters_state_check CHECK (state IN ('STANDBY', 'ACTIVE', 'DRAINING')),
  ALTER COLUMN state SET DEFAULT 'STANDBY',
  ADD CONSTRAINT clusters_verification_complete CHECK ((verified_at IS NULL) = (verified_fingerprint = '')),
  ADD CONSTRAINT clusters_active_was_verified CHECK (state <> 'ACTIVE' OR verified_fingerprint <> '');
COMMIT;
```

確認した内容（Kind、`default`と`wl2`）: 再起動の後も状態と線が残る / 検査の記録が無いクラスタの`ACTIVE`化と、違う要約値の記録は`FAILED_PRECONDITION` / `activate-clusters.sh`が実際のCLIのJSON出力で`STANDBY`の`wl2`を`ACTIVE`にし、再実行は何もしない（`STANDBY`はSQLで作った）/ 配置の線が予約の線を超える変更は`INVALID_ARGUMENT` / `ACTIVE`から`STANDBY`は拒否 / `project.cluster.*`の監査ログに成功と失敗が残る。クラスタを新しく登録して`STANDBY`で始まることは、Kindでは確認していない（`db/projectrepo`のテストで確認）。`bootstrap.sh`全体の実行、`defaultClusterUnused`、Operator Consoleの画面操作、OCIの手順も、実機では確認していない。

## Phase 4: 指標と通知（設計書5章）

- [x] Platform: クラスタごとの予約単位、Function数、各線を指標にする
- [x] 増加の速さと、満杯までの日数の計算を決めて実装する（直近7日の増加。3日分のデータが無い間と、増加が0以下の間は出さない）
- [x] 設定: 予備の準備にかかる日数、機材の調達にかかる日数、余裕、固定のしきい値、予備の目標数（`0`を含む）。既定値は暫定で、予備1、準備7日、調達60日、余裕7日、固定のしきい値は8,000単位と480 Function。Kindは予備0
- [x] 通知: 「次の予備を用意する」と「機材を調達する」の2段階。指標が取れないときの通知
- [x] 各ワークロードクラスタのアラート: etcdの使用量、Pod数、スケジュールできないPod、ノードプールの上限。通知先へ届くことを確認する
  - 済み: Pod数（`ClusterPodCountNearLimit`）とスケジュールできないPod（`ClusterPodsUnschedulable`）。etcdは既存の`PaasEtcdDatabaseNearQuota`（`etcd.enabled=true`が要る）。ノードプールの上限は、出力するものが無いのでPhase 9で扱う（上限の状態はスケジュールできないPodに現れる）
  - 済み: Discordへの到達（2026-11-29、`default`クラスタ。下記）
  - 済み: ワークロード専用クラスタ（Kindの`wl2`）での確認（2026-11-29。下記）
  - 済み: etcdの指標に到達できる構成での確認（2026-11-30、Kindの`default`。下記）
- [x] RUNBOOK: アラートごとの対応（`DRAINING`にする条件と戻す条件）

ルールはpromtoolのテスト（`cluster-capacity-alerts.test.yml`、`cluster-physical-alerts.test.yml`）で確認した。テストは`docker run --rm --entrypoint promtool -v "$PWD:/r:ro" -w /r prom/prometheus:v3.14.0 test rules <file>`を`deploy/helm/prometheus/rules`で実行する。

確認した内容（Kind、2026-11-29。クラスタは同梱の`default`で、`wl2`は停止したまま）:

- 指標が設計どおりの名前でPrometheusに入り、容量と物理的な指標のルールがすべて正常に評価された。
- しきい値を一時的に上げ、予備の目標を1にし、スケジュールできないPodを作った。`ClusterCapacityLow`、`ClusterStandbyNeeded`、`ClusterPodsUnschedulable`が発火し、`alertmanager-bridge`を通ってOperator向けの通知に3件とも保存された。条件を戻すと解消した。
- この確認の時点では、`.env`の`ALERTMANAGER_WEBHOOK_URL`がコメントアウトされていて、Discordには届かなかった。
- **Discordへの到達（2026-11-29に追加で確認）:** `.env`の指定を有効にして`stack.sh up`を実行し、同じ方法（予備の目標を1、固定のしきい値を引き上げ、スケジュールできないPodを作成）で、`ClusterCapacityLow`、`ClusterStandbyNeeded`、`ClusterPodsUnschedulable`を発火させた。Alertmanagerのdiscordの送信は57件から70件に増え、失敗は53件（確認の開始前の分）のまま増えなかった。`ClusterCapacityLow`と`ClusterStandbyNeeded`は、Discordのチャンネルに表示されたことを利用者が確認した。`ClusterPodsUnschedulable`は、発火と、その後に送信の失敗が無いことまでを確認した。途中でKindのコントロールプレーンが高負荷で再起動して指標が欠け、`for`の計測がやり直しになった。確認の後、設定は戻し、Podは削除した。
- 満杯までの日数は、3日分のデータが無いのでKindでは出ていない（promtoolのテストだけで確認）。`ClusterHardwareNeeded`、`ClusterCapacityMetricsMissing`、`ClusterPodCountNearLimit`は、Kindでは発火させていない。

ワークロード専用クラスタで確認した内容（Kind、`wl2`、2026-11-29）:

- `wl2`のPrometheusと`kube-state-metrics`は、Phase 4より前のリリースのままで、`cluster-physical`のルールとノードの指標が無かった。2つのリリースと、Secret `monitoring/alertmanager-webhook`（`discord.invalid`だった）を、`stack.sh`の関数で更新した。
- スケジュールできないPodを作ると、15分後に`ClusterPodsUnschedulable`が発火し、`summary`にクラスタ名（`wl2`）が入った。ブリッジを使わない直接の経路で、Discordの送信は2件から3件に増え、失敗は0件だった。Discordのチャンネルの表示は、確認していない。
- **見つかった不具合（修正済み）:** meteringのルールがワークロード専用クラスタでも読み込まれ、`MeteringCollectionMetricsMissing`が発火したままだった。chartの`clusterCapacityAlerts.enabled`を`platformAlerts.enabled`に改め、容量とmeteringのルールをまとめて外すようにした。反映の後に発火していたのは`Watchdog`だけだった。
- `ClusterPodCountNearLimit`は発火させていない。確認の後、Podは削除し、`wl2`は停止に戻した（更新した2つのリリースとSecretは残る）。

etcdの指標で確認した内容（Kind、`default`、2026-11-30）:

- kindのetcdは、指標を`127.0.0.1:2381`でだけ出す。etcdの設定は変えず、コントロールプレーンのノードに一時的な転送Pod（`hostNetwork`、`alpine/socat:1.8.0.3`、12381番から`127.0.0.1:2381`へ）と、chartの既定の宛先になるService `kube-system/etcd`（2381番）を作った。`prometheus`のリリースは、稼働中の値に`etcd.enabled=true`だけを足して更新した。
- `up{job="etcd"}`は1になり、DBは約88MiB、上限は2GiB（約4.1%）だった。
- 70%まで増やすことはせず、chartの写しでしきい値を3%に下げ、件名に確認用と書いた。`for: 10m`は変えていない。適用の約11分後に`PaasEtcdDatabaseNearQuota`が発火し、通知ブリッジを通ってOperator向けの通知に保存された。AlertmanagerのDiscordの送信は5件から6件に増え、失敗は0件だった。指標はどの通知かを区別しない（同じ送信先に生存確認も送る）。この警告がDiscordのチャンネルに表示されたことは、利用者が確認した。70%のしきい値は、promtoolのテストだけで確認している。
- 確認の後、`helm rollback`でリリースを戻し（値とマニフェストが変更前と一致）、転送PodとServiceを削除した。

## Phase 5: 接続手順の調査（ADR-0147の実装時の変更点1）

2026-11-29にコードとスクリプトを読んで調査し、結果を設計書6.5に書いた。クラスタは追加していない。2026-11-29に決定した（ADR-0147の更新）: Helmの値の正は運用者が共有する値ディレクトリにする。各サービスの認識は指標で確認する。

- [x] `wire/wire.sh`と`wire/prereqs.sh`の手順を、共通の処理とOCI固有の処理に分けて一覧にする
- [x] `deploy/dev/cluster/bootstrap.sh`を1クラスタ分だけ安全に実行できるか確認する。そのままではできない（手元のoverlayが無いと、既存のSAのsecretをローテーションする）。`join`で作り直す
- [ ] クラスタの追加で変わるもの（ADR-0147のContextの表）を実機で確認し、漏れを足す。コードでの確認と、漏れの追記（設計書6.5）は済み
  - 2026-12-04にKind（`minerva-dev`）で、表の1行目（project-adminのクラスタ一覧）を実行中に確認した。`project-admin-clusters` ConfigMapに`probe3`を足すと、再起動なしで約60秒後に`clusters list`へ`STANDBY`・未検査の行として出た（ConfigMapの反映とサービスの読み直しの合計）。ConfigMapを元に戻しても行は消えない（取り除くのは`clusters remove`のRPCだけ。設計の意図どおり）。確認用の行は、DBから直接消した。2行目（kube-clusters）は同日の別の計測で確認済み。
  - **未確認:** 3行目（iam-adminのCA）。開発スタックのiam-adminは`IAM_ADMIN_CLUSTER_JWKS_ALLOW_HTTP`でJWKSをHTTPで読み、CAのファイルをマウントしていないので、実行中の差し替えは確かめられない。単体テストのみ。
- [x] 既存のクラスタに必要な変更（`egressPortLimits`など）と、ネットワーク許可を差し込む方法を決める。必要な変更は設計書6.5。許可は`manual`と`hook`から選ぶ（2026-11-29、ADR-0147の更新）
- [x] 設定ファイルの形式（設計書6章の案）と、秘密の参照の方法を確定する（2026-11-29。クラスタごとに1ファイル、秘密は`file:`か`env:`の参照、`valuesDir`を追加）
- [x] Platform側の各サービスがクラスタを認識して到達できることの確認方法を決める。対象サービスの一覧を作る（指標で確認する。設計書6.5）
- [x] 前提条件（マシン、LB、DNS、ストレージ）を文書にする
- [x] 調査結果を設計書に反映し、決定が変わる場合はADR-0147に追記する（値の正、認識の確認方法、設定ファイル、ネットワークの許可、自動化の資格情報を追記した）

## Phase 6: `preflight`・`join`・`verify`（設計書6章）

- [x] `pkg/kubeclient.Registry`が、クラスタごとの到達の可否を指標にする（ADR-0147の更新）。`minerva_kube_cluster_reachable{cluster}`を9リリースが出す（設計書6.5）
- [x] `join`の実装の前に決める: クラスタ固有の値は`join`が生成する / 工程はGoで実装する / 通しの検査は`verify`がCRDを直接作る / フックに渡すJSONの形（2026-11-29、ADR-0147の更新）
- [x] `join`が生成するクラスタ固有の値: `lib.sh`の`mc_workload_values`をGoに移し、同じ入力で同じ内容になることをテストする。設定ファイルにPlatformのドメインの項目を足し、値ディレクトリの中の配置を決める（2026-11-29。`cli-operator/internal/clusters/clustervalues`、`platform.domain`、値の5層。設計書6.3。`join`からは、まだ呼んでいない。helmfileの層の優先順位は`helmfile template`で確認した。実際のクラスタには適用していない）
- [x] `egressPortLimits`に要る全ノードの公開アドレスの取得元を決める（2026-11-29: 利用者が設定ファイルに書く。必須で、無ければ`none`。接続情報から制限を作る`Inventory.EgressPortLimits`まで実装した。ADR-0147の更新）
- [x] `join`の工程9の前に決める: テナントのドメインと`distribution`は`connection.yaml`に置く。`platform.publicAddresses`が`platform/connection.yaml`と食い違えば失敗させる（`platform.domain`も同じ。2026-11-29、ADR-0147の更新。項目と判定は実装済み）
- [x] `join`が適用を拒否するようにする前に作る: 接続情報だけを書く経路。`minerva-operator clusters record-connection`（何も適用しない。設計書6.3。2026-11-29にKindの`wl2`で確認した。`--ca-file`の経路は単体テストだけ）
- [x] `join`の工程6の前に決める: `default`がワークロードを動かすかは、`platform/connection.yaml`の必須の`defaultRunsWorkloads`に書く（2026-11-29、ADR-0147の更新）。`default`の接続を値に残す実装は、工程6で行う
- [x] `join`の工程5の前に決める: `base/`と`shared/`は利用者が用意し、無ければ`join`は何も変更せずに失敗する（2026-11-29、ADR-0147の更新）。判定の実装と、必要な内容の文書は、`join`で行う
- [x] `join`は信頼済みSAの登録の工程で、実行者が人のOperatorでなければ止まり、登録の後の再実行で続きから進む（2026-11-29。単体テスト。人でない再実行は、Secretとclient IDがそろっていれば、登録を確かめ直さずに通過する。設計書6.3）
- [x] `join`が値ディレクトリを入力にし、登録済みの全クラスタが含まれないと適用しないことをテストする（2026-11-29: `clustervalues.PlanJoin`と`join`の`guard.values`。適用前の確認が1つでも失敗すると、クラスタ、Platform、外部コマンド、値ディレクトリのどれも変更しないことをテストした。実際のクラスタでは確かめていない）
- [x] クラスタ別の信頼済みSAの作成を、実行者の手元のファイルに依存せず再実行できるようにする（設計書6.5。2026-11-29に`bootstrap.sh`を直した。`join`での実装は`join`の項目で行う）
- [x] `minerva-operator clusters`のコマンド名を確定する（2026-11-29。`projects clusters`の4コマンドを移した。ADR-0147の更新）
- [x] CIや外部の自動化が使う資格情報を決める（設計書4.4）。専用の信頼済みシステムサービス（2026-11-29）
- [x] 自動化専用の信頼済みシステムサービスを登録し、`pkg/caller`で必要なRPC（`ListClusters`、`SetClusterState`、`RecordClusterVerification`）だけを許可する（サービスグループ`cluster-automation`。登録はインストールごとに人のOperatorが行う。RUNBOOK。設計書4.4）
- [x] 接続の工程のうち、信頼済みSAの登録を自動化のサービスに許すかを決める（2026-11-29: 許さず、人のOperatorが実行する。ADR-0147の更新）
- [x] 設定ファイルの読み込みと検証（テストを先に書く）。`cli-operator/internal/clusterconfig`。使うコマンドは`preflight`
- [x] ネットワーク許可のフックに渡す引数と、終了の扱いを決める（2026-11-29: 必要な許可をJSONで標準入力に渡す。終了コード0以外は失敗、上限10分。ADR-0147の更新。`join`の工程3として実装した。実際のフックは実行していない）
- [x] `preflight`: 何も変更せずに前提条件を検査する（`minerva-operator clusters preflight`、`cli-operator/internal/clusters/preflight`。項目は設計書6.7。2026-11-29にKindの`wl2`で`existing`として確認した。`k3s`のSSHの検査は実機で未確認）
- [x] `join`の工程1の前に決める: ACMEのアカウントと通知先は設定ファイルに書く（`acme.email`、`acme.server`、`secrets.alertmanagerWebhook`。実装済み）。工程6の前に決める: Platformの値はファイルに書き、kubeconfigのSecretとCAのConfigMapは`join`がAPIで適用する（2026-11-29、ADR-0147の更新）
- [x] `join`の適用前の確認と工程1〜5（`minerva-operator clusters join`。前提の導入、信頼の確認、ネットワークの許可、mTLSの配布、helmfile。`existing`だけ。設計書6.3。2026-11-29）
- [x] `join`の工程6の前に決める: Platformから接続先に接続するURLは、設定ファイルの必須の`apiServerURL`にする。Platformのhelmfileは、接続を持つ11リリースだけを適用する（2026-11-29、ADR-0147の更新）
- [x] `join`の工程6: `STANDBY`での登録とPlatform側の設定の適用・rollout（2026-11-29。設計書6.3。稼働中の接続を削除・変更する適用は、適用前の確認で拒否する。`preflight`に`cluster.jwks`を足した）
- [x] `join`の工程6を、稼働するPlatformに対して実行して確認する（`helmfile sync`を含む。2026-11-30にKindで確認。下の「`join`をKindで通した内容」）
- [x] `join`の工程7と8: 信頼済みSAとHydra client、helmfileの再適用（2026-11-29。設計書6.3。Kindの`wl2`で、既存のSAに対する工程7と、工程8の注釈を確認した。新しいSAの作成、secretの作り直し、自動化の資格情報、工程8の`helmfile sync`は実機で未実行）
- [x] `join`の工程9: 接続済みのクラスタ（兼任の`default`を含む）のorchestratorに、新しい`egressPortLimits`を適用する（`--connected-config`。適用前の確認は、設定ファイルと、制限のほかに変わらないことと、稼働中の制限が外れないこと。2026-11-29。設計書6.3。`default`の分はKindで確認した）
- [x] `--connected-config`のファイルは、工程9が使う8項目だけを読んで検証する（2026-11-30に利用者が実装を選択。`clusterconfig.LoadConnected`と型`Connected`。単体テストと、コマンドのテスト）。`-f`のファイルは、これまでどおり全項目を検証する。`verify`は変えていないので、`acme.email`と秘密の参照が解決できることを要る（2026-11-30の`wl2`の実行では、仮の`file:`の参照で足りた）
- [x] `join`の工程9を、接続済みのワークロードクラスタに対して実行して確認する（2026-12-01にKindの`wl2`で、一時的なテストから工程9の処理を実行し、orchestratorに新しい制限が入った。**コマンドでは未確認。** `wl2`のイメージが古く、NetworkPolicyへの反映は確かめていない。工程9の対象は、追加するクラスタ以外の接続済みのクラスタなので、`wl2`を対象にするコマンドの確認には、工程1〜8を通る3つ目の実クラスタが要る。`wl2`の`orchestrator`のイメージの更新も要る）（2026-12-13 記録: 2026-12-12 の Vultr の 1 回目の窓で、`join`コマンドの工程9が接続済みの`w1`に対して`PASS`。NetworkPolicy への反映を個別に読んだ記録は無い。[Vultr 版](./vultr-multicluster-test-env-implementation-todo.md)）
- [x] `join`の工程9の前に決める: 接続済みの各クラスタの設定ファイルも`join`に渡す（2026-11-29、ADR-0147の更新）
- [x] `join`の工程9の前に決める: Platformがワークロードを兼任する構成にも追加できるようにし、`default`のorchestratorも`join`が適用する（2026-11-29、ADR-0147の更新）
- [x] SEC-018: ノードに公開アドレスが付いている構成で、テナントが自分のクラスタの公開する80と443に届くようにする（2026-12-01に利用者が選択: 案C（`toEntities: [host, remote-node]`の80と443）と、TraefikのPodの9443と9080への許可。ADR-0081の更新）。`workload-rbac`の`tenantPublicIngress.enabled`（**既定は無効**）。測定と実装の確認は設計書6.3。Kindの`wl2`で、描画したポリシーと実際のTraefik（確認の間だけ`hostPort`を追加）で、届く宛先と届かない宛先を確かめた（2026-12-01）
- [ ] SEC-018の許可を、公開アドレスがノードに付いた実際の環境で確認する。NodePort、ノードのアドレスを使う`LoadBalancer`、IPv6、兼任の構成（Caddy）、`join`の再実行での適用も未確認（2026-12-13 利用者の決定: Vultr の検証環境では、NodePort、ノードのアドレスを使う `LoadBalancer`、兼任の構成は対象にしない。未確認のまま。[Vultr 版](./vultr-multicluster-test-env-implementation-todo.md)）
- [x] 確認する（SEC-018の調査で気付いた点）: テナントのPodは、今の`allow-egress-minerva-gateway`でTraefikの8000に直接届く。`web`の`forwardedHeaders.trustedIPs`にPodのアドレス範囲が入り、`webClientIPDepth`が1以上なら、テナントは`X-Forwarded-For`を偽れる（2026-12-01にKindで再現した。下の「転送ヘッダの偽装を確認した内容」）
- [x] 上の偽装への対策（2026-12-01に利用者が選択: 文書だけ）。テナントのPodが接続元にできるアドレスを`trustedIPs`に入れないことを、chartの`values.yaml`、RUNBOOKの「Trusted proxies on the web entryPoint」、ADR-0145に書いた。**誤った設定は、検出も防止もされない。** テナント専用のentryPointと、8000の許可を外せるようにする案は、実施していない
- [x] 兼任の構成で、工程6が`default`のCAを`cluster-ca`から落とさないようにする（Platformの`kube-root-ca.crt`を含める。2026-11-29。単体テストと、Kindで読めることの確認だけで、このCAを使うJWKSの取得は実機で未確認。問題そのものも再現していない）
- [x] `join`の`distribution: k3s`の前に決める: `kubeconfigFile`は`k3s`でも指定する / ノードに`role`を書く / Platformのapiserverは`platform.apiServerURL` / `registry-credential-provider`はビルド済みを指定する（2026-11-30に利用者が選択、ADR-0147の更新）
- [x] `join`の`distribution: k3s`: 工程2（SSHでapiserverの信頼を設定する）と、ノードの設定（`registry-auth`、`pull-credentials`）。適用前の確認`guard.nodes`、`preflight`のクラスタの検査、`verify`の構成の`k3s`の除外の削除も（2026-11-30。単体テストだけ。ノードのコマンドは、実際の`sh`と偽の`sudo`、`systemctl`、`k3s`で実行した。設計書6.3）
- [x] `join`の`distribution: k3s`の`guard.nodes`と工程2を、実際のk3sとSSHで確認する（2026-12-02。特権コンテナ2台（`server`1台、`agent`1台）の`v1.37.0+k3s1`を、一時的なテストから実行した。`+`の追記と、認証情報だけの`registries.yaml`は効いた。下の「`k3s`のノードの設定を確認した内容」）
- [ ] `join`の`distribution: k3s`の残りを確認する: 実機（仮想マシンを含む）、`server`が複数台の構成、arm64、`join`のコマンド全体（工程1と3〜9）、テナントのイメージを実際のPlatformのレジストリから取得できること、`preflight`の`cluster.jwks`の合格（k3sで要る指定を含む）、CiliumとgVisorを入れた構成、`verify`
- [ ] `join`の再実行: 各工程の途中で失敗させ、再実行で続きから完了することを確認する（単体テストは、失敗の経路がある全工程で確認した。工程1、5、6、9は2026-11-29、工程3、4、7、8は2026-11-30。工程2は`existing`では何もしないので、失敗の経路が無い。`k3s`の工程2は、ノードの再起動の失敗の後の再実行を単体テストで確認し、2026-12-02にコンテナの実際のk3sで`agent`の失敗についても確認した（コマンドではない）。工程1と4の再適用と、工程9の`default`の再適用はKindでも確認した。2026-11-30のKindでは、工程1で2回失敗した後の再実行で完了し、接続済みの状態の再実行も完了した。工程6の途中の失敗の後の再実行は、一時的なテストから工程6の処理を実行して確認した。ほかの工程の途中の失敗は、実機で確認していない）
- [x] `join`の失敗時に、稼働中のPlatformがどうなるかを確認し、戻し方をRUNBOOKに書く（2026-11-30にKindで、成功した`join`の後の`helm rollback`を試し、戻らないものをRUNBOOKに足した。工程1の失敗はPlatformを変更しなかった。工程6の途中の失敗は、一時的なテストから工程6の処理を稼働中のPlatformに実行して確認した（コマンドではない。設計書6.3）。失敗した直後の状態から直接戻す手順は、実行していない）
- [x] 工程6が途中で失敗した直後の状態から、直接戻す手順を確認する（2026-11-30にKindで確認。値、マニフェスト、Secret、登録が控えと一致した。工程6の処理を一時的なテストから実行。設計書6.3）
- [x] インストールに新しいクラスタの追加で、工程6が途中で失敗した場合を確認する（2026-11-30にKindで、到達できない架空のクラスタで確認。`STANDBY`・未検査の行が残り、戻しても消えない。影響は設計書6.3とRUNBOOK）
- [x] 登録したクラスタを取り除く手段を決める（2026-11-30に利用者が選択: 削除のコマンドを作る。ADR-0147の更新）
- [x] `minerva-operator clusters remove`と`RemoveCluster` RPC: 一度もProjectを持っていないクラスタを取り除く。project-adminは一覧に無いクラスタを`ACTIVE`にしない（設計書6.8。2026-11-30）
- [x] `clusters remove`をKindで確認する（2026-11-30。工程6の途中で失敗した架空のクラスタを、中途の状態から取り除いた。設計書6.8）
- [x] `clusters remove`を、工程7以降まで進んだクラスタ（信頼済みSAとクライアント証明書がある）に対して確認する（2026-12-01にKindで確認。接続先は偽で、クライアント証明書は工程4でなく手で作った。設計書6.8）
- [x] ノードの公開アドレスがあるクラスタの削除: 残るorchestratorの制限を、残るクラスタの接続情報から作り直して適用する。`--connected-config`を取る（2026-12-01に利用者が実装を選択。単体テストと、Kindの`default`と`wl2`で確認。設計書6.8、ADR-0147の更新）
- [x] `verify`: 設計書6章の検査項目。受け入れ検査に含める分類は全部実装した（2026-11-29）。Bindingを使うWorkload Identityの交換と、テナントのイメージの取得は、`activate`の後の確認にした（利用者が選択、ADR-0147の更新。RUNBOOK）
- [x] `verify`: 身元のissuerの信頼（`identity.trust`と、IAMの`CheckClusterTokenTrust`。設計書6.4）。Kindの`default`で、実際のIAMに対して合格と、別のaudienceの拒否を確認した
- [x] `identity.trust`を、`default`以外のクラスタと、`cluster-automation`の資格情報で確認する（2026-11-30にKindの`wl2`で、人のOperatorと`cluster-automation`の資格情報のそれぞれで合格した。下記）
- [x] `verify`: 監視（`monitoring`。検査用のアラートを1件送り、通知先が受け付けたことを指標で確かめて、無効化する。設計書6.4）。Kindの`default`で、実際のDiscordに対して合格を確認した（2026-11-29）
- [x] `monitoring`を、ワークロード専用クラスタ（`join`で入れたもの）で確認する（2026-11-30にKindで、`join`で接続し直した`wl2`で合格した。検査用の通知がDiscordに表示されたことは、利用者が確認した。下記）
- [x] `verify`: ストレージと公開（`storage-ingress.volume`と`storage-ingress.entrance`。設計書6.4）。`volume`はKindの`default`で合格し、`entrance`は開発用の証明書の名前の不一致で不合格になることを確認した（2026-11-29）
- [ ] `storage-ingress.entrance`の合格を、公的な証明書を持つ実際の入口で確認する
- [x] `verify`: 通し（`end-to-end`）。`--probe-image`を既存のイメージのBuildにして、workerのApplicationを作り、`Ready`と削除を確かめる（2026-11-29に利用者が選択、ADR-0147の更新。設計書6.4。Kindの`default`で、合格と、取得できないイメージの不合格を確認した）
- [x] 通しの検査を、ワークロード専用クラスタ（`join`で入れたもの）と、公開レジストリのタグ指定の参照で確認する（2026-11-30にKindで、`join`で接続し直した`wl2`で合格した。公開レジストリのタグ指定は、2026-12-01に`wl2`（接続し直していない状態）で、一時的なテストから通しの検査だけを実行して合格した。`docker.io/rancher/mirrored-pause:3.6`がdigestに解決された。設計書6.4）
- [x] 通しの検査がPlatformに残す通知のイベント（`build.succeeded`と`release.rollout_succeeded`の2件）の扱いを決める。**期限で打ち切る（2026-11-29に利用者が選択）:** 保存から24時間を過ぎても`PermissionDenied`のイベントを、notification-workerが失敗として確定する。他のエラーは期限なく再試行する。`notification_events`に`stored_at`を足した（`000007`を直接編集。Kindの既存のDBには`ALTER TABLE notification_events ADD COLUMN stored_at TIMESTAMPTZ NOT NULL DEFAULT now();`を`notification`のDBで実行した）。Kindで、25時間前にした2件の打ち切りと、新しいイベントの再試行を確認した。
- [x] `verify`のPlatformへの通信の確かめ方を決める（2026-11-29に利用者が選択: 8002番は専用のNamespace、443番と4222番は検査用のEnvironmentから、TLSでサーバー証明書まで検証。ADR-0147の更新）
- [x] `verify`: Platformへの通信（`to-platform.system`と`to-platform.tenant`。`--probe-image`が要る。設計書6.4。Kindの`default`で、mTLSを必須にする2つの入口の合格と、不合格の表示を確認した）
- [ ] `to-platform`を、全部の宛先が合格する実際のPlatformと、`join`で入れたワークロード専用クラスタで確認する（Kindの開発スタックには、`platform.domain`の名前と公的な証明書が無い）
- [x] `verify`の検査用のイメージを決める（2026-11-29に利用者が選択: このリポジトリの専用の最小イメージ。ADR-0147の更新）
- [x] `verify`: 隔離（`isolation`）。`cmd/cluster-verify-probe`と、目印を付けた2つのEnvironment。`--probe-image`を指定した場合だけ実行する（2026-11-29。設計書6.4。Kindの`default`で、合格、漏れの検出、中断分の削除を確認した）
- [x] リソースを作る2つ目の検査を足す前に直す（2026-11-29）: 実行IDを`Run`ごとに1つにした。残った分の掃除は検査の前に1回だけ行い、各検査の後始末は自分の実行IDの分だけにした。目印を付けたNamespaceも掃除する（単体テスト。Namespaceの掃除は実機で未確認）
- [ ] 隔離の検査を、ワークロード専用クラスタ（`join`で入れたもの）と、非公開のレジストリのイメージで確認する。クラウドのメタデータの拒否は、メタデータのサービスがある環境でだけ意味がある（2026-11-30にKindで、`join`で接続し直した`wl2`で合格した。非公開のレジストリのイメージは確認していない。下記）
- [x] `verify`の残りで検査用のリソースを作る場合の扱いを決める（2026-11-29に利用者が選択: 実行ごとに目印のラベルを付けた専用のNamespaceを作り、終了時に削除する。中断で残った分は、次の実行の最初に削除する。通しの検査のEnvironmentが作るNamespaceも同じ扱いにする。同じクラスタへの`verify`の同時実行は対応しない。リソースを作る検査は未実装）
- [x] `verify`: このクラスタ向けのaudienceのトークンを、Platformと他の登録済みクラスタが拒否する（`identity.audience`。2026-11-29に利用者が選択: 他のクラスタには`connection.yaml`のURLとCAで接続する。設計書6.4）
- [x] `identity.audience`を、実際に2つのワークロードクラスタがある構成で確認する（Kindでは、2つ目の接続先を差し替えて確認した。2026-12-04にKindの`minerva-dev`（Platform）と`wl2`の2クラスタで`clusters verify`を実行し、`identity.audience`は`wl2 accepts the token for audience minerva-workload-api-wl2, and the Platform and 0 other workload cluster(s) refuse it`で合格した。ただし他のワークロードクラスタが0なので、**「別のワークロードクラスタが拒否する」側は未確認**のまま。`default`はPlatformの同梱クラスタで`verify`の対象にできず、3つ目のクラスタ（OIDC信頼つき）はメモリの都合で立てていない）（2026-12-12: Vultr で `w1` と `bare` の 2 クラスタがある状態の `verify bare` が、「Platform と他の 1 クラスタが拒否する」で合格。[Vultr 版](./vultr-multicluster-test-env-implementation-todo.md)）
- [x] `verify`: 構成（ノードのアーキテクチャとReady、必要なCRD、コンポーネントのrollout）。接続先のissuerが登録と違えば読まない（2026-11-29。設計書6.4）。`distribution: existing`だけ
- [x] `verify`の構成を、`join`で入れたワークロード専用クラスタに対して実行して確認する（2026-11-30にKindで、`join`で接続し直した`wl2`で4項目が合格した。下記）
- [x] `verify`: Platform側の全対象サービスがクラスタを認識していること。1つでも欠ければ不合格になることをテストする。判定は`cli-operator/internal/clusters/verify`の`CheckRecognition`で、readyなPodを名前で指標と突き合わせる（設計書6.5。2026-11-29にKindで確認。`minerva-operator clusters verify`から呼ぶ。コマンドは、未実装の分類を`SKIP`と表示して、常に失敗で終わる。設計書6.4）
- [x] `verify`の合格を登録情報に記録する。全部の検査が`PASS`の場合だけで、検査の**前**に`ListClusters`で読んだ`connection_fingerprint`を送る（接続の項目が変わると合格が無効になるのは、Phase 3で実装済み）。2026-11-29、単体テストで確認した
- [ ] 全部の検査が実際のクラスタで合格し、合格が記録されることを確認する（`join`で入れたワークロード専用クラスタ、公的な証明書を持つPlatformと入口が要る。Kindの開発スタックでは、`to-platform`と`storage-ingress.entrance`が合格しない）
- [x] Kindで通し確認する（既存のクラスタとして接続する経路。2026-11-30に利用者が再開を選択。`join`と`verify`の実行まで。`verify`の全項目の合格と、素のクラスタからの接続は含まない。下記）

`k3s`のノードの設定を確認した内容（2026-12-02。Kindではなく、systemdとsshdを入れた特権コンテナ2台に、公式インストーラで`v1.37.0+k3s1`を入れた。Platformは`minerva-dev`。詳細は設計書6.3の「実際のk3sでの確認」）:

- 実行したのは、`preflight`の全項目（匿名のJWKSを許可する前の1回。`cluster.jwks`の合格は確かめていない）と、`join`の`guard.secrets`、`guard.nodes`、工程2である。工程2の後に、`preflight`の`cluster.trust`と同じ確認を実行した。`join`の内部の処理は、一時的なテストから呼んだ（テストはコミットしていない）。
- 合格: 工程2（2台とも再起動）、Platformのトークンの受け付け、`+`の無い利用者の`service-account-issuer`が残ること、認証情報だけの`registries.yaml`での非公開イメージの取得（工程2の前は認証情報が無くて失敗した）、他のレジストリの取得、kubeletがcredential providerを2台とも呼んで成功すること。
- 再実行: 変更が無ければ再起動しない。`agent`の再起動を失敗させた後は、原因を除いて再実行すると`agent`だけを再起動した。**unitが`active`でない間の再実行は、`guard.nodes`が拒否する。**
- 確認していないものは、上の未完了の項目に書いた。コンテナ、ボリューム、イメージは削除した。

転送ヘッダの偽装を確認した内容（Kindの`default`、2026-12-01）:

- 準備: 稼働中の`traefik`リリースを、一時的に`trustedIPs: [10.244.0.0/16]`（KindのPodの範囲）と`webClientIPDepth: 1`にした。描画の差は、レート制限5件の`sourceCriterion`とTraefikの引数1行だけだった。送信元は、既存のEnvironmentのNamespaceに作ったgVisorのPod（そのNamespaceのNetworkPolicyの下）で、宛先は`/iam/login`（毎秒5件、burst 20）である。
- 何も信頼しない元の設定: 120件の送信で、ヘッダ無しは56件、毎回違う偽のアドレスは37件が429だった（件数は送信にかかった時間で変わる）。偽装しても制限は効いた。
- 信頼する設定: 毎回違うアドレスは、120件で429が0件だった。同じアドレスは30件だった。
- 他の利用者の枠: 1つのPodが、あるアドレスを名乗って30秒間送り続けた（通ったのは141件、429が20,259件）。その間、別のPodから同じアドレスで送った20件は全部429、違うアドレスの20件は全部通った。2つ目のPodは、信頼するプロキシが中継する利用者の代わりである。
- 信頼先を1つのアドレス（workerの`cilium_host`の`/32`）に絞ると、毎回違うアドレスでも120件で17件が429になった（同じアドレスは15件）。
- 影響の範囲: レート制限5件（ログイン、レジストリ、S3、Webhook、Workload Identityの交換）が同じ`sourceCriterion`を使う。実際に送ったのはログインだけである。
- 今ある構成で、この組み合わせになるものは見つかっていない。Kindの開発スタックは何も信頼しない。OCIのPlatformはPodの範囲を信頼するが、テナントを動かさない。Caddyと実際のk3sを使う兼任の構成では確かめていない。
- 確認の後、`helm rollback traefik 20`で戻し、値とマニフェストが控えと一致することを確かめて、Podを削除した。
- 開始の時点で`iam-admin`がCrashLoopBackOff（ValkeyのDNSの解決がタイムアウト）だった。Podを作り直すと起動した。原因は調べていない。

`join`をKindで通した内容（`default`と`wl2`、2026-11-30。準備、結果、戻し方の詳細は設計書6.3の「Kindの開発スタックで通した確認」）:

- 準備の方法は利用者が選んだ。テナントの証明書は自己署名を先に置き、生成される接続先は`wl2/values/`で今のNodePortに上書きし、確認の後に元へ戻す。
- 適用前の確認と全工程が合格した。工程1で2回失敗した後（ワーカーノードの起動忘れと、起動直後の高負荷）、再実行で完了した。接続済みの状態の再実行も合格し、コンポーネントは再起動しなかった。
- `verify`は15項目のうち11項目が合格した。不合格は、`to-platform`の2項目と`storage-ingress.entrance`（Kindに名前が無い、またはループバックを指す）と、`storage-ingress.volume`（検査用のイメージがコードより古い）である。何も記録されていない。
- 検査用の通知がDiscordに1通送られた。受け付けはコマンドで確認し、Discordに表示されたことは利用者が確認した。
- 戻した後、両クラスタの全リリースの値は控えと一致し、`wl2`は`VERIFIED`に戻った。`wl2`は停止した。
- 確かめていないもの: 生成した接続先での通信、接続済みのワークロードクラスタへの工程9、制限が変わる工程9（`publicAddresses`はどちらも`none`だった）、工程3の確認（`--network-admitted`で省いた）、素のクラスタからの接続。

`verify`のコマンドを通しで実行した内容（Kind、`wl2`、2026-11-30。`--probe-image`はdigest固定の検査用イメージ、資格情報は人のOperator）:

- 15項目のうち12項目が合格した: `registration`、`composition`の4項目、`isolation`、`end-to-end`、`storage-ingress.volume`、`monitoring`、`platform.recognition`、`identity.audience`、`identity.trust`。
- 3項目が不合格だった。`to-platform.system`は、`wl2`に`platform-ca`のConfigMapが無い（`join`が配るもので、開発スタックには無い）。`to-platform.tenant`と`storage-ingress.entrance`は、`localtest.me`の名前がループバックを指し、接続できない。コマンドは何も記録せずに失敗で終わり、登録の合格の記録は変わらなかった。
- `identity.audience`で拒否を確かめたのは、Platformだけである（他のワークロードクラスタは0件。`default`はPlatformとして数える）。
- 終了の後、`wl2`に目印の付いたNamespaceとPVCは残っていなかった。
- `wl2`は`stack.sh workload`で入れたクラスタである。設定ファイルと値ディレクトリは一時的に作り、接続情報は`record-connection`で書いた。
- 監視の検査は、通知先が通知を受け付けたことを確認した。Discordに届いたことは、利用者が確認した。

`cluster-automation`の資格情報で`verify`を実行した内容（Kind、`wl2`、2026-11-30。`--probe-image`なし）:

- 信頼を取り消してあった確認用のSA（`cluster-automation-kindcheck`）のsecretを作り直し、サービスグループ`cluster-automation`で登録した。環境変数の資格情報で`clusters list`は成功し、`trusted-system-services list`は`PERMISSION_DENIED`だった。
- 同じ資格情報の`verify`は、`registration`、`composition`の4項目、`monitoring`（Discordに検査用の通知が1通送られる。表示は確認していない）、`platform.recognition`、`identity.audience`、`identity.trust`が合格した。`--probe-image`が要る検査は`SKIP`で、`storage-ingress.entrance`は`localtest.me`がループバックを指すので不合格だった。何も記録せずに終わった（`verify`からの合格の記録は、この資格情報では確かめていない）。
- 確認の後、信頼を取り消して一覧から消えたことを確かめ、secretをもう一度作り直して控えを残さなかった。SAは、削除のコマンドが無いのでKindに残る。`wl2`に目印の付いたNamespaceとPVCは残らず、`wl2`は停止した。

到達の指標を確認した内容（Kind、2026-11-29。9リリースを入れ替えた）: `wl2`の停止中は、全Podが`default=1`、`wl2=0`の計18系列を出し、理由が警告のログに出た。`wl2`を起動すると、再起動なしで9リリースとも`wl2=1`になり、復帰のログが出た。`wl2`を再び停止すると、9リリースとも`wl2=0`に戻った。Phase 0の再現でホストの負荷が高かった間は、`application-admin`で`default`の確認も一時的にタイムアウトし、約17秒後に復帰した。`verify`は1回の結果で決めず、一定の時間内に全Podが`1`になることを待つ。到達できないクラスタのアラートは作っていない。

自動化の資格情報を確認した内容（Kind、2026-11-29。`project-admin`を入れ替えた。`wl2`は停止のまま）: 確認用のSAをサービスグループ`cluster-automation`で登録し、環境変数の資格情報でCLIを実行した。`clusters list`、`wl2`への現在と同じ状態の`set-state`、現在の要約値の`record-verification`は成功し、違う要約値は`FAILED_PRECONDITION`だった。`set-limits`、`projects deletions list`、`trusted-system-services register`は`PERMISSION_DENIED`だった。監査ログの実行者は`service_account`だった。信頼を取り消すと、`clusters list`も拒否された。確認用のSA（`cluster-automation-kindcheck`）は、削除のコマンドが無いので、信頼を取り消した状態でKindに残っている。別の状態への`set-state`は、Kindでは行っていない（単体テストだけ）。

SA作成の再実行を確認した内容（2026-11-29）: 手元にファイルが無い状態での再実行は、ノードを差し替えたGoのテスト（`deploy/infra/vultr/wire/bootstrap_rerun_test.go`）で確かめた。Kindでは、`bootstrap.sh`のリリースを読む関数だけを実行し、24のDeploymentで、稼働中のリリースのclient IDが手元のoverlayと一致することを確かめた（読み取りのみ）。**Kindで`bootstrap.sh`全体を再実行してはいない。**

自動化の資格情報の残る範囲（2026-11-29、コードで確認）: 監査と通知の取り込みと、Storageのシステムバケット（自分のグループ名の範囲）は、他の信頼済みシステムサービスと同じく使える（設計書4.4）。塞ぐかは未決である。塞ぐには、取り込み用のaudienceを付けないサービスグループや、取り込み側の許可表が要る。

`join`の工程1と4を確認した内容（Kind、2026-11-29）: 使い捨ての単一ノードクラスタ（`minerva-join-check`。接続先とPlatformを兼ねる。確認の後に削除した）で、工程の処理を一時的なテストから実行した。ACMEのサーバーは到達できないURLにした。工程1はワイルドカード証明書の待ちだけが失敗し、工程4は成功した。再実行は競合なく通り、クライアント証明書は再発行されず、書き換えたclient secretと、Knativeの3つのConfigMapの設定は残った。`join`のコマンドの通しの実行、適用前の確認、工程3と5は、実機では確認していない。

共有の証明書の扱い（Kind、2026-11-29）: 最初の実装は、`workload-mtls.yaml`の全部を毎回強制的に適用していた。CAの定義が違うPlatformでは、CAが新しい鍵で発行し直され、接続済みのクラスタが切れる。追加するクラスタのクライアント証明書だけを適用し、他は無い場合に作るように直した。適用前の確認`guard.platform-certificates`も足した。使い捨てクラスタで確認した内容は、設計書6.3に書いた。

工程6を確認した内容（2026-11-29）: 単体テスト、`helm template`と`helmfile template`、使い捨てのKindクラスタでのSecretの配布・注釈・rolloutの待ちと匿名のJWKSの判定である（設計書6.3）。`wl2`は、JWKSをプロキシ経由で登録しているので、そのままでは`join`の再実行を拒否する（`guard.values`）。使い捨てクラスタは削除した。稼働中の開発用クラスタは変更していない。

- [x] Kindの開発スタックで`join`を通すための準備（2026-11-30。開発用のスクリプトは変えず、手順を設計書6.3に書いた。`guard.platform-certificates`は実際に拒否した。稼働中のリリースの上書きは利用者が許可した）

## Phase 7: `activate`と自動の切り替え（設計書4章、5章）

- [x] `activate`: 状態の変更だけで完了し、再起動や設定の再適用が要らないことを確認する（`minerva-operator clusters activate`。単体テストは、状態の変更だけを送ることを確かめる。Kindでは、同じ状態の変更（自動の切り替え）の前後で、Podの再起動もHelmの再適用も無いまま、切り替え先にデプロイできた。コマンド自体は、`DRAINING`の`wl2`を戻すのに使った）
- [x] テスト: 配置の線までの残りがしきい値を下回ると、検査に合格した最も古い`STANDBY`だけが`ACTIVE`になる / 合格していないものは選ばれない / 同時に実行しても余分に切り替わらない
- [x] テスト: 予備が無いときと指標が取れないときは、状態を変えずに通知する（切り替えない・DBを読めなければ何もしないことはGoのテスト、通知はアラートで、promtoolのテスト。指標が無いときは既存の`ClusterCapacityMetricsMissing`）
- [x] 自動の切り替えの無効化の設定（chartの`capacity.autoActivate.enabled`。既定で無効。Kindで、無効の状態では、使える予備があって不足していても2分半の間切り替わらず、起動ログに無効と出ることを確認した。この状態を10分続けた通知は確かめていない）
- [x] 切り替えの監査ログと通知。予備が目標を下回ったときの通知（`ClusterAutoActivated`と`ClusterActivationNeeded`。目標を下回ったときは、Phase 4の`ClusterStandbyNeeded`）
- [x] アーキテクチャが混在する環境での扱いを決める（2026-11-30に利用者が選択: アーキテクチャを見ない共通の予備。ADR-0146の更新）
- [x] 通し確認: 切り替えた後の新規Projectで、Applicationのデプロイと削除ができる（Kind。**切り替え先は同梱の`default`で、別のクラスタではない。** 下記）
- [x] 切り替え先が`default`以外のクラスタ（`wl2`か`join`で入れたもの）で、切り替えた後の新規Projectにデプロイできることを確認する（Kindの`wl2`、2026-11-30。切り替えは`clusters activate`。下記）

自動の切り替えは**既定で無効**にした（2026-11-30に利用者が選択、ADR-0146の更新）。有効にするには`capacity.autoActivate.enabled=true`を指定する。以下の切り替えの確認は、有効にした状態で行った。しきい値の既定値（8,000単位、480 Function）と判定の間隔（1分）は暫定で、しきい値は無効の間も通知に使う。

- [x] 実際のクラスタで`verify`の全部の検査が合格した後に、自動の切り替えを既定で有効にするかを見直す（2026-12-13 記録: 前半は満たした（Vultr で `bare` の全部の検査が合格し、合格が記録された）。既定で有効にするかは利用者の判断待ち。[Vultr 版](./vultr-multicluster-test-env-implementation-todo.md)）（2026-12-13 利用者の決定: **既定は無効のままにする**。理由は、自動の経路を実クラスタで動かしていないこと（確認は Kind）、しきい値が暫定であること、`ACTIVE` にしたクラスタは `STANDBY` に戻せないこと。しきい値を実測し、実クラスタで自動の切り替えを一度通した時点で見直す）

Kindの既存のDBには、次のSQLを`project`のDBで実行してから、project-adminを入れ替えた（2026-11-30）。

```sql
ALTER TABLE clusters ADD COLUMN auto_activated_at TIMESTAMPTZ;
```

確認した内容（Kind、`default`と`wl2`、2026-11-30。`project-admin`と`prometheus`のリリースを、稼働中の値で更新した）:

- **予備が使えない間:** `wl2`を`STANDBY`（SQL）にして配置の線を0にし、`default`の配置の線を予約の値まで下げた。判定を2回以上経ても状態は変わらず、約12分後には`ClusterActivationNeeded`が単位とFunctionの両方で発火していた。Alertmanagerのログで、Discordへの送信の成功を確認した。
- **切り替え:** `wl2`の配置の線を戻すと、51秒後に`wl2`だけが`ACTIVE`になった。監査ログに、`project-service`による`project.cluster.state_change`（`automatic: true`）が残った。切り替えの前後で、admin系などのPodの再起動もHelmのrevisionの変化も無かった。`ClusterAutoActivated`が発火した。
- **切り替えた後のデプロイ:** `wl2`への切り替えの後は、ホストの負荷が上がってPostgresとHydraが不安定になり、デプロイを確かめられなかった。`wl2`を停止し、`wl2`を`DRAINING`、`default`を`STANDBY`（SQL）にすると、`default`が自動で`ACTIVE`になった。新しいProjectは`default`に配置され、既存のイメージのBuild、workerのApplicationのRelease、削除、Projectの削除の受け付けが通った。この間も、Podの再起動とHelmの再適用は無かった。
- `ClusterAutoActivated`は、発火と、Discordへの送信が最終的に失敗した件数（`notifications_failed_total`）が増えていないことまでで、Discordのチャンネルの表示は確かめていない。環境が不安定な間、個々の送信の試行（`notification_requests_failed_total`）は14回失敗して再試行された。
- ロールアウトの直後は、消えたPodの系列が最大5分残り、容量のアラート（`max`で集約する）の判定がその間遅れる。

確認の後、`default`の配置の線は40,000に、`wl2`は`ACTIVE`に戻し、`wl2`のノードは停止した。

`default`以外への切り替えの後のデプロイを確認した内容（Kind、2026-11-30）:

- `wl2`を`STANDBY`（SQL。`ACTIVE`から戻すAPIは無い）、`default`を`DRAINING`にし、`minerva-operator clusters activate wl2`で切り替えた。自動の切り替えは無効のままで、使っていない（自動の経路は、上の`default`で確認した）。
- 新しいProjectは`wl2`に配置された。既存のイメージのBuild、workerのApplicationのRelease（`Active`まで）、Applicationの削除（`wl2`のPodが消えた）、Projectの削除の受け付けが通った。Podは`wl2`で動き、`default`にはそのEnvironmentのNamespaceが無かった。
- 切り替えの直前と削除の後で、両クラスタとも、`env-*`以外のPodの名前の一覧とHelmのrevisionは同じで、コンテナの再起動も無かった。
- `wl2`のコンポーネントは、このブランチで全部を入れ直したものではない。ワークロードクラスタ用のchartを`join`で入れた構成の確認ではない。
- 確認の後、`default`は`ACTIVE`に戻し、`wl2`のノードは停止した。

## Phase 8: `create`（ADR-0147の3）

- [ ] 本番向けに提供する前に決める: コントロールプレーンの冗長化、etcdのバックアップ、ストレージ、バージョン更新、ノードの交換と撤去、どこまで支援するか（別のADR）
- [x] 公式構成のOSとバージョンを固定する（バージョンは固定した。`pkg/k3snode`のk3s `v1.37.0+k3s1`、Cilium `1.20.2`、gVisor `20260921.0`で、devクラスタとOCIとの一致をテストが見る。2026-12-02に利用者が決定: **OSはUbuntu 24.04 LTSのみ。** コードの検査は今まで通りDebian系（apt）を要求するだけで、OSの固定は強制しない運用の条件。設計書6.3。**未確認:** 実際のUbuntu 24.04での`create`（検証はDebian trixieのコンテナだけ）。下の確認項目に含める）
- [x] `create`の前の設定ファイルの扱いを決める（2026-12-02に利用者が選択: **`create`が書き出す。** `kubeconfigFile`は書き出す先で、無くてよい。`clusterconfig.LoadForCreate`が、`create`の読む項目だけを検査する。設計書6.3）。元の課題: `k3s`でも`kubeconfigFile`が必須で、`Load`は、あって他のユーザーが読めないファイルを要る（2026-11-30）。`create`がまだ作っていないクラスタの設定ファイルは、読み込めない。`preflight`のクラスタの検査も、クラスタがある前提である
- [x] `deploy/infra/vultr/cloud-init.yaml.tftpl`から、環境に依存しない構築手順を分ける（2026-12-02。`pkg/k3snode/files`に、k3sのconfig、containerdの設定、RuntimeClass、Cilium、OIDC発見のRBAC、gVisorとk3sの導入スクリプトを置いた。`main.tf`が`file()`で読み、`create`は`go:embed`で使う。OCI側にはホストのファイアウォール、公開IPの待ち、Caddyだけが残る。変更の前後で描画したcloud-initを解析して比べ、`config.yaml`のコメント以外は同じ。`tofu test`は19件通った。OCIの実機では確かめていない）
- [x] `create`: SSHでk3s、Cilium、gVisorを入れる。再実行できる（2026-12-02。`clusters create -f`。`server`1台だけで、agentと複数の`server`は拒否する。単体テストと、特権のDebianコンテナ（amd64）の実際のk3sで、通しと再実行、gVisorのPodを確認した。実機、Ubuntu、arm64、導入の途中の失敗の後の実機での再実行は未確認。設計書6.3の「`create`」）
- [ ] amd64とarm64の確認
- [ ] 素のLinuxマシンから`create`→`join`→`verify`→`activate`の通し確認（2026-12-12: Vultr で通ったが、`join` に手直しが要った。修正後の通しは未確認。[Vultr 版](./vultr-multicluster-test-env-implementation-todo.md)）（2026-12-13 記録: 2026-12-12 の Vultr の 2 回目の窓で、手直し無しの `join` → `verify` → `remove` が通った。`activate` はこの回は実行していない。[Vultr 版](./vultr-multicluster-test-env-implementation-todo.md)）

## Phase 9: ノードの自動増減（設計書7章）

- [x] 対象の基盤を決め、Cluster AutoscalerやCluster APIのプロバイダが使えるか調べる（2026-12-02に公式文書で調べ、設計書7章に書いた。2026-12-02に利用者が決定: **OCI以外の基盤でも構築できるようにする。** そのため基盤を問わない経路（Cluster Autoscalerの`clusterapi`プロバイダ＋Cluster API）を採り、OCIはその最初の検証基盤にする。OCI専用のプロバイダには依存しない）
- [x] Cluster APIとk3sの組み合わせを文書で調べた（2026-12-02。設計書7章。動かしていない。`k3s-io/cluster-api-k3s`はあるが、OCI等との組み合わせの例が無く、`create`が作るCluster API外の`server`にワーカーだけを足せるかが未確認）
- [ ] 上の経路で、k3sのノードを実際に自動で増減できることを確認する（Cluster APIのk3sのプロバイダ（ブートストラップとコントロールプレーン）と、基盤のインフラプロバイダの組み合わせ。調査では確認例が見つからなかった。確認する前に、増えるノードの初期化にUbuntu 24.04、gVisor、Ciliumを含める）
- [x] 自動で増えるノードにgVisorが入ることと、アーキテクチャが一致することを確認する（2026-12-12: Vultr の amd64 で確認。[Vultr 版](./vultr-multicluster-test-env-implementation-todo.md)）
- [x] 縮小の扱いを決める: PodDisruptionBudget、単一レプリカの部品、テナントのDatabaseが載るノード（2026-12-02に利用者が決定。設計書7章。最初は拡張のみ、単一レプリカの部品は退避を許可、DatabaseのインスタンスにはOrchestratorが`safe-to-evict: "false"`を付けて自動の縮小の対象外にした）
- [ ] 縮小を有効にする前に、実際のクラスタでPDBを持つ部品の退避と、Databaseの載るノードが縮小されないことを確認する（2026-12-02にKind（`minerva-dev`）で一部確認: orchestratorを再配備すると、既存5件のテナントDatabaseの`Cluster`の`inheritedMetadata.annotations`と、稼働中のPod（再作成なし）に`cluster-autoscaler.kubernetes.io/safe-to-evict: "false"`が付いた。プラットフォームのpostgresには付かない（対象外）。**未確認:** Cluster Autoscaler自体は動かしていないので、このアノテーションでノードが縮小されないことは見ていない。2026-12-03に、使い捨てのKindにkwokプロバイダ付きのCluster Autoscaler v1.36.2を入れ、`safe-to-evict: "false"`のPodがあるノードは縮小されず、付けないPodのノードは縮小されることを確認した（fakeのノード。設計書7章）。実際のDatabaseのPodとPDBの退避は未確認のまま。`kubectl drain --dry-run=server`は、`ALLOWED DISRUPTIONS`が0のPDB（テナントのDatabase、postgres、knative-serving）があるworkerに対して120秒で終わらなかった。2026-12-03に、使い捨てのKind（control-plane1台とworker2台）で一般のPodを使って原因を確かめた: `ALLOWED DISRUPTIONS`が0のPDB（`minAvailable: 1`、レプリカ1）を持つPodがあるworkerのdrainは、`Cannot evict pod as it would violate the pod's disruption budget`を5秒ごとに再試行し、`--timeout`まで終わらなかった（Podは動いたまま）。PDBを消すと同じdrainが完了した。レプリカ2のPDB（`ALLOWED`が1）は退避され、もう1つのノードが無い間はPendingになった。したがって、先のdry-runが終わらなかった原因は、PDBの拒否の再試行と見てよい。PDBを持つ単一レプリカの部品（postgres、knative-servingなど）が載るノードは、drainでも、PDBを守るCluster Autoscalerの縮小でも空にならない。縮小を有効にする時は、これらのノードも縮小されないものとして扱う。実際の部品の退避の成否は、複数ノードのクラスタで確認する）
- [x] ノードプールが最大に達したときのアラートを作り、出ることを確認する（2026-12-03。`ClusterNodePoolAtMaximum`と`ClusterAutoscalerMetricsMissing`を`rules/cluster-autoscaler-alerts.yml`に追加し、`prometheus`chartの`clusterAutoscaler.enabled`（既定は無効）で読み込む。promtoolのテスト5件と、Kindのkwokプロバイダ付きCluster Autoscaler v1.36.2の実際の指標での発火を確認した。実際のノード（`clusterapi`プロバイダ）での確認は、上の項目に含める。設計書5.3、7章）
- [x] 台数が固定の環境の手順（ノードの追加と`DRAINING`）をRUNBOOKに書く（2026-11-30。RUNBOOKの「Adding a node to a workload cluster」。`DRAINING`の条件と戻し方は、Phase 4で書いた節を使う）
- [x] ノードの追加の手順のうち、手順1と4を、Kindの`wl2`にノードを実際に足して確認する（2026-12-01。下記。利用者の選択でここで区切った）
- [ ] （2026-12-04に着手を見送った。Kindの`join`の設定ファイルと値ディレクトリは、2026-11-30のものが残っておらず、作り直しと`helmfile sync`の再実行は、メモリが7GBほどの今のWSL2には重い。公開アドレスなしの`join`の再実行は、2026-11-30に接続済みの状態で合格済み。残るのは手順2の「公開アドレスを足した再実行」で、工程9の制限の変更を伴うため、実クラスタの項目として残す）ノードの追加の残りを確認する: 手順2（公開アドレスを足した`join`の再実行。単体テストだけである）、手順3（DNSとLB）、手順5（ノードを足した後の`verify`）、公開アドレスなしの`join`の再実行、実機のノード

ノードの追加で確認した内容（2026-11-30）:

- 単体テスト（`join/addresses_test.go`）: 接続済みのクラスタにアドレスを足して`join`を再実行すると、そのクラスタの生成の値と、接続済みの他のクラスタの稼働中の制限に、アドレスが入る。アドレスを減らすだけの再実行は、他のクラスタの制限が外れるので拒否する。コードは変えていないので、最初の実行から通った。
- Kind（`minerva-dev`）: cordonしたworkerで、`nodeName`を指定したgVisorのPodが動き、`dmesg`に`Starting gVisor...`が出た。Podは削除し、`uncordon`した。ノードは足していない。
- `verify`は、追加したノードのgVisorを確かめない（`composition.nodes`はアーキテクチャとReadyだけで、検査のPodはノードを指定しない）。手順に、ノードを指定した確認を入れた。
- `join`は、接続し直すクラスタ自身の稼働中の制限も比べて、制限が外れる指定を拒否する（2026-11-30に修正。それまでは、比べる相手が無い構成では、ファイルから消えたアドレスの制限が、拒否されずに外れた。単体テストだけで確認。設計書6.3）。

ノードを足して確認した内容（Kindの`wl2`、2026-12-01）:

- 準備: kindにはノードを足す機能が無いので、既存のworkerの`docker inspect`の設定で3つ目のコンテナを作り、`kubeadm join`で参加させて、すぐにcordonした。この時点では、`runsc`も、レジストリの設定も入れていない。
- 手順4の`gvisor-check`は、`FailedCreatePodSandBox`の`no runtime for "runsc" is configured`で起動しなかった。`up.sh`と同じ方法で`runsc`を入れると、`Starting gVisor...`が出た。
- DaemonSet: `cilium`と`cilium-envoy`は起動した。`log-collector`は、公開イメージの取得がEOFで一度失敗し、再試行で起動した。`iam-nodeagent`は`ImagePullBackOff`になった。開発スタックは、このイメージを`kind load`で既存のノードに配るためで、`kind load --nodes`で起動した。
- Platformのレジストリからの取得（存在しないリポジトリを、`default`のServiceAccountで指定した。成功する取得は確かめていない）:

| 新しいノードの設定 | 失敗の内容 |
|---|---|
| 追加なし | `http: server gave HTTP response to HTTPS client`（開発用のレジストリはHTTP） |
| `config_path`と`hosts.toml`（開発用） | `failed to fetch anonymous token`、401（kubeletが資格情報を持たない） |
| 上と、kubeletの認証プラグイン | `failed to fetch oauth token`、401。古いworkerと同じ。registry-adminのログに、`project-agent-token`の資格情報の拒否が残った |

- 手順1と4の記述どおりで、手順の誤りは見つからなかった。`gvisor-check`の合格だけでは、イメージを取得できないノードを見つけられない。
- ホスト（15GB）は、`default`の2ノードと`wl2`の3ノードで過負荷になった（ロードアベレージ276、IOのfull pressureが64%）。`preflight`は、両クラスタのapiserverへの接続がタイムアウトして、結果を得られなかった。`wl2`を停止した。Operator CLIのrefresh tokenは失効していた。
- 確認の後、追加したノードを削除し（コンテナ、Node、CiliumNode）、`wl2`は停止した。Platformのリリースのrevisionは、作業の前と同じである。

## Phase 10: 再起動なしの追加（後の改善、ADR-0147の4）

- [x] クラスタ一覧を書き換えられる権限の影響を確認する（接続先を差し替えると、admin系のトークンがその宛先に送られる）（2026-12-01。コードを読んだ確認で、再現していない。設計書6.9。admin系が接続先を`ListClusters`から取ると、project-adminとProjectのDBを書ける主体が、トークンの宛先を決められる。今の構成でも、同じ主体はiam-adminが読むJWKSのURLを差し替えられる）
- [x] 設計の案を比較して書く（2026-12-01。設計書6.9。projected tokenはPodの定義にあるので、接続の読み直しだけではrolloutが無くならない）
- [x] 決める: 実装するかと時期（2026-12-01に利用者が選択: **後回し。** 何も変えない。接続情報の渡し方、トークン、project-adminの反映は、実装を始める時に決める。それまで下の3項目は着手しない。案はADR-0147の4の文面と違うので、設計書6.9の推奨を採る場合はADRの更新が要る） → 2026-12-04に利用者が実装を指示し、接続はA（Secretをディレクトリで読み直す）、トークンは2（IDを先にchart値へ並べる）、project-adminはア（ConfigMapのファイルを変更時だけ同期）を選んだ。設計書6.9の末尾「実装した範囲と残り」）
- [x] admin系がクラスタの一覧を実行中に読み直す。起動時の`ClusterIDs()`を固定して持つ処理を直す（2026-12-04。`ListClusters`からでなく、`kube-clusters` Secretのディレクトリを読む形に変えた（接続A）。クォータの報告、孤児の報告、イメージの利用、Environment/Projectの削除、Database/Functionの横断一覧、config GCは`func() []string`を呼ぶたびに読む。単体テストのみで、実機は未確認）
- [x] 接続の資格情報とCAを実行中に読み直す。接続先を変えたときに、作成済みのclientを捨てる（2026-12-04。`Registry.Refresh`と30秒の`Watch`。kubeconfigの内容が変わったクラスタだけclientとREST設定を捨て、`workloadobs-admin`のHTTP clientは指紋で作り直す。空・読めないディレクトリは直前の一覧を保つ。到達の指標は外れたクラスタの系列を消す。9サービスのmainに`Watch`を配線し、足し忘れはテストで検出する。chartは`PLATFORM_KUBE_CLUSTERS_DIR`とSecretのディレクトリのマウントに変え、`kubeClusters.files`は`tokenClusterIDs`に置き換えた。単体テストとchartのテストのみ）
- [x] iam-adminのCAと、project-adminの登録を実行中に反映する（2026-12-04。iam-adminは`platformtls.ReloadingClient`でCAを入れ替え、解釈できないファイルは拒否して使っているCAを保つ。project-adminは`clusters`をConfigMapのファイルにして`ClusterListFile`が変更時だけ同期する。`RemoveCluster`、`SetClusterState`、自動の切り替えの「設定済みの一覧」も呼ぶたびに読む。単体テストとchartのテストのみ）
- [x] （2026-12-04、上の3項目の残り）`join`と`clusters remove`が付ける接続の要約値の注釈（admin系のrolloutの原因）を無くし、読み込みの完了を指標で待つ（到達の指標に`fingerprint`ラベルを足し、全レプリカが渡したkubeconfigだけを読み込んだことをPrometheusで待つ。外したクラスタが残っていないことも見る。残るクラスタが無い時は待たない。`iam-admin`のCAは指標が無く待たない。単体テストのみ。実機は未確認。設計書6.9）
- [x] （2026-12-04）予備のクラスタIDを`tokenClusterIDs`に先に並べる入力をCLIに足す（`join`と`clusters remove`の`--reserve-cluster-ids`。結合済みのIDと予備のIDを、`default`を先頭にID順で並べるので、予備のIDが結合済みに変わっても並びは変わらない。毎回同じIDを渡す必要がある。単体テストのみ。実機は未確認）（2026-12-10: Podテンプレートが変わらないことを、`helm template`の描画を比べる単体テストで追加確認）
- [x] （2026-12-04。Kindで届く時間、複数レプリカ、1↔2クラスタの切り替えは確認した。OCIと、Projectを作った後の「クラスタを指定しない」経路が残る）実機（Kind、OCI）で、Secret・ConfigMapの更新が実行中のPodに届くまでの時間、レプリカごとに切り替わる時刻が違うこと、1クラスタから2クラスタになった時の「クラスタを指定しない呼び出し」の失敗を確かめる（2026-12-09: OCI のアカウント停止により [Vultr 版](./vultr-multicluster-test-env-implementation-todo.md)で確認する）（2026-12-13 記録: 2026-12-12 の Vultr の 2 回目の窓で、届く時間と「クラスタを指定しない」経路を確認。[Vultr 版](./vultr-multicluster-test-env-implementation-todo.md)）
  - 2026-12-04にKind（`minerva-dev`と`minerva-dev-wl2`を作り直し、Phase 10のコードで起動）で、Secretの届く時間だけ確認した。`workloadobs`の`kube-clusters`に予備のキー`probe.kubeconfig`（wl2の複製）を足し、外して、ノード上のボリュームとPrometheusの`minerva_kube_cluster_reachable{job="workloadobs-admin"}`で測った。
    - 足してから、kubeletがファイルを書くまで71秒。指標に`probe`が出るまで122秒（`Watch`の30秒とPrometheusの15秒の収集を含む）。サービスのログにも`cluster: probe`が出て、実行中に読み直した。
    - kubeconfigの中身を変えてから、指標の`fingerprint`が変わるまで90秒。
    - キーを外してから、kubeletがファイルを消すまで3秒（kubeletの同期の位相で変わる）。指標の系列が消えるまで60秒。
    - したがって、`join`と`remove`の待ち（`AwaitConnections`）は、2分前後かかる想定でよい。待ちの上限は、既定の10分（`join.defaultWaitTimeout`）で足りる。
  - 2026-12-04（続き）にKindで、複数レプリカと、1クラスタ↔2クラスタの切り替えを確認した。
    - **レプリカごとに切り替わる時刻が違う。** `workloadobs-admin`を2レプリカ（同じノード）にして`probe.kubeconfig`を足し、外して、Podごとに測った。足す: Aはkubeletのファイルが2秒、指標が47秒。Bはファイルが78秒、指標が138秒。外す: Aはファイルが78秒、指標が119秒。Bはファイルが5秒、指標が59秒。同じノードでも、Podごとにkubeletの同期の位相が違い、**足す側と外す側で、どちらが先かも変わる。** Podの間の差は最大で約90秒だった。指標の遅れは、ファイルから約45〜60秒（`Watch`の30秒＋収集の15秒）。したがって、`AwaitConnections`が全レプリカのfingerprintを待つ設計は必要で、待ちは2〜3分を見込む。
    - **1クラスタ↔2クラスタの切り替えで、実行中に失敗した呼び出しは無かった。** 9サービスの`kube-clusters`から`wl2.kubeconfig`を外して`default`だけにし（4分）、戻して2クラスタにした（4分）。その間、`databases list`、`functions list`、`orphaned-resources list`（クラスタごとに`ForEachCluster`で呼ぶ経路）を3秒ごとに呼び続け、全部成功した。9サービスのログに、クラスタの指定に関するエラーは無い。**再現できなかったもの:** `Routed`（`pkg/kubeclient/routed.go`の`pick`）は、contextにクラスタが無く、登録が1つでない場合に`ErrNoClusterInContext`を返す。この「クラスタを指定しない」経路を通る呼び出しは、今回の経路（Platformに配置済みのProject・Environmentが無い）では踏まなかった。Projectを作ってから確認するか、コードで経路を洗い出す必要がある。
    - 副産物: 2クラスタに戻した直後に、`database-admin`と`function-admin`のログに、controller-runtimeの`log.SetLogger(...) was never called`の通知（スタックトレース付き）が出る。クライアントを実行中に初めて作った時に1回出るだけで、失敗ではない。`log.SetLogger`を呼べば消える（2026-12-04に対応。`pkg/kubeclient`が、クライアントを作る前に1回、controller-runtimeのログをslogの既定に向ける。単体テストのみ）。
  - 「クラスタを指定しない」経路をコードで洗い出した（2026-12-04）。`Routed`を使うのは`application-admin`、`function-admin`、`database-admin`、`release-admin`、`build-admin`、`config-admin`、`application-webhook`。リクエストは`ClusterInterceptor`が`project_id`と`environment_id`の両方を持つ時だけクラスタを付ける。この2つの片方を欠くRPCを`proto/paas`で調べると、次のとおりで、`ErrNoClusterInContext`に届くものは無かった。(1) `FindWorkloadsUsingImage`、`ListDatabasesAcrossProjects`、`ListFunctionsAcrossProjects`: 呼び出しの中でクラスタごとに`WithCluster`を付けている。(2) GitHub App系のRPC（`project_id`だけ）: `GitHubAppService`はRoutedでなくPlatformクラスタのclientを使う。(3) `GetEnvironmentPlacement`と`DeleteEnvironment`: Project Serviceのもので、Routedを使わない。Webhook、Project削除、Environment削除、config GC、クォータ報告、孤児の報告も`WithCluster`を付ける。したがって、2クラスタ以上の構成でこのエラーが出るのは、コードの変更で`WithCluster`の無い経路を足した時だけである。この洗い出しは実機の呼び出しでなくコードの読みである。
  - 未確認: OCI。
  - 確認の途中で、全イメージの`FORCE_BUILD`付き`stack.sh up`が、etcdの肥大（約488MB）とロードアベレージ130超で何度も失敗した。Kindを作り直して解消した。大きく入れ替えるときは、変更したサービスだけ`redeploy.sh`を使う。
- [x] project-adminとProjectのDBを書ける主体が、iam-adminの信頼するJWKSのURLを差し替えられることの扱いを決める（2026-12-03に利用者が選択: **信頼境界として明文化し、`https`でない`jwks_url`を拒否する。** ADR-0147の更新と設計書6.9に記載。`IssuerRegistry`が`https`以外のクラスタを無視し（TDD）、開発用だけ`IAM_ADMIN_CLUSTER_JWKS_ALLOW_HTTP`／`clusterJWKS.allowHTTP`で許す。差し替え自体は防がない。再現は未実施。Kindの`minerva-dev`で確認した（2026-12-03）: `clusterJWKS.allowHTTP=true`のhelm upgradeはマニフェストの差分がenv 1つだけで、新しいイメージの入れ替えの後も、`default`のJWKS（k8s-oidc-proxyのHTTP）は拒否されず、「ignoring a cluster」の警告は出ない。拒否の側は単体テストのみ。`wl2`は停止中で、trust syncのエラーは前から出ている）

## Phase 11: OCIでの実機検証（Phase 8と9の実機項目）

OCIの構成（Tofu、`wire/`、手順）は[deploy/infra/vultr/README.md](../../deploy/infra/vultr/README.md)と[multicluster-cloud-test-env-implementation-todo.md](./multicluster-cloud-test-env-implementation-todo.md)にある（Platform=E4、w1=E4、w2=A1のamd64とarm64の混在、ホームリージョン東京）。本Phaseはその環境を、本書のPhase 8と9の実機項目に使う計画である。**クラウドを立てる前に、必ず利用者の了承を取る**（課金が出る。過去の窓は毎回、了承を取ってから始めた）。

着手前に決める:

- [x] 費用の上限と窓の長さを決める（2026-12-03に決定: **窓Aは最大4時間**。打ち切りたら記録して`destroy`）（過去の窓は約16分〜約3.5時間で、使い終わったら`destroy`した。Trial期限は2026-12-23、予算アラートは設定済み）
- [x] 窓を分けるか決める（2026-12-03に決定: **今回の窓Aは項目1〜3だけ**、素のUbuntu VM2台（E4=amd64、A1=arm64）。項目4と5はPlatformの全スタック（Helm、bootstrap、ログインIdP、ghcrのトークン、マルチアーキのイメージ）が要るので、別の窓に回す。窓Bは手元の未確認3点が閉じてから）。案: 窓A（Phase 8の`create`の通し、短い）と窓B（Phase 9の自動増減、Cluster APIの準備が要るので長い）に分ける。窓Aだけなら、既存のTofuに「素のUbuntu 24.04」のVMを足すだけで済むかを確かめる
- [x] 検証用に、`create`が入れる素のマシン（Ubuntu 24.04のamd64とarm64）を、既存のTofuに足すか別に用意するかを決める。既存のcloud-initはk3sを自分で入れるので、`create`の検証には、k3sを入れていないVMが要る（2026-12-03に決定・実装: **既存のTofuに足した。** `clusters`の要素に`bare = true`を指定すると、cloud-initの無い素のUbuntu 24.04になる。workloadと同じネットワークの規則、DNS名、アドレスを持ち、`workload_cluster_ids`には入らないので`wire.sh`は触らない。Platformは`bare`にできない。`tofu test`は21件通った（追加2件）。OCIでは未適用。例は`terraform.tfvars.example`、説明はOCIのREADME）
- [ ] （2026-12-03: 手元に資格情報は無い。`~/.config/minerva/cloudflare.token`も`CLOUDFLARE_API_TOKEN`も未設定。項目1〜3に要るのはCloudflareのトークン（Zone > DNS > Edit）だけで、利用者が作り直して置く。置かれるまで`make cloud-test-up`は実行しない）窓の前に残っている資格情報（GitHub App、ghcrのトークン、Cloudflareのトークン）の扱いを確認する（利用者の確認待ちのまま。[OCI不具合修正の記録](./multicluster-cloud-test-env-implementation-todo.md)を参照）（2026-12-09: OCI のアカウント停止により [Vultr 版](./vultr-multicluster-test-env-implementation-todo.md)で確認する）

窓の前に手元で済ませる（課金なし）:

- [x] Phase 9の経路（Cluster API＋k3sのプロバイダ）が、手元のコンテナ（Kindか、Docker基盤のCluster API）で、ノードを足して初期化するところまで動くかを確かめる。ここで動かないなら、OCIに持ち込まない（2026-12-04。使い捨てのKind（`capi-mgmt`、CAPI v1.14.4、CAPD、`cluster-api-k3s` v0.5.1）。外部の`server`は、`pkg/k3snode/files`の設定とinstall.shで作ったUbuntu 24.04のsystemdコンテナ（k3s `v1.37.0+k3s1`、Cilium 1.20.2、gVisor 20260921.0）。ワーカーはCAPDの`kindest/node:v1.31.4`（Debian bookworm）で、`preK3sCommands`でgVisor（runsc、shim）を入れ、`files`でcontainerdのテンプレートを置き、`provider-id`を書いた。結果: Machineは`Running`で`nodeRef`が付き、Nodeは`Ready`。`runtimeClassName: gvisor`のPodが追加ノードで`Completed`（`4.19.0-gvisor`、`Starting gVisor...`）。アーキテクチャはamd64で一致。**見つかった不具合:** `pkg/k3snode/files/cilium.yaml`の`k8sServiceHost: 127.0.0.1`は、agentのノードでapiserverに届かない（Ciliumの`config`initコンテナが`Establishing connection to apiserver ipAddr=https://127.0.0.1:6443`を繰り返し、Nodeが`NotReady`のまま）。DaemonSetの`KUBERNETES_SERVICE_HOST`を`server`のアドレスにすると、Ciliumが両ノードで動き`Ready`になった。**修正済み**（同日。`cilium.yaml`から`k8sServiceHost`と`k8sServicePort`を外し、`install.sh`がノード自身のプライマリIPv4（`ip -4 route get`）で`HelmChartConfig`（`03-cilium-apiserver.yaml`）を書く。`create`が書いたファイルとノード上のファイルを比べる検査（`guardSettings`）に触れないよう、`Files`の外に置いた。テスト2件を先に書いて確認。Ubuntu 24.04のコンテナで`install.sh`を流し、初回起動からDaemonSetの宛先がノードのIPになり、Ciliumとoperatorが動くことを確認した。agentでの動作は、修正前の同じ値を手で設定して確認済み。修正後のagentの通しと、OCIの実機は未確認）。**限界:** ワーカーのOSはDebian bookworm。Ubuntu 24.04のイメージをCAPDの`customImage`にすると`WaitingForCGroups`で止まった（原因は未調査）。arm64、実機、Cluster AutoscalerでのgVisor入りノードの増加は未確認。MachineのREADYは`Unknown`のまま（`Running`）。確認後に全て削除した。L435（OCIでの確認）は閉じない）
- [x] `create`が作る、Cluster API外の`server`にワーカーだけを足せるかを、手元で確かめる（Phase 9の未確認の項目）（**足せる。** 2026-12-03〜04に確認。詳細は設計書7章。2026-12-04の最後の確認: `pkg/k3snode`の設定と`install.sh`（Cilium修正後）で作ったUbuntu 24.04のコンテナ1台に、使い捨てのKind（CAPI v1.14.4、CAPD、`cluster-api-k3s` v0.5.1）のCluster APIで、ワーカーを足した。**手順（`controlPlaneRef`の無いCluster）:** ①Secret `<名前>-token`（`value`に`node-token`）と`<名前>-kubeconfig`（どちらも`type: cluster.x-k8s.io/secret`、ラベル`cluster.x-k8s.io/cluster-name`）、`Cluster`（`controlPlaneEndpoint`付き）、`DockerCluster`、`KThreesConfigTemplate`を作る。②`status.initialization.controlPlaneInitialized`を`true`に書く。③**その後で**`MachineDeployment`を作る。**確認したこと:** ②の値は、CAPIのcontrollerを再起動しても保持された。②を③より先にすると、`KThreesConfig`を手動で再reconcileさせなくても、ワーカーは`Running`、`nodeRef`付き、`Ready`になった（前回の「再reconcileが要る」は、②を後にしたときだけの現象）。replicasを1→2にしても、2台目も手動の操作なしで`Ready`になった。agentのCiliumは、修正後の`install.sh`の宛先で手作業なしに起動した。`gvisor`のPodが追加ノードで動いた（`4.19.0-gvisor`）。**限界:** ワーカーのOSはDebian bookworm（CAPDの`kindest/node`）。arm64と実機は未確認。値を書くのは手作業で、自動化はしていない（`create`の後の手順として、設計書7章に置く案）。縮小時のNode削除はL420。）
- [ ] （2026-12-04の確認、上の2項目の続き。設計書7章「`clusterapi`プロバイダでの増減の確認」）Cluster Autoscaler（v1.31.1、`clusterapi`）で、Cluster API外の`server`に付けたワーカーの**拡張は動いた**（replicas 0→1、`Ready`、Podが載る）。**縮小は、Machineとコンテナは消えるが、Nodeは`NotReady`のまま残る**。原因は`cause="no control plane members"`（`control-plane`ラベルのMachineが無いクラスタでは、Cluster APIがNodeを消さない）。対応は2026-12-04に利用者が決定: **OCIはCCMに消させる**（掃除の仕組みと代役のMachineは採らない。CCMが無い基盤では縮小を有効にしない。設計書7章）。CCMとの組み合わせはOCIでしか確認できないので、窓Bの前提の3点のうち、Cluster Autoscaler自体と縮小時のNode削除は**確認した**（残りはCCM）。（2026-12-09: OCI のアカウント停止により [Vultr 版](./vultr-multicluster-test-env-implementation-todo.md)で確認する）（2026-12-10: Vultr 用に準備した。CCM は `cloud-node-lifecycle-controller` だけを有効にすれば、消えた `vultr://` の Node を消し、`k3s://` の Node は残ることを、k3s と偽の Vultr API で確認した。[autoscaling](../../deploy/infra/vultr/autoscaling/README.md)）
- [x] Ubuntu 24.04のコンテナで`create`を動かす（2026-12-03。systemdとsshdを入れた特権のUbuntu 24.04.5コンテナ1台（amd64、`/var/lib/rancher`・`/var/lib/kubelet`・`/var/lib/containerd`はボリューム、起動後に`mount --make-rshared /`）。`create`の6検査が全部合格し、再実行は`install`が`k3s runs already`でkubeconfigも変わらなかった。`runtimeClassName: gvisor`のPodが`Completed`で、`dmesg`に`Starting gVisor...`、`uname -r`は`4.19.0-gvisor`。**未確認:** 実機のUbuntu、arm64、導入の途中の失敗の後の再実行。コンテナはDocker Desktopのためsshはポート指定のラッパー経由）
- [x] 窓で確かめる項目の合格の基準と、順序を書き出す（2026-12-03。下の「窓の合格の基準と順序」。窓の中で調べ始めない）

窓A（Phase 8）:

- [ ] OCIのamd64（E4）の素のUbuntu 24.04で、`create`→`join`→`verify`→`activate`の通し（Phase 8の最後の項目）（2026-12-09: OCI のアカウント停止により [Vultr 版](./vultr-multicluster-test-env-implementation-todo.md)で確認する）（2026-12-12: Vultr で、手直しを入れて通過。[Vultr 版](./vultr-multicluster-test-env-implementation-todo.md)）（2026-12-13 記録: 2026-12-12 の Vultr の 2 回目の窓で、手直し無しの `join` → `verify` → `remove` が通った。`activate` はこの回は実行していない。[Vultr 版](./vultr-multicluster-test-env-implementation-todo.md)）
- [ ] OCIのarm64（A1）で同じ通し（Phase 8の「amd64とarm64の確認」）（2026-12-09: Vultr に arm64 が無いので、arm64 を使える事業者が見つかるまで未検証）
- [x] `create`の途中で失敗させ（導入の途中で止める）、再実行で復旧することを確かめる（2026-12-12: Vultr で合格）
- [x] `create`したクラスタで、gVisorのPodが動き、`verify`が全分類で合格し、`ACTIVE`にして`CreateProject`が配置されることを確かめる（2026-12-12: Vultr で合格。`join` には手直しが要った。[Vultr 版](./vultr-multicluster-test-env-implementation-todo.md)）
- [ ] OCIの`step_trust`と`step_secrets`（Phase 0の「OCI（k3s）では実行していない」）と、`bootstrap.sh`全体の再実行を、同じ窓で確かめる（2026-12-09: OCI のアカウント停止により [Vultr 版](./vultr-multicluster-test-env-implementation-todo.md)で確認する）

窓B（Phase 9）:

- [x] Cluster Autoscaler（`clusterapi`プロバイダ）で、k3sのノードが実際に増えることと、減ることを確かめる（2026-12-12: Vultr の amd64 で増減を確認。[Vultr 版](./vultr-multicluster-test-env-implementation-todo.md)）
- [x] 増えたノードにgVisorとCiliumが入り、アーキテクチャが一致することを確かめる（Phase 9の2項目）（2026-12-12: Vultr で確認。[Vultr 版](./vultr-multicluster-test-env-implementation-todo.md)）
- [ ] 縮小を有効にして、PDBを持つ部品が退避されることと、Databaseの載るノードが縮小されないことを確かめる
- [ ] ノードプールを最大にして、`ClusterNodePoolAtMaximum`がDiscordに届くことを、実際のノードで確かめる
- [ ] 増減の最中に、`verify`と`CreateProject`の配置が壊れないことを確かめる

窓の合格の基準と順序（2026-12-03。窓の中では調べ始めない。基準を外れたら、その場の原因調査はせず、ログと状態を記録して次の項目か`destroy`へ進む）:

共通の打ち切り: 費用の上限か窓の長さに達した時、または前の項目の失敗で後の項目が成り立たない時は、記録して`destroy`に進む。

窓A（素のUbuntu 24.04のVMを2台。順序は1→5。1と2の合格が、3〜5の前提）:

1. amd64（E4）で`create`: 6検査が全部合格する。`kubeconfigFile`が書き出される。`runtimeClassName: gvisor`のPodが`Completed`で、`dmesg`に`Starting gVisor...`が出る。`uname -m`が`x86_64`
2. arm64（A1）で同じ`create`: 同じ合格の基準。`uname -m`が`aarch64`で、k3s、Cilium、gVisor（runsc）がarm64のバイナリで動く（`verify`の`composition.nodes`のアーキテクチャの検査を含む）
3. `create`の途中失敗と再実行: 導入の途中（k3s導入の後、Ciliumの前）でスクリプトを止め、同じ`create -f`を再実行する。2回目が成功し、1の基準を満たす。k3sの再導入や、kubeconfigの上書きで壊れない
4. `create`したクラスタで`join`→`verify`→`activate`: `join`が完了し、`verify`が全分類で`PASS`（`FAIL`も`SKIP`も無い。`--probe-image`を指定する）。合格が登録情報に記録される。`activate`で`ACTIVE`になり、`CreateProject`のワークロードが、そのクラスタへ配置される
5. `step_trust`、`step_secrets`、`bootstrap.sh`全体の再実行: 各工程が成功し、全体の再実行で差分が出ない（既存のリソースを壊さない）

窓B（窓Aの後。**手元の未確認3点（Cluster Autoscaler自体、縮小時のNode削除、OCIのCCMとの組み合わせ）が閉じるまで始めない**。順序は1→5）:

1. 増加: 負荷（Pending Pod）で、Cluster Autoscalerが`MachineDeployment`のreplicasを増やし、新しいノードが`Ready`になり、`nodeRef`が付き、Pendingが解消する
2. 増えたノードの中身: gVisor（`runtimeClassName: gvisor`のPodが動く）とCilium（`CiliumNode`が`Ready`）が入り、ノードのアーキテクチャがプールの指定と一致する。amd64とarm64のプールの両方で見る
3. 減少: 負荷を外すと、縮小を有効にした設定で、ノードが減る。Machineが消え、NodeオブジェクトもAPIから消える（消えない場合は失敗として記録する。手元の確認で`NotReady`のまま残った件）。`safe-to-evict: "false"`のPod（Database）が載るノードと、PDBの`ALLOWED DISRUPTIONS`が0の部品が載るノードは縮小されない。PDBを持つレプリカ複数の部品は退避される
4. 最大: プールの最大に達すると`ClusterNodePoolAtMaximum`が発火し、Discordに届く（解消でも届く）
5. 最中の安全: 増減を起こしている間に、`verify`を実行して全分類が`PASS`のままで、`CreateProject`が新しい`ACTIVE`のクラスタ以外に配置されない（増減の最中のノードを使わない）

窓の後:

- [ ] `destroy`して、インスタンス、VCN、予約IP、ボリュームが残っていないことをOCIのAPIで確認する（2026-12-09: OCI のアカウント停止により [Vultr 版](./vultr-multicluster-test-env-implementation-todo.md)で確認する）
- [ ] 検証用の資格情報を削除する（利用者の作業。削除を促す）
- [ ] 結果を、本書の該当項目（Phase 0、6、8、9）に反映し、確認できなかったことも書く

## 公開前の条件

- [x] PSLの登録の方法を確認する（クラスタ名のまとめた登録、ワイルドカードのルール。ADR-0080の分離の要件を満たすか）（2026-12-01。設計書8.1。ワイルドカードのルールはChromiumで要件を満たした。FirefoxとSafariは未確認。**代替の「クラスタごとに別の登録ドメイン」は要件を満たさない。** 小規模な利用では登録を断られる見込みである）
- [x] 公開する環境で、PSLの登録を断られる場合の扱いを決める（2026-12-01。下の項目と同じ決定）
- [x] 外部に公開しない環境での扱いを決める（2026-12-01に利用者が選択: **PSLに登録が無ければ、公開の有無によらず、互いに信頼できる利用者に限る。** アプリ用には専用のドメインを使う。ADR-0080の6、ADR-0147の6、RUNBOOK。運用の条件で、検査も強制もしない）
- [ ] PSLに登録を申請する場合に決める: `apps.<domain>`を直接使うクラスタに要る行。FirefoxとSafariでの分離の確認も必要である（互いに信頼できないテナントを受け入れる前）

## 本書の対象外

- ワークロードクラスタの自動撤去（ADR-0146の6）
- 外部接続の無い環境（イメージとchartの配布、証明書の発行）。対象にするかは別に判断する
- Podの自動増減（HPA）。[scalability-implementation-todo.md](./scalability-implementation-todo.md)で扱う
- mTLSクライアント証明書の自動更新（[ADR-0134](../adr/0134-issue-workload-cluster-client-certificates-through-kubernetes-csr-pulled-by-the-platform.md)）
