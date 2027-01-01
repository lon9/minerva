# Storage クラスタ分離 実装 TODOリスト

[storage-cluster-separation-design.md](../design/storage-cluster-separation-design.md) を実装可能な単位に分解したもの。各フェーズがそれ自体で RED→GREEN→REFACTOR を回せる単位にしてある。

関連: [移行設計](../design/storage-cluster-separation-migration.md)、[ADR-0148（セル化）](../adr/0148-storage-cells-assign-each-bucket-to-one-of-several-seaweedfs.md)、スパイク結果は [multi-cluster-helm-implementation-todo.md](./multi-cluster-helm-implementation-todo.md) の「Storage（SeaweedFS）を別クラスタに置くスパイク」。

> 状態（2026-12-05）: スパイク・設計・ADR・Phase 0・1・6a（セルの骨格）は完了。Phase 2 は chart・NetworkPolicy・egress・入り口の manifest と、Storage クラスタ側の実機確認（TLS 経由で 8 項目）まで。Platform からの TLS の通しは未了。Phase 3 は D3・D4 を決め、chart・values・RUNBOOK まで（Kind で CronJob・Prometheus を確認。filer の実スナップショットと復元も Kind で確認済み。障害の確認と WAL 滞留の測定は Platform の起動が要り未了）。Phase 4 以降は未着手。既定は同居のまま（分離は values で選ぶ）。
> Phase 0〜1 は分離を採るかどうかに関わらず価値がある（公開前に入れておくべき項目を含む）。**Phase 6a（セルの骨格）は Phase 0・1 の後に入れる**（ADR-0148 Decision 8 の改訂。リリース前に契約を固めるため）。Phase 2〜4 は分離を実際に使うときに着手する。Phase 5・6b は条件が揃ったときだけ。

## 方針

- 同居の既定を壊さない。分離しない利用者の資源・設定は今のまま。
- Go の変更は Phase 0 の `Bucket.status.cell` 程度。それ以外は chart・values・NetworkPolicy・RUNBOOK。
- 互換性の考慮は不要（pre-release）。CRD・proto・values は直接変更し、旧形式は残さない。
- Chart のテストは `chart_test.go`（helm template の出力を検証）に足す。実クラスタの確認は kind の 2 クラスタ（`DEV_STORAGE_CLUSTER`、`stack.sh storage`、`storage-cluster-expose.yaml`）。

## Phase 0: 公開前に決めて入れる項目（ADR-0148 Decision 9）

後から足すと CRD・API が壊れる。分離を採らなくても先にやる。

- [x] RED: `Bucket.status.cell` が reconcile 後に `default` になるテスト（`services/storage` の envtest またはユニット）
- [x] `apis/paas/v1beta1/bucket_types.go` の `BucketStatus` に `Cell string` を追加。`make generate-crds`、CRD の chart への反映
- [x] `storage-controller` が `status.cell = "default"` を書く（物理名と同じタイミング）
- [x] 公開 API に載せるか決める（`Bucket` の proto・`buckets get` の出力に `cell` を出すか）→ **今は載せず、Phase 6a の D10 で決める**。セルが `default` の 1 つの間は全 Bucket が同じ値で情報がなく、proto のフィールド追加は後からでも加法的。テナントは `s3_endpoint` で接続先を受け取るのでセル名は不要（構成の露出を避ける）。出すなら Operator API のみが安全。載せるなら `buf generate`、CLI/SDK/Console/docs を同じ変更で更新
- [x] **固定の S3 向き先を持つテナント向けクライアントの棚卸し**（CLI と Console は資格情報の `s3_endpoint` を使っていて固定値なしと確認済み）。未確認: `sdk/go`、`minerva-samples`、docs-portal の記述、MCP adapter。固定値があれば `s3_endpoint` の利用に直す → 確認済み: `sdk/go`・`minerva-samples`（`s3Endpoint` を優先）・MCP adapter・docs は固定値なし
- [x] 使用量・メータリング・監査アーカイブの複製（`GetBucketReadCredentials`）が、資格情報の `s3_endpoint` を使っているか確認（ADR-0148 のリスク）。使っていなければ直す（単一セルでも結果は同じ） → `GetBucketReadCredentials` が `s3_endpoint` を返していなかったため返すように修正（`WithPlatformS3Endpoint`）。使用量計測は設定済みの単一バックエンドを使う（単一セルでは同じ。Phase 6a の `CellClients` で置き換える）
- [x] storage-service-implementation-todo.md の「将来」に、本 TODO への参照を足す

## Phase 1: 向き先の共通値と、取りこぼしの検出

分離の切り替えを 1 か所の変更にする（設計 4.1）。

- [x] 決定 D5: 共通値の置き場所 → Helm `global.storage.internalS3Endpoint` を各チャートが読む（設計 4.1）
- [x] RED: 共通値 `global.storage.internalS3Endpoint` を変えると（`deploy/helm/storage-endpoint/chart_test.go`、Traefik は `traefik/chart_test.go`、dev は `stack-values/storage_endpoint_test.go`）、次の全チャートの endpoint が同時に変わる `chart_test.go`
  - `storage-controller`（`s3.endpoint`）、`storage-admin`（`sts.endpoint`）
  - `zot`（`s3.regionEndpoint`）、`postgres`（`backup.endpointURL`）、`backup-replicator`（`endpointURL`）
  - `build-admin`（`logsS3Endpoint`）、`build-controller`（`logArchive.s3Endpoint`）、`audit-admin`（`archive.s3Endpoint`）
  - Traefik の `storage-s3-ingress-routers.yml` の upstream
- [x] ワークロードクラスタ側は別系統（`s3Endpoint`、`orchestrator` の `database.backup.endpointURL`、Traefik の `workload-storage-s3` upstream）。共通値から導けるものと、クラスタごとに持つものを分け、`workload-storage-s3` が Platform 側の upstream と食い違わないことを test で縛る（片方だけ変えるとワークロードの経路だけ旧ストアに残る）
- [x] 個別の endpoint 指定は上書き用に残す。共通値と個別値が食い違う場合の優先順位を `values.yaml` のコメントとテストに書く
- [x] `build-admin` / `build-controller` の「セット」検証は、共通値を機能が有効なときだけ適用する形にした。他のチャートは endpoint が空なら必須検査で失敗する既存の形のまま（共通値も空なら同じ）
- [x] 決定 D6: クラスタ一覧に登録しない（既存の `db/projectrepo` テストが、登録済みクラスタのみが配置対象であることを押さえている。新規テストは足さない）
- [x] dev の stack を共通値経由にした（`stack-values/_global.yaml` を `stack.sh` が全リリースに渡す。6 リリースのリテラルは削除）。helm template と stack-values のテストは通過。**実機の `make dev-stack-up` は未確認**（Kind を起動していない）
  - 2026-12-07: helmfile の導入（単一・Platform・ワークロード）も各層の `_global.yaml` を読むようにし、OCI と `clusters join` / `verify` を StorageCell に合わせた。テストのみで確認（実機の `helmfile sync` は未実行）
  - 2026-12-12: Vultr の窓で、`clusters verify` が分離構成でも `s3.<domain>:8002` を求めて不合格になった。`join` の生成する `build-controller` の `s3Endpoint` も 8002 だった。クラスタ設定と `platform/connection.yaml` に `separateStorage` を足し、`join`（values とネットワーク許可の一覧）と `verify` が従うようにした

## Phase 2: Storage クラスタの入り口とネットワーク

先に決定 D1・D2 が要る。

- [x] 決定 D1: 入り口の方式 → **Traefik**（Storage クラスタにも Traefik を置く。Platform と TLS・ルーティングの仕組みが揃い、セル別ホストにも拡張しやすい。2026-12-05 決定）
- [x] 決定 D2: クラスタ間の TLS → **サーバー TLS のみ**（認証は SigV4/STS。到達元の絞り込みは NetworkPolicy と入り口で行う。2026-12-05 決定）。mTLS にする場合の参考:ADR-0097 の workload mTLS（cert-manager、`deploy/cluster/cert-manager/workload-mtls.yaml`）と同じ仕組みを使えるかを先に確認
- [x] Storage クラスタ用の chart / values 構成を追加 → `deploy/cluster/storage-cluster/`（`seaweedfs-values.yaml`、Traefik 用の `Certificate` + `IngressRoute`（`s3-ingress.yaml`）、README）。Traefik 自体は上流 chart を使う。helm template と manifest のテストあり（`storage_cluster_test.go`）。**実クラスタへの適用は未確認**（Phase 2 の実機確認で行う）
- [x] RED→GREEN: Storage クラスタの SeaweedFS の `networkPolicy`: 入り口の Pod からの 8333 のみ許可、master / filer の gRPC・管理ポートは外に出さない → `networkPolicy.platformClients=false` で Platform 側 namespace 向けのルールを描画せず、Traefik（8333 のみ）・同一 namespace・Prometheus だけにした。`chart_test.go`
- [x] Cilium の `fromEntities: world`（8333 のみ）の CiliumNetworkPolicy は**用意しない**（2026-12-05 決定。本番は LB 経由の Traefik。スパイクの罠として `deploy/cluster/storage-cluster/README.md` に記録）
- [x] env Namespace の `allow-egress-storage`: Storage クラスタの IP が `egressDenyCIDRs` の内にあるときは ipBlock にする → `Config.StorageCIDRs`（`PLATFORM_STORAGE_CIDRS`、chart の `config.storageCIDRs`）。指定した CIDR が S3 ポートのみの ipBlock になる。未指定なら従来どおり
- [x] values の検証（2026-12-05）: Storage クラスタの IP が拒否範囲（組み込みの私的範囲＋`egressDenyCIDRs`）の内にあるのに ipBlock（`storageCIDRs`）が覆っていない場合、orchestrator が起動時に失敗する。Helm には CIDR の包含判定が無いため Go 側（`Config.Validate`）で行い、IP は `config.storageAddrs`（`PLATFORM_STORAGE_ADDRS`、IP リテラルのみ・DNS 解決なし）で渡す。テストは `services/orchestrator/config_test.go`（RED→GREEN）と orchestrator chart_test。未設定なら従来どおり（検証なし）。dev の overlay は `storageAddrs` を設定していない
- [x] `tenant-isolation-check` の `seaweedfs.paas-storage` プローブ: 対象は values の `probes[].host` で既に設定可能（chart_test で確認済み）。分離時は Storage クラスタの入り口の名前を指定する
- [x] orchestrator の `storagePodLabels` が分離時に残っていても無害であることを確認 → 同じ rule に ipBlock が並ぶだけで、namespace 側のピアは一致する Pod が無いまま残る（`TestBuildNetworkPolicies_storageEgressAddsIPBlocksForASeparateStorageCluster`）
- [x] **実機確認（kind、2026-12-05）**: wl2 を Storage クラスタ役にし、`deploy/cluster/storage-cluster/` の values と `s3-ingress.yaml` で SeaweedFS（namespace `storage`）と上流 chart の Traefik（namespace `storage-traefik`、NodePort 30443）を入れた。証明書は cert-manager の `apps-selfsigned`（SAN `s3.storage.test`）。Docker の `kind` ネットワーク上の別コンテナ（aws-cli、CA を `--ca-bundle` で渡す）から TLS 経由で確認し、スパイクの 8 項目は**すべて同じ結果**（自バケットの PUT/GET、他バケットの PUT/GET は `AccessDenied`、読み取り専用は GET のみ通り PUT/DELETE は `AccessDenied`、発行済み資格情報での再 `AssumeRole` は `AccessDenied`。バージョニング有効化、300MB の往復も成功）。CA を渡さないと接続に失敗し（curl の status 000）、平文で 30443 に送っても S3 には届かない（404）。NetworkPolicy は別 namespace の Pod から S3・master・filer・volume のどれにも届かず、Traefik のラベルを持つ Pod だけが 8333 に届いて他のポートは閉じたまま（`storage-traefik` の無印 Pod も拒否）。平文 NodePort（スパイク）との差: ①クライアントが CA を信頼する必要がある（本番は公開 CA）、②Cilium の `fromEntities: world` は不要（Traefik が経路上にいるため）、③Traefik 側に `allowCrossNamespace` が要る。**この確認に含まない**: Platform の Pod（storage-controller / storage-admin）が TLS 経由でこの入り口に届く通し（Platform の minerva-dev が現行コードで動いていないため。次項の Phase 6a の実機確認と合わせて行う）
  - 罠: 同じクラスタに別の Traefik（ワークロード用）があると上流 chart の `IngressClass` が所有者の違いで衝突する → `ingressClass.enabled=false` を付ける（`deploy/cluster/storage-cluster/README.md`）

## Phase 3: 運用（バックアップ・監視・障害）

先に決定 D3・D4 が要る。

- [x] 決定 D3: filer PVC のバックアップ方式 → **VolumeSnapshot**（2026-12-05 決定。追加コンポーネントが最小）。ADR-0137 のオフクラスタ複製との役割の整理は未了（filer のメタデータ復旧用で、オブジェクト本体の複製とは別）
- [x] filer のバックアップを Storage クラスタに実装。**復元手順を実機で確認**（filer の PVC を消して復元し、バケット一覧・オブジェクト・バージョニング設定が戻る） → 実装: seaweedfs chart の `filer.snapshot`（CronJob + Role、`keep` 件を残して間引く。`filer_snapshot_test.go`）。**実機確認（Kind wl2、2026-12-05）**: snapshot-controller と CSI hostpath ドライバ（csi-driver-host-path v1.15.0、StorageClass `csi-hostpath-sc` を別途作成）を入れ、filer PVC をその class に置いて CronJob を実行 → `VolumeSnapshot` が `READYTOUSE=true`。バージョニング有効のバケットに 2 版のオブジェクトと 1 つの別オブジェクトを入れた後でスナップショットを取り、その後に別オブジェクトと別バケットを作ってから、RUNBOOK の手順（filer を 0 に、PVC を削除、`dataSource` つき PVC を作成、filer を 1 に）で復元した。結果: スナップショット後に作ったバケット・オブジェクトは無く、スナップショット時点のバケット・2 版（`list-object-versions`）・versioning `Enabled`・内容が戻った（スナップショット後の書き込みは失われる、と RUNBOOK の記述どおり）。罠: ドライバの deploy.sh は StorageClass を作らない。kind の `registry.k8s.io/kubectl` には sh が無く、`bitnami/kubectl` を image に指定した
- [x] 決定 D4: 監視の渡し方 → **federation**（2026-12-05 決定。Storage 側で警告を評価・送信でき、Platform が止まっていても届く）
- [x] Storage クラスタ内の Prometheus（または Agent）と、`seaweedfs-disk-alerts.yml` の評価 → `deploy/cluster/storage-cluster/prometheus-values.yaml`（既存の prometheus chart、`clusterID: storage`、`platformAlerts` 無効、`scrapeTargets` 空）。Platform 側は prometheus chart の `federations`（`/federate`、`honor_labels`）。Kind（wl2）で SeaweedFS と並べて、`seaweedfs-disk` ルールの読み込み、volume server の scrape、`/federate` が `minerva_cluster="storage"` つきで系列を返すことを確認。**Platform の Prometheus から実際に取り込む通しと、`/federate` を Platform だけに見せる入り口（Traefik + 到達元の絞り込み）は未了**
- [x] 警告が Platform の通知基盤に届くことを確認（Storage クラスタ単独で黙って詰まらない）→ Kind（wl2、2026-12-05）で Storage 側の Prometheus + Alertmanager（`prometheus-values.yaml`、`receiver.type=slack`、webhook は pod 内の受信用サーバー）を入れ、①`paas-seaweedfs-disk` を含むルールの読み込みと、アラートに `minerva_cluster=storage` が付くこと、②Watchdog のハートビートが webhook に届くこと（Prometheus と Alertmanager が止まれば途絶える）、③`SeaweedFSVolumeDiskCritical` を Alertmanager に注入すると `direct` の受信先に `[FIRING:1] ... storage critical` が届くことを確認した。**実際の Discord/Slack と、ディスクを実際に埋めた発火は未確認**（ルール自体は単体テストと評価で確認済み）。Platform の Alertmanager と同じ Secret を使えば同じチャンネルに届く。注意: prometheus chart の ClusterRole 名は固定（`prometheus`）なので、同じクラスタに別の Prometheus（wl2 の `monitoring`）があると衝突する。専用の Storage クラスタでは起きない
- [ ] 障害の確認（kind）: **一部確認（2026-12-05、同居構成。SeaweedFS の StatefulSet を 0 にして代用）**: 停止中に作った Bucket は `Ready=False`（`BackendFailure`、`status.cell=default`）、同時に作った別の不正な Bucket は即座に `InvalidProject` になり controller は止まらず、iam などの Pod は動き続けた。復旧（replicas を 1 に戻す）後、自動で `Ready=True` に戻った。**2 クラスタ構成の確認（2026-12-05、Kind）**: wl2 の SeaweedFS（`stack.sh storage` 相当、NodePort 30833、管理者鍵は Platform と同一）に、`helm upgrade storage-cell --reuse-values --set-string s3Endpoint=… --set-string stsEndpoint=http://minerva-dev-wl2-control-plane:30833` で `default` セルだけを向け直した（Platform の Pod から名前解決・到達とも可）。新しい Bucket は wl2 に作られ `Ready=True`、発行した資格情報（wl2 の STS）で PUT/GET/DELETE が通った（ホストから Docker ネットワークの IP は届かないので wl2 の S3 に port-forward）。次に wl2 の Docker ノードを停止: 新規 Bucket が 2 つとも 45 秒以内に `Ready=False`（`BackendFailure`、`status.cell=default`）になり、2 つ目も詰まらず処理された（controller の panic なし、Pod の異常なし）。IAM の whoami・ServiceAccount の作成と一覧・Project 一覧は停止中も応答した。wl2 を起動すると手作業なしで約 111 秒後に全 Bucket が `Ready=True`（`Provisioned`）へ戻った。確認後にセルを元（同居）へ `helm rollback` で戻した。**未了**: Environment・Application の CRUD（wl2 がワークロードクラスタも兼ねており、停止すると Storage 以外の理由でも失敗するため、この構成では切り分けられない。別のワークロードクラスタが要る）。Storage クラスタを停止して、
  - Bucket が `Ready=False`（理由つき）になり、他の Platform の機能（IAM、Project、Application の CRUD）は動き続ける
  - `storage-controller` が他の reconcile を止めない
  - 復旧後に自動で `Ready=True` へ戻る
- [x] CNPG の WAL アーカイブの滞留量（2026-12-05、Kind）: 同居の SeaweedFS を 0 にして代用。279MB の WAL を発生させると未アーカイブが 17 セグメント（約 272MB）増え、アイドル時は約 5〜10 分に 1 セグメント。復旧後は約 1 分で 0 に戻った。許容時間の式と目安を RUNBOOK に記載。**未測定**: PVC が満杯になる挙動（Kind の local-path は容量を強制しない）
- [x] RUNBOOK: Storage クラスタ分離構成の運用（TLS 証明書の更新、PVC の拡張、ディスク逼迫時の対応、停止時の影響）→ `docs/guides/RUNBOOK.md` の「Dedicated Storage cluster」。実機未確認の箇所は本文に明記

## Phase 4: 分離構成の Helm 統合とドキュメント

- [x] （2026-12-05、平文 NodePort で実装。下の「着手前に要る設計」は dev では平文を選んで回避。Platform 側の通しは未了）`make dev-stack-up` に「Storage を別クラスタに置く」オプションを足す（`DEV_STORAGE_CLUSTER=1` など。`spike-storage-cluster/` の内容を stack-values に正式化し、スパイク用のディレクトリは移す／消す）
  - 方針（2026-12-05 決定）: wl2 を Storage クラスタに再利用し、Traefik + TLS（Phase 2 で確認した構成）で正式化する。
  - **決定（2026-12-05）: dev は平文 NodePort のままにし、Platform の Pod から TLS 経由で入り口に届く通しは後回し**（本番相当の環境で確認する。共通の CA 束の口は今は足さない）。
  - **着手前に要る設計（2026-12-05 調べ）**: Platform の Pod が Storage の入り口の自己署名 CA を信頼する経路が無い。`storage-controller`・`storage-admin`・`zot`・`postgres`（barman）・`build-admin`・`build-controller`・`audit-admin` のどのチャートにも CA 束・追加 env・追加 volume の values が無く、Traefik の upstream も `serversTransport`（CA 指定）が無い。本番は公開 CA なので不要。dev だけのために各チャートへ足すか（共通の `global.tls.caSecretRef` のような口を足す案）、dev は平文 NodePort に留めるかを決めてから実装する。名前解決（`s3.storage.test` を Platform の Pod から引く方法。CoreDNS の `hosts` か `hostAliases`）も同じ変更に含む。Platform の minerva-dev が OOM で停止しており、実機の通しは Platform を起動してから
- [x] （同上。`DEV_STORAGE_CLUSTER=<kind クラスタ名>` で `stack.sh up`/`workload` が overlay を書く。`DEV_CLUSTER_NAME=<そのクラスタ> stack.sh storage` が SeaweedFS と NodePort 30833 を入れる。Kind の wl2 で SeaweedFS 起動と NodePort 到達（403）まで確認、`spike-storage-cluster/` は削除。Platform を起動しての Bucket 作成から PUT/GET の通しは未確認）dev のワークロードクラスタの `s3Endpoint` / `database.backup.endpointURL`（`stack-values/clusters/<cluster>/`）を Storage クラスタの向き先にする設定を、同オプションに含める
- [x] docs 更新（2026-12-05）: [cluster-topology-design.md](../architecture/cluster-topology-design.md)（Storage クラスタを追加の構成として）、[scalability-design.md](../architecture/scalability-design.md) 4.5、[multi-cluster-helm-implementation-todo.md](./multi-cluster-helm-implementation-todo.md)（スパイクの節から本 TODO への参照を整理） → cluster-topology（状態を更新）、scalability-design 4.5（分離の項を追加）。multi-cluster の spike の節は既に本 TODO・設計・移行設計への参照を持つため変更なし
- [x] e2e（2026-12-05）: `e2e/storage_cell_separation_test.go`。`default` セルを 1 つの SeaweedFS コンテナに向け、もう 1 つを未使用で置く。実の `BucketReconciler` で Bucket を作り、`status.cell=default`、資格情報の `s3_endpoint` がセルのもの、PUT/GET が通り、物理バケットは該当セルにだけあり、セルの資格情報は別の SeaweedFS で拒否される。Docker で GREEN（約 30 秒）
- [x] 本書のステータス更新（設計 → 実装済み）。D1〜D5 の決定を [ADR-0149](../adr/0149-dedicated-storage-cluster-traefik-server-tls-volumesnapshot-federation.md) に記録し、`docs/adr/README.md` の索引と設計書の状態行を更新（2026-12-05）

## Phase 5: 既存データの切り替え（本番データが入った後に分離する場合のみ）

[移行設計](../design/storage-cluster-separation-migration.md) §5 のスパイクと §4 の手順。リリース前は不要。

- [ ] S1: kind で `weed filer.sync` がクラスタをまたいで動くか。`.versions`・バケットの versioning/lifecycle 設定が新側で効くか。STS の自バケット制限が物理名のまま効くか
- [ ] S2: rclone で versioned バケットを移すと何が落ちるか（版数、`LastModified`、タグ、ACL）
- [ ] S3: 切り替えをまたぐ barman の PITR が新ストアから通るか
- [ ] S4: 同期速度と最終差分の窓（規模の目標 D7 が決まってから）
- [ ] 切り替え RUNBOOK（移行設計 §4 の手順 1〜7 を、実測値で埋める）
- [ ] 取りこぼしの検出: 切り替え後に、各サービスが書いている endpoint を列挙し、旧ストアの名前が残っていないことを確かめる手順（ツールを書かずに済むなら `kubectl` と `helm get values` の手順で）

## Phase 6a: セルの骨格（ADR-0148 Decision 8。Phase 0・1 の後）

設計は[設計書 8 章](../design/storage-cluster-separation-design.md)。登録するセルは `default` の 1 つだけで、セルが 1 つの環境は今と同じに動く。各項目は RED→GREEN で進める。

- [x] 決定 D8（`default` セルが無いときの起動時の挙動）、D9（Secret のキー名。`cmd/storage-admin`・`cmd/storage-controller` の設定項目を読んで決める）、D10（`status.cell` を公開 API に出す範囲）
- [x] `StorageCell` CRD（クラスタスコープ。`spec`: `s3Endpoint` / `stsEndpoint` / `publicS3Endpoint` / `state` / `weight` / `credentialsSecretRef`）。RED: 必須項目の欠落・不正な `state`・`weight` が 0 以下を CRD の検証が拒否する（envtest）。`make generate-crds`、chart の CRD への反映
- [x] 割り当ての純粋関数（`services/storage/cell_assign.go` の `AssignCell`）: RED（表駆動）: `Active` のみが候補、「割り当て済み数 ÷ 重み」最小を選ぶ、同点は名前順、候補なしはエラー、重み 0 のセルは選ばない
- [x] `status.cell` の変更拒否（CEL の transition rule）。RED（envtest）: 空 → `default` は許可、`default` → 別の値・空は拒否 → ルールは `BucketStatus` の構造体に置いた（`cell` に置くと、空にしたときフィールドごと消えて transition rule が評価されず、空への変更を拒否できないため）。`''` は書いていない
- [x] `BucketReconciler`: RED: セルを割り当ててから `EnsureBucket` を呼ぶ（`status.cell` の書き込みが SeaweedFS への作成より前。作成が失敗しても `status.cell` は残り、再試行で同じセルが使われる）。GREEN: Phase 0 の `status.cell = default` を、割り当て関数の結果に置き換える → 実装済み。割り当て先のセルが無いと `Ready=False`（`CellNotFound`）で再試行する。**`default` の `StorageCell` は chart の項目で描画するまで実環境に無いので、それまで実クラスタでは Bucket が進まない**
- [x] `BucketReconciler` の purge は `status.cell` のセルにだけ行う。RED: `status.cell` が空の Bucket は何も削除せずファイナライザを外す
- [x] セルごとのクライアントの層（`CellClients`）: `StorageCell` を watch し、Secret 参照から S3 管理クライアントと STS クライアントを作る。RED: セルの追加・削除・Secret の更新に追従する。存在しないセル名の取得は `CellNotFound`（Bucket を `Ready=False`）にする → `services/storage/cell_clients.go`。StorageCell は informer 付きの reader で毎回引き（変更は次の Get で反映）、Secret は非キャッシュの reader で 30 秒ごとに読み直す（鍵のローテーションに追従。クラスタ全体の Secret watch を避ける）。クライアントの組み立ては `CellClientBuilder` を呼び出し側から渡す（`seaweedfs` が `storage` を import しているため）。D9 のキー名は `s3-access-key` / `s3-secret-key`（controller）、`sts-access-key` / `sts-secret-key` / `sts-role-arn`（admin）。`ErrCellNotFound` を返す。**まだ誰も使っていない**。配線は次の項目
- [x] クライアントの利用側を `CellClients` 経由にする: `BucketReconciler.Backend`、`CredentialIssuer`（`GetStorageCredentials`）、使用量の計測（`usage.go`）、`GetBucketReadCredentials`。システムバケット（`system_bucket*.go`）は `default` 固定 → `BucketReconciler.Cells` / `UsageCollector` / `Service.WithCells`（資格情報の発行は Bucket のセルの STS）/ `NewDefaultCellSystemBucketService`（`default` を呼び出しごとに解決）に置き換えた。`Credentials.S3Endpoint` にセルの `publicS3Endpoint` を載せ、`WithPublicS3Endpoint` / `WithPlatformS3Endpoint` は廃止（次の項目の一部も実装済み）。`STORAGE_CONTROLLER_S3_*` と `STORAGE_ADMIN_STS_*` / `PUBLIC_S3_ENDPOINT` の環境変数は廃止し、`StorageCell` と Secret から作る（`cmd/*/cells.go`）。chart・dev・`.env.example` は次の chart の項目で `StorageCell` に切り替え済み。storage-admin は `StorageCell` を毎回 API から読む（informer 化は必要なら後で）
- [x] セルごとのタイムアウトとメトリクス（ラベル `cell`）。RED: 1 つのセルのクライアントが遅延・失敗しても、他のセルの Bucket の reconcile が進む（fake クライアント 2 つで確認。実機は 6b） → `services/storage/cell_call.go`。`BucketReconciler.CellCallTimeout`（既定 30 秒、呼び出しごと）と `CellMetrics`（`minerva.storage.cell.calls` / `minerva.storage.cell.call.duration`、属性 `cell`・`operation`・`result`）。controller に配線済み。使用量計測・storage-admin 側の呼び出しは未対応
- [x] `GetStorageCredentialsResponse.s3_endpoint` を、割り当て先セルの `publicS3Endpoint` にする。RED: `default` セルの `publicS3Endpoint` が返る → 実装済み（`TestGetStorageCredentials_returnsTheBucketsCellPublicEndpointAndUsesItsIssuer`）
- [x] 公開 API: D10 → **出さない**（2026-12-05 決定）。セルが 1 つの間は情報がなく、proto への追加は後からでも加法的。Phase 6b で複数セルにするときに、Operator API のみへ出すか決める
- [x] chart: `default` の `StorageCell` を Phase 1 の共通値から描画する → 新規 chart `deploy/helm/storage-cell`（決定: 専用 chart、Secret は運用者が用意して参照のみ。キーは D9 の 5 つ）。`storage-admin` / `storage-controller` の `s3.*`・`sts.*`・`publicS3Endpoint` と環境変数は削除。`workload-rbac` に `storagecells` の読み取りと、Secret 1 つを名前指定で get する Role（`storageCellSecret`）を追加。dev は `releases.tsv` に `storage-cell`、`stack.sh` が `storage-cell-default` Secret を作成、`storage.sh`（ホスト実行）は kubectl で `default` セルを登録（stack の release に置き換わる）。`chart_test.go` / `storage_cell_rbac_test.go` / stack-values のテストで確認。**実クラスタ（`make dev-stack-up`）は未確認**
- [ ] `make dev-stack-up` で同居の dev が従来どおり動く（Bucket 作成 → 資格情報 → PUT/GET、システムバケット、zot）。**一部確認（2026-12-05）**: `stack.sh up` と storage 2 サービスの redeploy で `default` の StorageCell が描画され、Bucket CR が `status.cell=default`・`Ready=True`（Provisioned）になり、削除（purge）も通った。**追加で確認（2026-12-05、同居の Kind）**: 新規 Project で storage を有効化し Bucket を作成 → `status.cell=default`・`Ready=True`、`buckets credentials`（read,write,delete）が発行され `s3Endpoint` は `default` セルの `publicS3Endpoint`（`http://s3.localtest.me:8000`）。**追加で確認（2026-12-05）**: 発行した資格情報（read,write,delete）でホストの Go クライアント（aws-sdk-go-v2、`s3Endpoint` の `http://s3.localtest.me:8000` 宛）から PUT・GET・DELETE が通った（GET は書いた内容と一致）。**システムバケットと zot も確認（2026-12-05）**: registry-admin が `default` セルに `sys-registry-blobs` を作り（ログ `system bucket ready`、SeaweedFS のバケット一覧にも出る）、zot は S3 の向き先 `seaweedfs-s3.paas-storage` で起動してエラーなし。SA（publisher ロール）の Bearer トークンで zot に blob と manifest を push し、blob・manifest とも GET できた。`sys-registry-blobs` は 128 → 480 バイトに増え、zot が S3 に書けている。確認後に SA・リポジトリ・サービス有効化は元に戻した。罠: Project で `registry` サービスを有効にしないとトークンの `actions` が空になり push が 401（`minerva projects services enable registry`）。blob の PUT は Location に `?` が無い場合 `?digest=` で付ける。**実 Build も確認（2026-12-05）**: `docker/welcome-to-docker` を BuildKit でビルドし、zot へ push 成功（digest つき）。`sys-build-logs` が `default` セルに作られ（SeaweedFS に 2952 バイト）、`builds logs` で build-admin 経由で読めた。罠: Environment の Namespace は最初のワークロード（Application）で作られるので、Build の前に Application を作る（`--kind worker`）。罠: wl2 を止めたまま Environment を削除すると、全クラスタへの削除通知が wl2 に届かず `internal error` になる（再試行で削除できた）。罠: 古いイメージのまま chart だけ更新すると storage-controller が `STORAGE_CONTROLLER_S3_ENDPOINT is required` で落ちるため、`stack.sh up` の後に `redeploy.sh storage-admin storage-controller` が要る。Kind 再起動後は `kind export kubeconfig` が要る（ホストのポートが変わる）。kind の 2 クラスタ分離（Phase 4）でも、`default` セルの向き先だけ変えて動く
- [x] ADR-0148 の Decision 8 の「今入れる」項目を実装済みに更新 → 実装状況を追記（セルごとのタイムアウト・メトリクスは未実装と明記。完了したら本項目の注記を更新）

## Phase 6b: 複数セルの運用（ADR-0148 の採用条件を満たしたときのみ）

条件: 容量計画（E0〜E6）を尽くしても R > C、または利用者が隔離のために Bucket を別の Storage に置きたい。**今は実装しない**。着手時に別 TODO に切り出す。

- [ ] 2 つ目以降のセルの登録手順（RUNBOOK）と、実機（kind 3 クラスタ）での確認: セルを 1 つ止めて、他のセルの Bucket が進む（Phase 6a のセル隔離の実機確認）
- [ ] セルごとの公開ホスト（`s3-<cell>.<domain>`）と証明書、Traefik の upstream
- [ ] `ReadOnly`（新規割り当てを止める）と `Draining` の挙動
- [ ] Bucket のセル間移動（コピーして切り替える。ADR-0148 Decision 2 の別操作）
- [ ] 容量を見る配置（偏りが出たとき。別 ADR）
- [ ] 使用量・メータリング・監査アーカイブ複製の複数セル対応の実機確認（Phase 0 の確認結果による）

## 未確認・注意

- 平文のクラスタ間通信はスパイクのみ。本番では Phase 2 の TLS が前提（SigV4 の鍵と STS の管理者鍵が経路を通る）。
- kind の Docker ネットワーク（`172.18.0.0/16`）は `egressDenyCIDRs`（`172.16.0.0/12`）の内にある。dev では ipBlock の変更が要り、本番の IP 計画によっては要らない。
- Traefik を更新すると dev の 8000/8001/4444 の port-forward が落ちる。切り替えの確認の前後で張り直す。
- Traefik の動的設定（file provider の watch）の反映は約 25 秒かかる。

## Vultr の窓での確認（2026-12-12）

- 分離構成で Build・zot・CNPG の WAL・システムバケットの書き込み、Storage クラスタの停止と復旧を確認した。停止中も既存の Bucket は `Ready=True` のままだった。
- `join` / `clusters remove` は Storage の公開アドレスを知らない（未修正）。
出典は [Vultr の窓の記録](./vultr-multicluster-test-env-implementation-todo.md)（2026-12-12）。
