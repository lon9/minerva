# Storage クラスタ分離: 設計

状態: 実装済み（2026-12-12 に Vultr の実 VM で分離構成と停止・復旧を確認。Phase 0〜4・6a。決定は [ADR-0149](../adr/0149-dedicated-storage-cluster-traefik-server-tls-volumesnapshot-federation.md)）。Platform の Pod から TLS 経由で入り口に届く通しと、複数セル・既存データの切り替え（Phase 5・6b）は未了。実装の順序とチェックリストは
[storage-cluster-separation-implementation-todo.md](../todo/storage-cluster-separation-implementation-todo.md)。

関連:
- スパイクの結果: [multi-cluster-helm-implementation-todo.md](../todo/multi-cluster-helm-implementation-todo.md)「Storage（SeaweedFS）を別クラスタに置くスパイク」
- 旧データの移行: [storage-cluster-separation-migration.md](./storage-cluster-separation-migration.md)
- 総量を増やす仕組み（セル化）: [ADR-0148](../adr/0148-storage-cells-assign-each-bucket-to-one-of-several-seaweedfs.md)
- クラスタ構成の全体: [cluster-topology-design.md](../architecture/cluster-topology-design.md)、スケール方針: [scalability-design.md](../architecture/scalability-design.md) 4.5

## 1. 目的と位置づけ

SeaweedFS（master・volume・filer）を、Platform クラスタとは別の K8s クラスタ（**Storage クラスタ**）に置けるようにする。目的は次の 2 つ。

1. **隔離**: データ面の負荷（大きな PUT/GET、ディスク逼迫、volume の再バランス）と障害を、コントロールプレーンから切り離す。
2. **独立したスケール**: ディスクと帯域を、Platform の Node と無関係に足せるようにする。

総量を 1 つの SeaweedFS を超えて増やすのは本書の範囲外で、[ADR-0148](../adr/0148-storage-cells-assign-each-bucket-to-one-of-several-seaweedfs.md)（セル化）が扱う。**分離はセルの置き場所の選択の 1 つ**（セル 1 つを別クラスタに置く）として、同じ仕組みに収まるように設計する。

### 構築者が選べる配置

構築者（運用者）は、Storage の置き場所を**デプロイ時に values で選ぶ**。どちらもサポートする構成で、アプリケーションのコード・API・利用者の見え方は同じ。

| | A. 同居（既定） | B. 専用 Storage クラスタ |
|---|---|---|
| SeaweedFS の置き場所 | Platform クラスタ（`paas-storage`） | 別の K8s クラスタ |
| 向く規模 | 小さく始める、開発、OSS の最小構成 | データ面の負荷・障害を切り離したい、ディスクを独立に足したい |
| 追加の資源 | なし | クラスタ 1 つ分（コントロールプレーンと SeaweedFS） |
| 選ぶ方法 | 既定のまま | 共通値 `storage.internalS3Endpoint` / `internalSTSEndpoint` を Storage クラスタの入り口に向ける（4.1）＋ Storage クラスタに SeaweedFS を入れる |
| 後から切り替え | A → B は可能（データがあれば[移行設計](./storage-cluster-separation-migration.md)の手順）。リリース前はデータが無いので移行不要 | B → A も同様 |
| 追加で要る運用 | なし | TLS・filer PVC のバックアップ・監視の渡し（4.2〜4.5） |

**この選択が成り立つのは Phase 1（共通値）の後。** それまでは、B は 10 か所超の values を手で揃える必要があり、構築者向けの選択肢とは言えない（TODO Phase 1）。

### 方針

- **既定は同居のまま。** 小さく始める利用者の資源を増やさない（同居は今の構成そのもの）。分離は values の切り替えで選べる構成とする。
- **Go の変更は最小。** スパイクで、S3・STS の接続先は全利用者が endpoint の設定値で持つため、コード変更なしで動くと確認した。本書の変更の中心は Helm と NetworkPolicy・運用である。
- **向き先の持ち方を 1 か所にする。** 今は 10 か所超の values に同じ endpoint が散らばる。切り替えで 1 か所でも取りこぼすと、書き込み先が割れる（片方のサービスだけ旧ストアに書く）ため、チャートの共通値から導く（4.1）。

## 2. 構成

```mermaid
flowchart LR
  subgraph P["Platform クラスタ"]
    sa["storage-admin"]
    sc["storage-controller"]
    users["zot / postgres / build-* / audit-admin<br/>orchestrator / backup-replicator"]
    ptr["Traefik<br/>(storage-s3 / workload-storage-s3)"]
  end
  subgraph S["Storage クラスタ"]
    str["入り口<br/>(TLS 終端 / S3・STS)"]
    sw["SeaweedFS<br/>master / volume / filer / S3"]
    mon["Prometheus<br/>(ディスク警告)"]
  end
  subgraph W["ワークロードクラスタ"]
    wl["Database WAL / ログ / 成果物"]
    env["env Namespace の Pod"]
  end
  user([CLI / SDK / Console])

  sa -- "STS AssumeRole" --> str
  sc -- "CreateBucket / policy" --> str
  users -- "S3" --> str
  user -- "資格情報の s3_endpoint" --> ptr
  wl -- "workload entryPoint" --> ptr
  ptr -- "upstream" --> str
  env -- "S3（資格情報つき）" --> str
  str --> sw
  mon -. "federation" .-> P
```

- **Storage クラスタは「ワークロードクラスタ」ではない。** テナントの Application・Build 等を載せず、project-admin のクラスタ一覧（fill-first の配置対象）にも登録しない。SeaweedFS と、その入り口・監視だけを載せる。
- **コントロールプレーンは Platform に残す。** `storage-admin` / `storage-controller` と Bucket CRD は Platform の k8s にあり、置き場所に依存しない（`workload-rbac` の storage 用 RBAC も同様）。Storage クラスタには Minerva の Go サービスを置かない。
- **公開名は変えない。** Traefik の公開ホスト（`s3.<domain>`）はそのままで、upstream だけを Storage クラスタに向ける。利用者（CLI・SDK・Console・ワークロード）には何も見えない。

## 3. 確認済みの事実（スパイク）

kind の 2 クラスタで確認した。詳細は上記スパイクの節。

| 項目 | 結果 |
|---|---|
| コード変更の要否 | 不要。`s3.endpoint`・`sts.endpoint`・Traefik の upstream の 3 か所を向け直すだけ |
| STS の分離 | 発行した資格情報は付与バケットのみ。別バケットは `AccessDenied`、read のみなら PUT/DELETE も拒否。セッション資格情報での `AssumeRole` のやり直しも拒否 |
| 管理者鍵・STS 署名鍵 | Platform と同じ `seaweedfs-s3` Secret を置けば、Platform 側の Secret を変えずに済み、発行済みの短期資格情報も有効のまま |
| システムバケット | `registry-admin` 再起動で Storage クラスタに `sys-registry-blobs` が作られ、zot の sidecar が資格情報を受けて書けた |
| ワークロード経路 | `workload-storage-s3` の upstream だけで着地先が変わる（約 25 秒で反映。2MB のハッシュ一致） |
| スループット | Traefik 経由で約 300MB × 3 を約 90MiB/s。filer は 1Gi 制限のまま再起動なし |
| env Namespace の egress | Storage クラスタの IP が `egressDenyCIDRs` の外なら、現状のポリシーのまま届く。内にあるなら `allow-egress-storage` を ipBlock にする変更が要る |

## 4. 設計

### 4.1 S3・STS の向き先を 1 か所から導く

**問題**: 向き先を持つ利用者は 10 か所超（`storage-controller`、`storage-admin`、Traefik の 2 つの upstream、`zot`、`postgres`、`orchestrator`、`build-admin`、`build-controller`、`audit-admin`、`backup-replicator`）。`build-admin` と `build-controller` には「`storagePlatformAdminAddr` と S3 endpoint が必ずセット」の検証があるが、他にはない。

**設計**: 親チャート（または stack の values）に共通値を置き、各サブチャートの endpoint の既定をそこから導く。

```yaml
storage:
  # 内部サービスが S3 / STS に届く向き先（Platform の Pod から見た名前）
  internalS3Endpoint: http://seaweedfs-s3.paas-storage.svc:8333      # 同居の既定
  internalSTSEndpoint: http://seaweedfs-s3.paas-storage.svc:8333
  # 利用者へ返す公開名（変えない）
  publicS3Endpoint: https://s3.minerva.example
```

- 各チャートの個別 endpoint は上書き用に残す（ワークロードクラスタ側は別の endpoint を使うため）。
- 分離時は `internalS3Endpoint` / `internalSTSEndpoint` を Storage クラスタの入り口に変える**1 回の変更**で足りる。
- この値は、ADR-0148 の `default` セルの定義の置き場所と同じ。後でセル化するとき、ここが `StorageCell` に移る。
- **決定（D5、2026-12-05）**: Helm の `global.storage.internalS3Endpoint` を各チャートのテンプレートが読む（チャートごとの `<chart>.s3Endpoint` ヘルパー。個別値があればそちらが勝つ）。親チャートがない構成なので、同じ values ファイルを全リリースに渡す形にする（dev は `stack-values/_global.yaml`）。STS は S3 と同じ入り口のため `internalSTSEndpoint` は分けず、`storage-admin` の `sts.endpoint` も同じ共通値から導く。Traefik の 2 つの upstream（`storage-s3`、`workload-storage-s3`）は `storageS3Upstream`（空なら共通値）の 1 つの値から置換するので、片方だけ旧ストアに残ることがない。`build-admin` / `build-controller` / `audit-admin` の endpoint は、機能が有効なとき（`storagePlatformAdminAddr` / `archiveJob.enabled`）だけ共通値を使う。ワークロードクラスタ側（`orchestrator` の `database.backup.endpointURL`、`clusters/<id>/` の `s3Endpoint`）は別系統で、各クラスタの values に残す。

### 4.2 Storage クラスタの入り口と TLS

スパイクは kind の NodePort で、**クラスタ間の通信は平文**だった。SigV4 は署名で改ざんを防ぐが、通信は暗号化しない。管理者鍵での `AssumeRole` や、テナントの PUT/GET の内容が経路上で読める。

**設計**:
- Storage クラスタの入り口は、LoadBalancer か Ingress（Traefik など）で **TLS 終端**する。Platform → Storage は内部 CA（または公開 CA）の証明書で検証する。
- 認証は SigV4 / STS に任せ、経路では**暗号化と到達性**だけを担保する（マルチクラスタの `workload entryPoint` と同じ考え方。ADR-0097）。mTLS で到達元を絞るかは決定事項（D2）。
- SeaweedFS の S3 は同じクラスタ内（Pod 間）のみ平文のまま。TLS は入り口で終端し、SeaweedFS に証明書を持たせない。
- master / filer の gRPC・管理ポート（9333 / 8888 / 18888 など）は**公開しない**。Storage クラスタの外に出すのは S3 の口だけ。

### 4.3 NetworkPolicy

別クラスタには namespace/Pod セレクタが効かない。

| 箇所 | 現状 | 分離時 |
|---|---|---|
| Storage クラスタの SeaweedFS | チャートの `networkPolicy`（namespace 指定の `s3ClientCIDRs` など） | 入り口の Pod からの 8333 のみ許可。LB / Ingress を使わずに Node 経由で届く構成では、Pod の無い Node 経由が SNAT で `world` identity になるため、Cilium の `fromEntities: world`（8333 のみ）が要る（スパイクで確認。本番は LB / Ingress 経由なので該当しない見込み） |
| env Namespace の `allow-egress-storage` | Namespace+Pod セレクタで SeaweedFS だけを許可（`services/orchestrator/environment_resources.go`） | Storage クラスタの IP が `egressDenyCIDRs` の外なら `allow-egress-internet` で届く（実測）。内にあるなら ipBlock（`/32`、公開ポート）へ。**この IP が拒否リストの内か外かを、values の検証で気づけるようにする** |
| `tenant-isolation-check` | `seaweedfs.paas-storage` を名前解決してプローブ | 別クラスタでは解決できない。プローブの対象を設定可能にし、Storage クラスタの入り口の名前にする |
| orchestrator `storagePodLabels` | 同居の SeaweedFS の Pod ラベル | 分離時は不要（上の egress と同じ）。値が残っていても害が無いことを確認する |

### 4.4 filer メタデータとバックアップ

- filer のメタデータは **同居（A）でも別クラスタ（B）でも leveldb に統一する**（2026-12-05 に決定）。配置で DB の種類を変えない。変えると、A↔B の切り替えのたびにメタデータの移行が加わる。
- Platform の CNPG には結ばない。Platform の Postgres に依存すると分離の意味（障害・負荷の切り離し）が薄れる。また、S3 の書き込みは 1 オブジェクトごとに 1 行になるため、チャートも Platform の primary の共有を避けるよう定めている（`deploy/helm/seaweedfs/values.yaml` の `filer.metadataStore`）。
- `filer.metadataStore.type=postgres`（専用の CNPG）は、filer を 2 Pod 以上にしたいときのスケール手段として、チャートに既にある。配置 A・B のどちらでも同じ条件で使え、本書の範囲では使わない（ADR-0148 のセル化・scalability-design 4.5）。
- filer は 1 Pod 固定で、**PVC が唯一の写し**。これは**配置 A でも B でも同じ**で、分離に固有の問題ではない。次のいずれかを、配置によらず置く（D3）:
  - CSI の VolumeSnapshot の定期取得（クラスタの機能に依存する）
  - `weed filer.meta.backup`（filer のメタデータを別の置き場所へ）
  - 別クラスタへの `filer.sync`（常時の複製。ADR-0137 のオフクラスタ複製と役割が重なるため、整理が要る）
- 分離すると、Storage クラスタ側で自前にこの手当てを持つ必要が生じる（Platform のバックアップ基盤に乗れない）点だけが増える。
- volume のデータは SeaweedFS のレプリケーション設定に従う。配置によらず同じ。

### 4.5 監視

- Storage クラスタ内に Prometheus（または Agent）を置き、volume server の `/metrics` とディスク警告ルール（`seaweedfs-disk-alerts.yml`）を評価する。
- Platform の可観測性には **federation か remote_write** で必要な系列だけ渡す（Platform が Storage クラスタの Pod を直接 scrape しない。D4）。
- ディスク逼迫は書き込みの停止に直結するので、**警告が Platform の通知基盤に届く**ことまで確認する（Storage クラスタ単独で黙って詰まらないように）。

### 4.6 障害時の振る舞い

設計上の原則（実機での確認は TODO Phase 3）:

- Storage クラスタが落ちると、S3 を使う機能（Bucket 操作、Database WAL、ログ、成果物、イメージの blob）が止まる。**コントロールプレーン（IAM、Project、Organization、Application の CRUD）は止まらない**ことを分離の効果とする。
- `storage-controller` は、Storage クラスタに届かないとき Bucket を `Ready=False`（理由つき）にして再試行する。他の controller の reconcile を止めない（ADR-0148 Decision 7 と同じ要件を、1 セルの段階から満たす）。
- CNPG の WAL アーカイブは再試行されるので、短い窓なら PVC に溜まるだけ。窓が長いと PVC が埋まる。**許容時間は PVC の容量と書き込み量で決まる**ので、目安を RUNBOOK に書く。

### 4.7 公開前に先に入れること

[ADR-0148](../adr/0148-storage-cells-assign-each-bucket-to-one-of-several-seaweedfs.md) Decision 9 のとおり、実装を待たず公開前に入れる。後から足すと CRD と API が壊れる。

1. `Bucket.status.cell` を足す（値は当面 `default` のみ）。現状の `BucketStatus` には無い（`apis/paas/v1beta1/bucket_types.go`）。
2. S3 の向き先を固定値で持つテナント向けクライアントを残さない。確認した範囲では CLI（`cli/pkg/storage/credentials.go`）と Console（`web/console/src/lib/storage-s3.ts`）は資格情報の `s3_endpoint` を使っており、固定値は無い。**SDK（`sdk/`）、サンプル（`minerva-samples`）、docs-portal の記述は未確認**（TODO Phase 0）。

## 5. 切り替え（既存データがある場合）

リリース前は移行が要らない（最初から分離した構成で入れればよい）。Platform の SeaweedFS に本番データが入った後で切り替えるときは、[移行設計](./storage-cluster-separation-migration.md)の手順に従う。本書で追加する要件:

- 4.1 の共通値により、切り替えの設定変更は 1 回に集約される（移行設計の手順 4）。
- 切り替え後に**取りこぼしが無い**ことを確かめる手順を用意する（TODO Phase 5）。各サービスが書いている endpoint を列挙し、旧ストアの名前が残っていないことを確認する。

## 6. 決めること（未決）

| # | 問い | 選択肢 | 決める時期 |
|---|---|---|---|
| D1 | Storage クラスタの入り口の方式 | LoadBalancer 直 / Traefik / Gateway API | Phase 2 の前 |
| D2 | クラスタ間の TLS | サーバー TLS のみ / mTLS（到達元を絞る） | Phase 2 の前 |
| D3 | filer PVC のバックアップ方式（配置 A・B 共通） | VolumeSnapshot / `filer.meta.backup` / `filer.sync` | Phase 3 の前 |
| D4 | 監視の渡し方 | federation / remote_write | Phase 3 の前 |
| D5 | 向き先の共通値の置き場所 | 親チャートの `global` / stack values / 各チャートの既定値の導出 | Phase 1 の最初 |
| D6 | Storage クラスタを fill-first の対象から外す方法 | **決定: クラスタ一覧（`clusters` テーブル）に登録しない。** 配置は登録済みクラスタだけを見るので種別フラグは要らない（`db/projectrepo` の既存テスト `CreateFillsFirstClusterBeforeNext`・`SkipsDrainingCluster` が登録済みのみを対象にする挙動を押さえている）。Phase 4 の dev 化でも `kube-clusters.tsv` に載せない | Phase 1 |
| D7 | 規模の目標（1 セルの上限、移行の窓の許容時間） | 規模計画待ち（[scalability-implementation-todo.md](../todo/scalability-implementation-todo.md)） | 移行が必要になる時 |

## 7. 範囲外

- 複数セルの運用（2 つ目以降のセルの登録、セルごとの公開ホスト、`Draining`、セル間の Bucket 移動、容量を見る配置）。[ADR-0148](../adr/0148-storage-cells-assign-each-bucket-to-one-of-several-seaweedfs.md) の採用条件を満たすまで実装しない。セルの**骨格**は 8 章で扱う。
- Registry（zot）の別クラスタ化。Platform に残す（cluster-topology-design.md 3.5）。PubSub（tenant NATS）の別クラスタ化は [tenant-nats-cluster-separation-design.md](./tenant-nats-cluster-separation-design.md)。
- Storage クラスタ自体の作成・自動スケール（ADR-0146/0147 はワークロードクラスタ向け）。当面は手動で立てる。

## 8. セルの骨格

[ADR-0148](../adr/0148-storage-cells-assign-each-bucket-to-one-of-several-seaweedfs.md) Decision 8（2026-12-05 改訂）に従い、セルの骨格を先に入れる。分離（本書 1〜6 章）は、骨格の上で「`default` セルを別クラスタに置く」ことになる。**登録するセルは `default` の 1 つだけ**で、セルが 1 つの環境は今と同じに動く。

### 8.1 範囲

| | 今入れる（骨格。TODO Phase 6a） | 条件を満たしたとき（TODO Phase 6b） |
|---|---|---|
| セルの定義 | `StorageCell` CRD、`default` セルの生成 | 2 つ目以降のセルの登録手順 |
| 割り当て | `Bucket.status.cell`、変更の拒否、割り当ての関数（N セル対応。純粋関数で単体テスト） | `ReadOnly` / `Draining` の運用、容量を見る配置 |
| 資格情報の向き先 | `s3_endpoint` = 割り当て先セルの公開 S3 | セルごとの公開ホスト（`s3-<cell>.<domain>`）と証明書 |
| クライアント | セルごとのクライアント・タイムアウト・メトリクス・鍵 | セルの増減を動的に反映 |
| 移動 | なし（拒否するだけ） | Bucket のセル間コピーと切り替え |

割り当てを N セル対応の関数として入れるのは、セルを足す日に割り当てのコードを書き直さないため。ただしチャートが登録するのは `default` だけなので、2 つ目のセルを実環境で動かす手順は 6b で確かめる。

### 8.2 `StorageCell`（提案）

クラスタスコープの CRD（Platform の k8s。Bucket CRD と同じ場所）。

```yaml
apiVersion: paas.minerva.dev/v1beta1   # 既存 CRD の group に合わせる
kind: StorageCell
metadata:
  name: default
spec:
  s3Endpoint: http://seaweedfs-s3.paas-storage.svc:8333      # storage-controller・内部サービス用
  stsEndpoint: http://seaweedfs-s3.paas-storage.svc:8333     # storage-admin 用
  publicS3Endpoint: https://s3.minerva.example               # 利用者へ返す
  state: Active            # Active | ReadOnly | Draining（骨格では Active と ReadOnly のみ使う）
  weight: 1                # 割り当て比（既定 1）
  credentialsSecretRef: { name: seaweedfs-s3, namespace: paas-storage }
```

- `s3Endpoint` / `stsEndpoint` / `publicS3Endpoint` は 4.1 の共通値から導く。`default` セルは**チャートが描画する**（共通値が `default` セルの定義の置き場所になる）。
- `credentialsSecretRef` の Secret に、セルの管理者鍵（storage-controller の Bucket 操作）と STS 用の資格情報・ロール ARN（storage-admin の `AssumeRole`）を持つ。現在 `STORAGE_ADMIN_STS_*` などの環境変数で渡している値の移し先。**Secret のキー名は `cmd/storage-admin`・`cmd/storage-controller` の設定を見て決める**（TODO Phase 6a）。
- Secret の値は CRD に書かない（参照のみ）。セルごとに別の鍵にする（ADR-0148 Decision 7。漏洩と障害の影響をセルに閉じる）。
- `status` は持たない（割り当て数は Bucket の一覧から数える）。セルへの到達性の状態を見せるかは 6b で決める。

### 8.3 割り当てと `status.cell`

- **割り当ては `storage-controller` の reconcile の最初で行う。** `status.cell` が空なら、`Active` のセルから「割り当て済み Bucket 数 ÷ 重み」が最小のもの（同点は名前順）を選び、**SeaweedFS にバケットを作る前に** `status.cell` を書き込む。作成の後に書くと、作成後に落ちたとき再試行で別のセルが選ばれ、旧セルにバケットが孤児として残る。
- 割り当て済み数は、Bucket のキャッシュ（controller-runtime のクライアント）から数える。同時に作られる Bucket 同士は数に反映されないことがあるが、偏りは小さく、重みは目安なので許容する（厳密な均等は目的にしない）。
- **`status.cell` の変更は拒否する。** 一度値が入ったら変えられない、を CRD の CEL（`x-kubernetes-validations` の transition rule）で表す。空から値への変更は許し、値から別の値・空は拒否する。**CEL に `''` を書かない**（gofmt がコメント内の `''` を書き換え、CRD 再生成が壊れる。`size(oldSelf) == 0` を使う）。
- 物理バケットの削除（purge）は `status.cell` のセルに対してだけ行う。`status.cell` が空の Bucket は、作成の前に落ちているので何も削除しない。
- `Bucket.spec` には `cell` を置かない（利用者がセルを選べない）。選べるようにするかは 6b の需要次第。

### 8.4 セルごとのクライアント

`storage-controller` と `storage-admin` が、セル名からクライアントを引く層を持つ（`CellClients` のような名前。置き場所は `services/storage`）。

| 呼び出し | 今 | 骨格後 |
|---|---|---|
| Bucket の作成・versioning・削除（`BucketReconciler.Backend`） | 単一の S3 管理クライアント | `status.cell` のセルのクライアント |
| STS の `AssumeRole`（`CredentialIssuer`） | 単一 | `status.cell` のセル |
| 使用量の計測（`usage.go` の `BucketUsage`） | 単一 | Bucket ごとにセルを引く |
| 監査アーカイブ複製の読み取り資格情報（`GetBucketReadCredentials`） | 単一 | `s3_endpoint` がセルを指す。複製側が固定値を持たないか確認（TODO Phase 0） |
| システムバケット（`sys-*`） | 単一 | `default` セル固定（Decision 6） |

- クライアントは `StorageCell` を watch して作る。**1 つのセルの障害・遅延が他のセルの reconcile を止めない**ことを要件とする。セルごとにタイムアウトとメトリクス（ラベル `cell`）を持ち、検証はセルを 1 つ止めて他が進むこと（6b で複数セルを立てて確認）。
- `default` セルが無い、または到達できないときの `storage-controller` の起動の扱いは未決（D8）。案: `default` セルが無ければ Bucket を `Ready=False`（理由 `CellNotFound`）にして再試行し、プロセスは起動する。

### 8.5 利用者への向き先

- `GetStorageCredentialsResponse.s3_endpoint` に、Bucket の割り当て先セルの `publicS3Endpoint` を入れる（現状は `storage-admin` の `publicS3Endpoint` 設定値）。`default` セルでは、今の値と同じ。
- 公開ホストをセルごとに分けて Traefik の upstream を引く運用は 6b。骨格では `default` の 1 ホストのまま。

### 8.6 決めること（セル固有）

| # | 問い | 案 |
|---|---|---|
| D8 | `default` セルが無い、または到達できないときの起動時の挙動 | プロセスは起動し、Bucket を `Ready=False`（`CellNotFound`）にする |
| D9 | セルの Secret のキー名 | `cmd/storage-admin`・`cmd/storage-controller` の既存の設定項目に合わせる |
| D10 | `status.cell` を公開 API（proto・CLI の出力）に出すか | 出す（運用者が Bucket の置き場所を知る手段が無いと障害の切り分けができない）。利用者向けの API で出すか、Operator 向けだけにするかは決める |
| D11 | 使用量・メータリング・監査アーカイブ複製のセル対応 | Phase 0 の確認結果による |
