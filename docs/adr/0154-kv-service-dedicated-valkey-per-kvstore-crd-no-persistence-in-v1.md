# ADR-0154: KV Serviceは、`KVStore` CRDごとに専用のValkeyインスタンスを立てる。v1は永続化とHAを持たない（`persistence`はNONEのみ）

**Date**: 2026-12-06
**Status**: accepted
**Deciders**: lon9, Claude

## Context

テナント向けのデータ系サービスは、Database（Postgres、[ADR-0116](./0116-database-service-cloudnativepg-dedicated-postgres-per-database-crd.md)）、Storage（S3）、PubSub（NATS）の3つである。セッション、レート制限、計算結果の一時保存に使うKVストアが無く、アプリは自前でRedis互換のサーバーをApplicationとして立てるしかない。

- ADR-0116は、Redis・MySQL・MongoDBなどを対象外にしている（Decision 1）。Databaseの機能（バックアップ、PITR、メジャーアップグレード、SQLのロール、拡張）はKVストアに合わない。
- プラットフォーム自身がValkeyを使っている（iam-authz・iam-adminの権限キャッシュ。Platformの単一Deployment、永続化なし、`allkeys-lru`、`maxmemory 256mb`。[scalability-design.md](../architecture/scalability-design.md) 4.3）。これはテナントとは別の用途で、共用してはならない。
- 状態はCRDでワークロードクラスタに置き（[ADR-0003](./0003-crd-based-state-management.md)）、テナントはK8s APIを触らず、コントロールプレーンのAPIだけを使う。テナントのPodはgVisor必須・NetworkPolicy既定拒否（[ADR-0081](./0081-tenant-runtime-pod-isolation-gvisor-pss-networkpolicy-quota.md)）。
- **名前を`cache`にしない。** 他のクラウドは、永続化を同じリソースのティア・設定として足すもの（GCP Memorystore、Azure Cache for Redis）と、耐久性が要る用途を別サービスにするもの（AWSのElastiCacheとMemoryDB）に分かれる。いずれにせよ、将来永続化を足す余地を名前が塞がないほうがよい。pre-releaseの今は改名が安く、リリース後は権限キー・CRD・CLI・SDKが固定される。エンジン名（`valkey`）も、エンジンを替える余地を塞ぐため避ける。Herokuの`Key-Value Store`に倣い、中立な`kv`にする。
- **Valkeyを永続化DBとして使うことの限界**: AOF `everysec`は障害時に約1秒分を失い、レプリカへの複製は非同期でフェイルオーバーで確認済みの書き込みが消えうる。データ全量がメモリに載る必要があり、RDB・AOFの書き換え時のforkでメモリが一時的に膨らむ。したがって永続化を足しても「ベストエフォートの耐久性」であり、正本のデータにはDatabaseを使う。
- 技術選定の基準は「使用リソースを最小化してコスパを最大化する」こと。リポジトリはPrivateだが、将来OSS化する意向がある（ライセンスの扱いやすさが効く）。

## Decision

1. **エンジンはValkeyのみ**（BSD-3、Linux Foundation配下）。Redis（7.4以降はRSALv2/SSPL。8.xでAGPLv3も選べる）は、ネットワーク越しにサービス提供する構成でのライセンスの説明コストが高いため採らない。Redis互換プロトコルなので、利用者のクライアントはそのまま使える。バージョンはプラットフォームが選んで固定し、`KVStore`の仕様には持たない（v1）。
2. **1 `KVStore` = 1つの専用Valkeyインスタンス。** 共有のValkeyにテナントごとのACLとキー接頭辞を切る方式は採らない（Alternative 1）。プラットフォーム自身のValkeyは、テナントに使わせない。
3. **新しいサービス`kv`（`services/kv`、`cmd/kv-admin`）を作る。** Databaseと同じ型で、役割を分ける。
   - `kv-admin`（Platform）は、Postgresを持たない。gRPC（`KVService`）、認可、クォータ、`KVStore` CRDの読み書きだけを担う。Project Serviceの`cluster_id`から引いたワークロードクラスタへ書く。
   - `orchestrator`の`KVStoreReconciler`（各ワークロードクラスタ）が、`KVStore` CRDからValkeyの`Deployment`（replicas 1、`Recreate`）・`Service`・接続用`Secret`・NetworkPolicyを生成して収束させる。新しいcontrollerプロセスは増やさない（`DatabaseReconciler`・`FunctionReconciler`と同じ置き方）。
4. **Valkey用のOperatorは導入しない。** 単一インスタンス・永続化なしの`Deployment`は、`KVStoreReconciler`が直接作るほうが、Operatorを運用するより小さい。HAや永続化が要件に上がった時点で再評価する（Alternative 3）。
5. **`KVStore` CRD。** Environment NamespaceのNamespace-scopedリソースで、`Database` CRDと同じ作法にする（`paas.dev/project-id`・`paas.dev/environment-id`・`paas.dev/kv-id`のラベル、`spec.name`は不変、`etag`は`resourceVersion`）。
   - `spec`は、`name`、`displayName`、`plan`、`evictionPolicy`、`persistence`、`suspended`。`persistence`は列挙型で、v1の許可値は`NONE`のみ（既定も`NONE`）。値の追加（RDB・AOFなど）は別のADRで決める。値を足しても既存のAPIを壊さないよう、v1から持たせる。
   - `status`は、`phase`（`Provisioning`／`Ready`／`Updating`／`Stopped`／`Failed`／`Deleting`）、`endpoint`、`conditions`。
   - `evictionPolicy`は、`allkeys-lru`（既定）、`volatile-lru`、`noeviction`から選ぶ。
6. **サイズは固定のプランから選ぶ。** プランは`maxmemory`と、それに余白を足したPodのメモリlimit・CPUの組で表す。CPU・メモリの自由指定はしない。値は次のとおりで、スパイク（C1）で`nano`・`small`・`medium`を実測し、満杯でも`maxmemory`の約1.1倍に収まりOOMしないことを確認した（[結果](../spikes/kv-service-spike-results.md)）。

   | プラン | `maxmemory` | Pod メモリ limit |
   |---|---|---|
   | `kv.nano` | 64MB | 128Mi |
   | `kv.small` | 256MB | 384Mi |
   | `kv.medium` | 1GB | 1.5Gi |

   プランの変更はPodの作り直しを伴うため、`persistence`が`NONE`の間は内容が失われる（Decision 7）。プラン名は永続性と無関係な名前にし、永続化は将来プランとは別の軸として足す。
7. **v1は永続化とHAを持たない（`persistence: NONE`）。** RDB・AOFは無効（`--save ""`、`appendonly no`）、レプリカなし。Podの再起動、ノードの移動、停止、プラン変更で、内容は失われる。バックアップ・復元・PITRもない。永続的なKVとして使う用途は、v1の対象外である。「停止すると空になる」「削除保護なし」「復元なし」などの挙動は、`persistence`が`NONE`のときの挙動として定める。永続化を足す場合も、同じリソースの`persistence`の値として足し、保証は「ベストエフォート」と明記する（上のContext）。
8. **停止（`suspended`）を提供する。** replicasを0にする。`persistence`が`NONE`の間、再開後は空の状態で始まる。Databaseと違い、休止してもデータは残らない。
9. **利用者にコマンド上の管理権限を渡さない。** `default`ユーザーを無効にし、パスワード付きのACLユーザー`app`を1つ渡す。`app`は、`@admin`（`CONFIG`、`DEBUG`、`SHUTDOWN`、`REPLICAOF`、`ACL`など）と`MODULE`を禁止する。`FLUSHALL`は自分のKVStoreだけが対象なので許す。実測（C3）では、`CONFIG`・`SHUTDOWN`・`REPLICAOF`・`ACL`・`BGSAVE`・`CLIENT LIST`・`MODULE`が`NOPERM`、`INFO`・`KEYS`・`FLUSHALL`は許可された（`@dangerous`を丸ごと禁止すると`INFO`を使うクライアントが壊れるため`-@admin`にとどめる）。`DEBUG`は起動既定で拒否される。パスワードのローテーションは`ACL LOAD`が要るため、Podの再起動方式にする。`maxmemory`・`maxclients`・`evictionPolicy`などの設定は、プランから導いて固定し、実行時に変えさせない。
10. **接続はNetworkPolicyとパスワードとTLSで守る。** NetworkPolicyは既定拒否で、同じEnvironment内のPodからのingressだけを許す。Environmentを跨ぐ通信は許可しない。パスワードは必須。TLSも必須にする方針とし、証明書は`kv-admin`がKVStoreごとのCAとサーバー証明書を発行して接続Secretで配る（cert-managerは使わない）。スパイク（C2）で、Go・Node・Pythonから接続でき、TLSによる増加はp99で0.1ms未満・スループットで約25%と確認した。
11. **資格情報の取り扱いは`Database`と同じにする。**
    - `GetConnectionInfo`は、host・port・CA・接続URI（パスワードなし）を返す。
    - `ReadKVCredentials`は、パスワードを含む接続URIを返す。専用の権限を要し、呼び出しごとに監査する。
    - `RotateKVCredentials`は、パスワードを再生成する。
    - Applicationへの注入は、`ConfigRevision`の値の出どころに`kv_ref{kv_id, key}`を足す（`database_ref`と同じ。値はAPI・DB・CRD specに入らず、`secretKeyRef`でPodの環境変数に展開される）。[ADR-0153](./0153-secret-service-postgres-secretbox-versioned-secrets-read-via-workload-identity.md)でConfigのSecret値の扱いを変えても、この参照方式はそのまま使える。
12. **権限・クォータ・ライフサイクル。**
    - 権限は、`kv.create`、`kv.get`、`kv.list`、`kv.update`、`kv.stop`、`kv.start`、`kv.delete`、`kv.credentials.read`、`kv.credentials.rotate`。`PermissionSpecs`と`DescribeCatalog`で登録し（[ADR-0029](./0029-permission-tier-and-pull-based-catalog-registration.md)）、ライフサイクルは`OPT_IN`にする（[ADR-0075](./0075-service-lifecycle-declaration-in-service-operator-contract.md)）。
    - クォータは、全Project共通の静的上限（KVStore数・合計`maxmemory`）に加えて、クラスタの容量に`ReserveQuota`（ADR-0097、種別`kv`）を載せる。重みはプランの`maxmemory`で付ける。
    - `KVStore` CRDはEnvironment Namespaceの中にあるため、Environment・Projectの削除（[ADR-0068](./0068-environment-deletion-via-hook-with-grace-period-bucket-purge.md)、[ADR-0074](./0074-project-lifecycle-soft-delete-and-async-cascade.md)）で消える。永続データがないので、バケットのような別の後始末は要らない。`ReserveQuota`の返却は、Databaseと同じ経路を使う（設計文書で確認する）。
13. **PodにgVisorを使わない。** Valkeyのイメージはプラットフォームが選び、テナントのコードを含まない。隔離はNetworkPolicy、PSS restricted、専用Namespace、リソースlimitで行う（ADR-0116 Decision 7と同じ判断）。KVは遅延に敏感なので差をスパイクC4で測った（2026-12-06、Kind）。gVisorはスループットが約1/7、p50が約4〜5倍になり、この判断を支持する。
14. **このADRの対象外**（需要が出てから別のADRで決める）: レプリカ・HA（Sentinel・Cluster）、`persistence`の`NONE`以外の値（永続化）、バックアップ、クラスタ外からの接続、複数のデータベース番号、モジュール、利用量の詳細メトリクス（`used_memory`・ヒット率）の公開、共有プラン。

## Alternatives Considered

### Alternative 1: 共有のValkeyに、テナントごとのACLとキー接頭辞を切る
- **Pros**: 1テナントあたりのリソースが最小。Pod数がテナント数に比例しない。
- **Cons**: コマンドの実行が単一スレッドで、1テナントの重い処理が全員の遅延に直結する。`maxmemory`と`evictionPolicy`が全体で1つなので、あるテナントの書き込みが別のテナントのキーを追い出す。テナントごとのメモリ上限を保証できず、Quota・Meteringに載せにくい。データベース番号は隔離にならない。
- **Why not**: 隔離と、テナントごとの上限を保証できない。省リソースは、小さな既定値と停止で達成する（Decision 6、8）。「小さく壊れてもよい」層としての共有プランは、需要が出てから足す余地を残す（Decision 14）。

### Alternative 2: `DatabaseService`のエンジンとして`VALKEY`を足す
- **Pros**: 新しいサービスが要らず、CRD・認可・クォータをそのまま使える。
- **Cons**: Databaseの機能の大半（バックアップ、PITR、メジャーアップグレード、SQLのロール、拡張）が、Valkeyには当てはまらない。権限・クォータ・ライフサイクル（`OPT_IN`）が1つのサービスに混ざり、片方だけを有効にできない。
- **Why not**: APIの形が違う。サービスは分けつつ、`KVStoreReconciler`は`DatabaseReconciler`の補助を再利用できる。

### Alternative 3: Valkey/RedisのOperatorを導入する（OpsTree redis-operator、Spotahome redis-operator、Valkey公式のHelm chartなど）
- **Pros**: Sentinel・Clusterを使ったHAと、設定のライフサイクルを任せられる。
- **Cons**: 各プロジェクトの保守状況とValkey対応は、一次情報で確認していない。Operatorの運用が増え、単一インスタンスで足りるv1には過剰である。
- **Why not**: v1はHAと永続化を持たないため、`Deployment`で足りる。HAを入れる段階で、Operatorを再評価する。

### Alternative 4: RedisまたはDragonfly、Memcached
- **Pros**: Redisはクライアントの互換性が最も高い。Dragonflyはマルチスレッドで高性能。Memcachedは軽量。
- **Cons**: Redisは、ネットワーク越しにサービス提供する構成でのライセンスの扱い（RSALv2/SSPL、AGPLv3）が重い。DragonflyはBSLで、OSS化に向かない。Memcachedは機能が少なく（TTLとKVのみ）、Redis互換の需要に応えられない。
- **Why not**: ライセンスと互換性で、Valkeyが最も扱いやすい。

### Alternative 5: 永続化とレプリカをv1から持つ
- **Pros**: 再起動でも内容が残り、永続的なKVとしても使える。
- **Cons**: PVC、バックアップ、フェイルオーバーの設計が要り、Databaseとの境界が曖昧になる。Podが増え、省リソース方針に反する。
- **Why not**: 揮発する用途（セッション、レート制限）に必要な機能ではなく、v1の範囲が膨らむ。ただし将来の余地は残す。`persistence`フィールドをv1から持たせ（許可値は`NONE`のみ）、値の追加は別のADRで決める。正本のデータは、永続化を足した後もDatabaseを使う。

### Alternative 6: 名前を`Cache`（`cache`）にする
- **Pros**: v1の挙動（内容が消える）を名前が正確に表す。ElastiCache・Azure Cache for Redisと同じ呼び名で分かりやすい。
- **Cons**: 将来`persistence`を足すと、名前と挙動が食い違う。リリース後は権限キー・CRD・CLI・SDKが固定され、改名できない。
- **Why not**: 永続化を同じリソースのオプションとして足す余地を、名前で塞がない。v1の「消える」性質は、名前ではなく`persistence: NONE`、プランの説明、操作時の確認で利用者に伝える。

## Consequences

### Positive
- テナント間で、CPU・メモリ・eviction・コマンドの実行が干渉しない。テナントごとの上限が保証され、Quota・Meteringにそのまま載る。
- 新しい常駐コンポーネントがなく、`kv-admin`（状態を持たない）と、orchestrator内の`KVStoreReconciler`だけで済む。1インスタンスの待機コストは小さなプランで数十MBに収まる見込み（スパイクで実測する）。
- `Database`と同じ作法（CRD、`Reconciler`、プラン、`database_ref`相当の注入、権限）で、利用者・運用者・実装者の学習コストが低い。

### Negative
- テナント数に比例して、Podが増える。多数の小さなKVStoreュでは、Pod単位のオーバーヘッド（イメージ、ネットワーク、スケジューリング）が支配的になる。
- `persistence`が`NONE`の間、再起動・停止・プラン変更で内容が消える。利用者は、キャッシュが消える前提で書く必要がある（ドキュメントで明記する）。
- 新しいサービスが増え、認可・クォータ・Console・CLI・SDK・ドキュメントの更新が要る。

### Risks
- **Pod数の増加**: 数万のKVStoreを作られると、ワークロードクラスタのPod数・IP・ノードのメモリが先に尽きる。`ReserveQuota`で容量を守り、停止を使ってもらう。Pod数が支配的になったら、共有プラン（Alternative 1）を再検討する。
- **コマンドの禁止漏れ**: ACLのカテゴリで`@admin`を禁止しても、Valkeyのバージョンアップで新しいコマンドが入る。Valkeyのバージョンを上げるたびに、禁止リストを検証するテストを走らせる。
- **接続情報の漏えい**: パスワードの平文は`ReadKVCredentials`だけで返し、呼び出しごとに監査する。ログ・トレースには出さない。
- **TLSの費用**: TLSを必須にすると、小さなプランでCPUと遅延が増える可能性がある。スパイクの結果によっては、Decision 10を「TLSは任意、既定は有効」に見直す。
- **gVisorを使わない判断**: Valkeyのイメージはプラットフォームが選ぶため、テナントのコードは載らない。ただし、Valkey自身の脆弱性（RCE）を突かれたときの影響は、PSSとNetworkPolicyで抑える。
