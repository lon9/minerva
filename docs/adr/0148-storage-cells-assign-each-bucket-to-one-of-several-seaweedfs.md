# ADR-0148: Storageはセル（SeaweedFS 1式）を増やして水平に伸ばし、Bucketは作成時に1つのセルへ割り当てて動かさない

**Date**: 2026-12-05
**Status**: accepted
**Deciders**: lon9

## Context

Storage Serviceは、1つのSeaweedFS（master・volume・filer）の前に`storage-controller`と`storage-admin`を置く構成である（[ADR-0061](0061-storage-service-self-hosted-seaweedfs.md)〜[ADR-0066](0066-storage-service-assumes-role-with-own-credentials-not-webidentity.md)）。Bucketは独立したProjectスコープのCRD（[ADR-0072](0072-bucket-as-independent-project-scoped-crd-decoupled-from-environment.md)）で、システムバケットは各サービスが`StoragePlatformAdminService`で作る（[ADR-0092](0092-system-buckets-created-via-storage-platform-rpc-namespaced-by-caller.md)）。

容量の計画（[scalability-implementation-todo.md](../todo/scalability-implementation-todo.md) 5章）は、必要量R がPostgresストアの実測上限C を超えたときの手段として「KVストアへの移行か、Storageを複数のSeaweedFSに分ける『セル』化」を挙げるだけで、設計は無い。一方で、OSS公開後の利用者は同居で小さく始め、のちに大きくする需要が見込まれる。

2026-12-05のスパイク（[multi-cluster-helm-implementation-todo.md](../todo/multi-cluster-helm-implementation-todo.md)「Storage（SeaweedFS）を別クラスタに置くスパイク」）で、次を確認した。
- StorageをPlatformと別のクラスタに置く構成は、設定値の変更だけで動く（STS・バケット作成・Traefik経由のS3・システムバケットのRPC・ワークロード側の経路）。
- 向き先を変えただけでは旧データは新しい側に見えない（旧データの移行は[別設計](../design/storage-cluster-separation-migration.md)）。
- テナント向けの`GetStorageCredentialsResponse`は、すでに`s3_endpoint`を返す。クライアントは資格情報と一緒に向き先を受け取れる。

「置き場所を移す」分離は隔離のための手段であり、総量を増やすには「置き場所を増やす」仕組みが別に要る。

## Decision

1. **セルを導入する。** セルは、SeaweedFS 1式と、そのS3・STSの口の組である。置き場所（同じクラスタか別クラスタか）は問わない。
2. **Bucketは作成時に1つのセルへ割り当て、以後動かさない。** 割り当て先は`Bucket.status.cell`に記録し、変更を拒否する。セル間の移動は割り当ての変更ではなく、別操作（コピーして切り替える。単位がBucket1つなので小さい）として扱い、この決定の範囲外とする。
3. **セルは`StorageCell`（クラスタスコープのCRD、Platformのk8s）で登録する。** 持つ項目は、S3の内部向き先（`storage-controller`用）、STSの向き先、利用者へ返す公開S3の向き先、状態（`Active` / `ReadOnly` / `Draining`）、重み、管理者資格情報のSecret参照。チャートの既存の`s3.endpoint`・`sts.endpoint`・`publicS3Endpoint`は`default`セルの定義になる。セルが1つの環境は、今の構成と同じに動く。
4. **割り当ては単純にする。** `Active`のセルから、割り当て済みBucket数÷重みが最小のものを選ぶ。容量や負荷を見る配置は、必要が出てから足す。`ReadOnly`にすると新規の割り当てが止まる。
5. **利用者への向き先は資格情報の`s3_endpoint`で返す。** 値はそのBucketのセルの公開S3の向き先である。CLI・SDK・Console・docsは、S3の向き先を固定値で持たず、この値を使う。公開ホストはセルごとに分ける（例: `s3-<cell>.<domain>`）。単一のホストでBucketからセルを引くゲートウェイは置かない。
6. **システムバケット（`sys-*`）は`default`セル固定とする。** 内部の利用者（zot、Postgres、build、audit、backup-replicator）の向き先は単一のまま変えない。システム用のセルを分ける需要が出たら別のADRで扱う。
7. **`storage-controller`と`storage-admin`はセルごとにS3・STSの口を持つ。** STSの署名鍵と管理者鍵はセルごとに別にする（鍵の漏洩・障害の影響をセルに閉じる）。1つのセルの障害・遅延が他のセルのBucketのreconcileを止めてはならない（セルごとにクライアント・タイムアウト・メトリクスを持つ）。
8. **骨格は先に入れ、複数セルの運用は採用条件を満たしたときに入れる。**（2026-12-05改訂。当初は「採用条件を満たすまで実装しない」としたが、リリース前はCRD・API・資格情報の契約を壊して直せる最後の期間であり、骨格を後から足す費用のほうが大きいと判断した。）
   - **今入れる（骨格）**: `StorageCell` CRDと`default`セルの生成（Decision 3）、`Bucket.status.cell`と変更の拒否（Decision 2）、割り当て（Decision 4。登録が`default`1つなら常に`default`）、資格情報の`s3_endpoint`がセルの公開S3を返すこと（Decision 5）、セルごとのクライアント・タイムアウト・メトリクス・鍵（Decision 7）、システムバケットの`default`固定（Decision 6）。チャートが登録するセルは`default`のみで、セルが1つの環境は今の構成と同じに動く。
   - **実装状況（2026-12-05）**: 上の「今入れる」のうち、`StorageCell` CRDと`default`セルのチャート描画（`deploy/helm/storage-cell`）、`status.cell`とその変更拒否、割り当て、セルごとのクライアントと鍵（Secret参照）、`s3_endpoint`、システムバケットの`default`固定は実装済み。`storage-controller`の呼び出しごとのタイムアウトとメトリクス（ラベル`cell`）も実装済み（使用量計測・`storage-admin`側は未対応）。
   - **条件を満たしたときに入れる（複数セルの運用）**: 2つ目以降のセルの登録手順、セルごとの公開ホストと証明書（Decision 5）、`Draining`の挙動、Bucketのセル間移動、容量を見る配置。次のいずれかのときに着手する。
     - 容量計画（E0〜E6）で、filerの複数台化・Postgresストア・データを寄せる案（E5）を尽くしても R > C となる。
     - 利用者が、隔離または障害範囲の限定のために、Bucketを別のStorage（別クラスタを含む）に置きたい。
   - 詳細設計は[storage-cluster-separation-design.md](../design/storage-cluster-separation-design.md) 8章、実装は[TODO](../todo/storage-cluster-separation-implementation-todo.md) Phase 6a/6b。
9. **公開前に入れておくこと（実装とは別に、先に決める）。**
   - `Bucket.status.cell`を持たせる。値は当面`default`のみ。公開後にCRDとAPIを壊さずに足すのは難しい。
   - S3の向き先を固定値で持つクライアントを残さない（テナント向けのCLI・SDK・Console・サンプル）。内部サービスの向き先は対象外。

## Alternatives Considered

### Alternative 1: 分離（置き場所の移動）だけを用意する
- **Pros**: 実装が要らない（手順書だけ。[移行設計](../design/storage-cluster-separation-migration.md)）。同居から別クラスタへ移れる。
- **Cons**: 総量は増えない。移すたびに全データのコピーと書き込み停止が要る。
- **Why not**: 隔離には足りるが、容量の需要には応えない。ただしセル化は分離を含むので、置き換えではなく、小さな需要にはこちらで足りる（本ADRはその先を決める）。

### Alternative 2: filerの複数台化・Postgresストア・分散KV（TiKVなど）で1つのSeaweedFSを伸ばす
- **Pros**: 利用者から見える変更がない。SeaweedFSの標準の機能で済む。
- **Cons**: 1つの障害範囲が大きくなる。KVは運用する部品が増える。上限は構成の限界で決まる。
- **Why not**: 排他ではなく、先に試す手段である（E1〜E6）。尽くしても足りないときの水平分割として本ADRを置く。

### Alternative 3: 単一のS3ホストの前にゲートウェイを置き、Bucketからセルを引いて転送する
- **Pros**: クライアントは向き先を1つ知っていればよい。
- **Cons**: すべてのS3リクエストの経路に、Bucketとセルの対応を引く部品が入る。SigV4はホストを署名に含み、パス形式ではBucketがパスにあるため、転送の際の整合に注意が要る。性能と可用性の依存先が増える。
- **Why not**: すでに`s3_endpoint`で向き先を返せるので、ゲートウェイは不要。

### Alternative 4: Project単位でセルに割り当てる
- **Pros**: 1つのProjectのBucketが同じセルに集まり、障害の影響を読みやすい。
- **Cons**: Projectの大きさに偏り、1つの大きなProjectが1セルを占めうる。BucketはProjectスコープの独立したCRD（ADR-0072）で、割り当てをProjectに持たせると単位がずれる。
- **Why not**: Bucket単位のほうが割り当てと移動の粒度が細かい。

## Consequences

### Positive
- 総量を、既存データを動かさずにセルの追加で増やせる。容量計画の単位がセルになり、1セルの上限を測れば足し算できる。
- 障害の範囲がセルに閉じる。
- 分離（別クラスタに置く）はセルの置き場所の選択に含まれ、同じ仕組みで足りる。
- セルが1つなら今の構成と同じ。小さく始める利用者の資源は増えない。

### Negative
- セルを増やすほどSeaweedFS（master・volume・filer）が増え、運用と資源の負担が増える。
- セルごとの鍵（管理者鍵・STS署名鍵）と公開ホスト・証明書の管理が増える。
- 既存のBucketの再配置は別操作（コピー）で、自動のリバランスは無い。

### Risks
- **クライアントが向き先を固定値で持つと、セルを足したときに壊れる。** 公開前に固定値を残さない（Decision 9）。
- **使用量・メータリング・監査アーカイブの複製（backup-replicatorの`GetBucketReadCredentials`）がセルを意識していない。** 実装時に、各々が資格情報の`s3_endpoint`を使うか、セルごとに集計するかを確認する。現時点では未検証。
- **1つのセルが落ちたとき、`storage-controller`が全体で詰まる。** セルごとのクライアント・タイムアウトで閉じる（Decision 7）。実装時に、セルを1つ止めて他が進むことを確かめる。
- **割り当てが偏る。** 重みと件数だけでは容量を見ない。偏りが出たら、容量を見る配置を別のADRで足す。
