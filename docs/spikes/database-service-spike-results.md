# Database Service スパイク結果（Phase 0）

[database-service-implementation-todo.md](../todo/database-service-implementation-todo.md)のPhase 0（D1〜D10）の実機結果。設計は[database-service-design.md](../design/database-service-design.md)、決定は[ADR-0116](../adr/0116-database-service-cloudnativepg-dedicated-postgres-per-database-crd.md)〜[ADR-0118](../adr/0118-database-backup-pitr-via-barman-cloud-plugin-to-storage-system-bucket.md)。

**実施日**: 2026-10-17。既存のkindクラスタ`minerva-dev`（2ノード、Cilium、WSL2 11GB）を使い、専用Namespace`spike-db`で実施して終了後に削除した。再現用のマニフェストとスクリプトは[scripts/spike/database/](../../scripts/spike/database)。

| 項目 | バージョン |
|---|---|
| CloudNativePG（chart / operator） | 0.29.1 / 1.30.1 |
| Barman Cloud Plugin（chart / 本体） | 0.8.1 / v0.15.1 |
| PostgreSQL（CNPG既定イメージ） | 18.6（`imageName`未指定だと最新メジャーになる） |
| ストレージ | `standard`（rancher.io/local-path、`allowVolumeExpansion: false`） |
| S3 | dev SeaweedFS（`paas-storage`） |

## 結果の要約

| # | 結果 | 要点 |
|---|---|---|
| D1 | 合格 | 1/3インスタンスとも起動。標準NetworkPolicyで許可ラベルのPodだけ5432に届く |
| D2 | 合格 | `db.nano`相当のアイドルは53MiB・4m。負荷時も256Miに収まる |
| D3 | 確定（gVisorなし） | fsyncは同等だが、書き込みTPSは低並行度でgVisorが約28%低い。かつCNPGの`Cluster`は`runtimeClassName`を持たない |
| D4 | 合格（計時は一部欠落） | PVCとデータは保持。HAでも復帰する。休止中も`Ready=True`のまま |
| D5 | 合格（条件つき） | WALアーカイブ・ベースバックアップ・PITRが動く。S3到達にはNamespaceラベルが要る |
| D6 | 合格 | `hostnossl reject`で平文拒否、`verify-full`が通る。所有者は信頼済み拡張だけ作れる |
| D7 | 合格 | 枯渇を再現。Pooler 1つ35MiBで200接続を捌く |
| D8 | 合格（ダウンタイム約87秒） | 16→17→18のin-placeが成功。ダウングレードはwebhookが拒否 |
| D9 | 部分的 | 拡張不可のStorageClassではoperatorログにだけエラーが出て、statusはhealthyのまま。成功側は未検証 |
| D10 | 20個まで | 20 Databaseが126秒で全て起動。etcd約180KiB/個、postgresは平均67MiB |

## D1: CNPGの起動とNetworkPolicy

- `instances: 1`はCluster作成から約51秒でReady、`instances: 3`は約66秒でReady（3 Podとも同一ノードに載ったのは、devが実質1ワーカーのため）。
- `default-deny-ingress`＋`allow-db-clients`（`paas.minerva.dev/workload=true`のPodから5432、`cnpg.io/cluster`付きPod同士の5432/8000、`cnpg-system`から8000）を適用した後も、HAのレプリケーションは健全なまま。
- 接続結果: 許可ラベル付きの同一NamespaceのPodは接続できる。ラベル無しの同一Namespace、別Namespaceからラベルだけ真似たPodは、いずれも接続できない。
- 設計書のNetworkPolicy記述には、**operatorへの8000許可**（`cnpg-system`から）を足す必要がある。これを欠くとoperatorがインスタンスのstatusを取れなくなる（このスパイクでは許可を入れたまま測ったので、欠いた場合の挙動は実測していない）。

マニフェスト: [d1-cluster.yaml](../../scripts/spike/database/d1-cluster.yaml)、[d1-ha.yaml](../../scripts/spike/database/d1-ha.yaml)、[d1-netpol.yaml](../../scripts/spike/database/d1-netpol.yaml)。

## D2: フットプリント

`requests: 100m/256Mi`、`limits: 256Mi`、パラメータ`shared_buffers=64MB`・`max_connections=50`・`work_mem=2MB`で測定（[d2-nano.yaml](../../scripts/spike/database/d2-nano.yaml)、[d2-measure.sh](../../scripts/spike/database/d2-measure.sh)）。

| 構成 | アイドルのメモリ | アイドルのCPU |
|---|---|---|
| CNPG既定（`shared_buffers=128MB`） | 112MiB（うちfile 78MiB） | 4m |
| チューニング済みnano（`shared_buffers=64MB`） | 53MiB | 4m |

- 負荷時（pgbench 20接続45秒、scale 10）: TPS約1,040、失敗0。cgroupのpeakは上限の256MiBに張り付くが、内訳はanon 32MiB・shmem 74MiB（shared_buffersを触り切った分）・残りが回収可能なページキャッシュで、**OOMは0**（`memory.events`の`oom_kill`が0）。実使用（anon＋shmem）は約107MiB。
- 結論: **`db.nano`は256Miで成立する**。`shared_buffers`はメモリの25%（64MB）が妥当。CNPG既定のままだと`shared_buffers`が上限の半分を占めるので、プランから必ず導出する。
- 設計書のプラン表の`max_connections: 20`は保守的。50接続でも256Miに収まったが、接続ごとのバックエンド（work_memなど）で増えるので、nanoは20〜30のまま維持を提案する。

## D3: runc対gVisor

同一イメージ（`postgresql:17`）・同一設定の素のPodを2つ（`runtimeClassName`の有無だけ違う）、PVC（local-path）上で、同一Pod内のlocalhostから測定（[d3-pods.yaml](../../scripts/spike/database/d3-pods.yaml)、[d3-bench.sh](../../scripts/spike/database/d3-bench.sh)）。

| 指標 | runc | gVisor |
|---|---|---|
| `pg_test_fsync` fdatasync（ops/s、2回） | 364 / 342 | 319 / 352 |
| `pg_test_fsync` fsync（ops/s、2回） | 155 / 142 | 152 / 165 |
| pgbench 1接続（TPS / 平均遅延） | 275 / 3.6ms | 198 / 5.0ms |
| pgbench 8接続 | 823 / 9.7ms | 765 / 10.5ms |
| pgbench 32接続 | 1,134 / 28.2ms | 1,110 / 28.8ms |

- **fsyncは差が出ない**（ばらつきの範囲）。差は低並行度のトランザクション遅延に出て、1接続で約28%、8接続で約7%、32接続で約2%。各条件1回の測定で、反復による誤差は取っていない。
- 結論: ADR-0116 Decision 7（DB Podはgvisorを使わない）は**維持**。性能差は致命的ではないが、(a) 小さなDBほど遅延が悪化する、(b) CNPGの`Cluster`に`runtimeClassName`が無く、使うにはRuntimeClassを強制する別の仕組み（admission）が要る、(c) DB Podはテナントのコードを含まない、の3点から得るものが少ない。
- 注意: 測定はWSL2のdev環境で、ディスクの絶対値に意味は無い。本番の実ディスクでの差は、本番相当の環境で再測定するまで確定とは言えない。

## D4: hibernation

`kubectl annotate cluster/<name> cnpg.io/hibernation=on`（戻すときは`off`）。

- 1インスタンス・3インスタンスとも、annotationを付けてからPodが消えるまで2〜5秒。**PVCは全て保持**（`Bound`のまま）。
- `off`に戻すと、3インスタンスは約20〜30秒で全Podが1/1に戻り、プライマリは元の`d1-ha-1`のまま、データ（テスト行）も保持。1インスタンスは15秒以内に復帰した。**復帰時間の厳密な計時は取り損ねた**（待機条件が古いReadyで即座に返った）ので、数値は概算。
- **罠**: 休止中も`status.phase`は`Cluster in healthy state`、`Ready=True`のまま。休止の判定は`conditions`の`cnpg.io/hibernation=True`を見る必要がある。`DatabaseReconciler`のstatus（`phase`/`readyInstances`）は、この条件を読んで`Suspended`にする。

## D5: Barman Cloud Plugin ＋ SeaweedFS

[d5-barman.yaml](../../scripts/spike/database/d5-barman.yaml)、[d5-backup.yaml](../../scripts/spike/database/d5-backup.yaml)、[d5-restore.yaml](../../scripts/spike/database/d5-restore.yaml)。

- WALアーカイブ（`ContinuousArchiving=True`）、ベースバックアップ（Backup CR、method=plugin）は動く。小さなDBのベースバックアップは18秒。80MBのオブジェクトのマルチパートアップロードもSeaweedFSで成功（パススタイル、リージョン`us-east-1`、`endpointURL`指定）。ただしマルチパートはaws cliでの確認で、Barman自身の大きなバックアップでは測っていない。
- **PITR**: 1,000行→ベースバックアップ→+1,000行（目標時刻）→+1,000行、の後に`targetTime`を指定して新しいClusterとして復元し、**2,000行（目標時点）で一致、以降の1,000行は含まれない**ことを確認。復元は約54秒で新Clusterがreadyになった。
- **罠1: 目標時刻がアーカイブ済みWALの範囲を超えると、復元が失敗する**。PostgreSQLは目標より後のコミットを見て初めて停止するので、`recovery ended before configured recovery target was reached`で終了し、Jobが失敗を繰り返す。最初の試行はこれで失敗した（原因は、WAL切り替えと同一トランザクションにしたため、最後のコミットが未アーカイブのWALに入っていたこと）。`ListRestorePoints`は「最後にアーカイブされたコミット時刻」を上限として返し、`restore_from`はその範囲外を事前に拒否する必要がある。
- **罠2: SeaweedFSのS3は、`paas.dev/project-id`ラベル付きのNamespaceからしか届かない**（`paas-storage`のNetworkPolicy）。最初のバケット作成はこれでタイムアウトした。DB PodがProjectのEnvironment Namespaceにあれば満たされる。`sys-database-backups`バケットを使う設計（ADR-0118）でも、DB Pod→S3の到達性はこのラベルに依存する。
- **罠3: Pluginのサイドカーはネイティブサイドカー（initContainer）で、Pod定義に`plugin-barman-cloud`が加わる**。コンテナ数やリソースの集計で、postgresだけを前提にしない。
- 資格情報の粒度（ADR-0118 Risk）は**未検証**: devのSeaweedFSのadmin資格情報をそのまま使った。バケット単位・プレフィックス単位に絞った資格情報で動くかは、Storage Serviceの資格情報の発行方式に依存するため、Phase 4で確認する。
- 保持期間（`retentionPolicy: "7d"`）の掃除は未検証（実時間が要る）。

## D6: TLSと所有者ロール

- CNPG既定のpg_hbaは、`hostssl`の証明書認証（レプリケーション・pooler）のあとに、**平文を許す`host all all all scram-sha-256`が入る**。TLS必須にするには`spec.postgresql.pg_hba: ["hostnossl all all all reject"]`を足す（既定規則の前に挿入される）。足すと`sslmode=disable`の接続は`pg_hba.conf rejects connection ... no encryption`で拒否され、TLSv1.3で接続できる。設計書の`pg_hba`（`hostssl`のみ）はこの1行で実現できる。
- `sslmode=verify-full`は、CNPGが発行するCA（`<cluster>-ca`のSecret）で、`<cluster>-rw`・`<cluster>-rw.<ns>.svc`の両方のホスト名で通る。利用側に配るCAは`<cluster>-ca`の`ca.crt`。
- `enableSuperuserAccess: false`の所有者ロール`app`は、`rolsuper`・`createdb`・`createrole`がすべてfalse。`app`データベースの所有者。
  - 作成できた拡張: `pgcrypto`・`pg_trgm`・`uuid-ossp`・`hstore`・`citext`（trusted extension）。
  - 拒否された: `file_fdw`・`dblink`・`postgres_fdw`（superuser要）、`COPY TO/FROM`のファイル・プログラム、`pg_read_file`、`ALTER SYSTEM`（`not allowed in this environment`）、`CREATE ROLE`・`CREATE DATABASE`、`SET ROLE postgres`。
  - 許可リストは「trusted extensionのうちイメージに入っているもの」で足りる。`dblink`・`postgres_fdw`が要る要望には、拡張ごとに別途の判断が要る。
- テスト用SQL: [d6-priv.sql](../../scripts/spike/database/d6-priv.sql)。

## D7: 接続枯渇とPooler

- `max_connections=50`のnanoに、Podから60接続を同時に張ると、**47成功・13失敗**。エラーは`sorry, too many clients already`と`remaining connection slots are reserved for roles with the SUPERUSER attribute`（予約枠を引いた実効上限が47）。Functionの急なスケールアウトでこの形になる。
- CNPG `Pooler`（PgBouncer、`poolMode: transaction`、`default_pool_size: 10`、`max_client_conn: 500`、[d7-pooler.yaml](../../scripts/spike/database/d7-pooler.yaml)）を1 replica置くと、同じnanoに**200接続を同時に張って200成功**、DB側の実接続は16。PgBouncer自体は**メモリ35MiB、アイドルCPUほぼ0**（requests 25m/32Mi、limits 64Miで動作）。
- 注意: transaction poolingは、セッション状態（`SET`、アドバイザリロック、`LISTEN`、prepared statementの一部）を使うクライアントを壊す。設計書9章の`pooler`は**opt-in（既定はfalse）**とし、Functionからの接続の既定にはしない方針を提案する。Poolerは別のService・Podを増やす（接続先ホスト名が`<cluster>-pooler`に変わる）。

## D8: メジャーアップグレード

- `spec.imageName`を`postgresql:16`→`:17`に書き換えるだけで、in-placeでアップグレードされる（16.15→17.11、10万行保持）。続けて17→18も成功。
- ダウンタイム（17→18、1インスタンス、小さなDB、200msごとの書き込みクライアントで観測）: 失敗区間は**約87秒**（patchの+1.3秒から+88.7秒）。DBが小さいため、ほぼ「Pod再作成＋pg_upgradeの固定コスト」。DBが大きくなれば伸びる。HA構成での挙動は測っていない。16→17の1回目は、書き込みクライアントの権限不備（テーブルをsuperuserで別DBに作った）で計時が無効になったため、17→18で測り直した。
- **ロールバック**: アップグレード後に古いメジャーへ戻す`imageName`の変更は、webhookが`can't downgrade from major 18 to 17`で拒否する。ロールバックは**バックアップ（ADR-0118）からのPITR復元**になる。アップグレード前に必ず直近のベースバックアップがあることを、アップグレード操作の前提条件にする。pg_upgradeが失敗した場合の挙動（旧PVCが残るか）は、失敗を作れなかったので未検証。
- 注意: `imageName`を省略すると、CNPGの最新メジャー（今回は18）になる。プラットフォームは必ず`imageName`を固定する。

## D9: ボリューム拡張

- `allowVolumeExpansion: false`のStorageClass（dev）で`storage.size`を1Gi→2Giに変えると、**webhookは受理するが、operatorがPVCの変更に失敗し（`error while changing PVC storage requirement`）、`Cluster`のstatusは`healthy`のまま**で、`phaseReason`も空。エラーはoperatorのログにしか出ない。さらに**縮小はwebhookが拒否する**（`can't shrink existing storage`）ので、受理された2Giのspecを元に戻せない。
- 結論: 拡張の可否はStorageClassに依存する。`DatabaseReconciler`は、(a) 拡張前に`StorageClass.allowVolumeExpansion`を確認して、不可なら`UpdateDatabase`を`FailedPrecondition`で拒否する、(b) PVCの`status.capacity`が`spec.storageGB`に追いつかない間は`Resizing`として見せる、の2つを持つ。devは拡張不可なので、devでは拡張を検証しない（ADR-0116 Riskの想定どおり）。
- 拡張が成功する側（対応するStorageClassでの反映時間・オンライン拡張）は**未検証**。

## D10: 規模

nano相当（`requests 50m/128Mi`、`limits 256Mi`、`shared_buffers=32MB`）の単一インスタンスClusterを20個同時に作成（[d10-scale.sh](../../scripts/spike/database/d10-scale.sh)。メモリ集計のPythonは一部コンテナで失敗したため、メモリは終了後に`crictl stats`から手で集計した）。

| 指標 | 結果 |
|---|---|
| 作成から全て健全までの時間 | 126秒（20個、並列） |
| etcd使用量の増加 | +3.5MiB（28.9→32.5MiB）→ **約180KiB/Database**（`apiserver_storage_size_bytes`の差。Cluster・Pod・PVC・Secret・Service・SA等の合計） |
| postgresコンテナのメモリ（working set、アイドル） | 平均67MiB、最大79MiB |
| CNPG operatorのメモリ | 57MiB（20個時点） |
| ホストの使用メモリ増 | +572MiB（20個。キャッシュ共有のため、working setの合計より小さい） |

- etcdは、FaaSのFunction（約94KB）・Application（約91KB）の**約2倍**（Secret・Service・Pod・PVC・ロール類を多く持つため）。ADR-0097の目標数を議論するときは、Databaseを1つ=約180KiBで数える。ただしetcdの値は`apiserver_storage_size_bytes`の差で、FaaSスパイクの手法（`etcd_mvcc_db_total_size_in_bytes`）とは厳密に同じではない。
- 20個で止めた理由は、ホストが11GBでほかのdevサービスが同居しているため。メモリは線形に外挿すると、1,000個で約67GiB（アイドル）。**1つ1Podなので、1クラスタあたりの上限はメモリとPod数（ノードあたり110）で決まる**。共有Postgresプラン（ADR-0116 Alternative 1）を足すかは、この数字では決められない（本番相当のノードで再測定が要る）。

## 未検証・持ち越し

- D4の復帰時間の厳密な計時。
- D5の資格情報のスコープ粒度、`retentionPolicy`の掃除、大きなDBでのバックアップ時間とS3の書き込み量。
- D8のHA構成でのアップグレードと、pg_upgrade失敗時のロールバック。
- D9の拡張成功側（対応するStorageClassが要る）。
- D3の本番相当ディスクでの再測定、D10の本番相当ノードでの再測定。
- クラスタ外からの接続（SNI）は、設計書のとおりPhase 6。

## ADRへの反映（提案）

ADRのStatusは変えていない。次の点を反映したうえで、`accepted`にするかを決める。

- ADR-0116: Decision 7を実測（D3）で補強。Risksのリソース下限を、nanoのアイドル53MiB・実使用約107MiBで更新。`imageName`を固定する。`hostnossl reject`でTLS必須。メジャーアップグレードは前提条件にベースバックアップ。
- ADR-0118: Pluginの成熟度（SeaweedFS互換）はマルチパート・PITRまで確認。資格情報の粒度は未検証のまま。PITRの上限（アーカイブ済み範囲）を`ListRestorePoints`の設計に入れる。
