# Storage Service 設計（`storage-admin` / `storage-controller`）

[control-plane-architecture.md](../architecture/control-plane-architecture.md) 8章のStorage Serviceの詳細設計をまとめる。テナント向けの管理型オブジェクトストレージ（自前ホストのSeaweedFS）で、**Application/Build/Release/Environmentから独立して単体で利用できる**（[ADR-0072](../adr/0072-bucket-as-independent-project-scoped-crd-decoupled-from-environment.md)）。Bucketは他のCaaS系リソースと同じく**CRDが正（[ADR-0003](../adr/0003-crd-based-state-management.md)）**のモデルで表現する。

実装済み（進捗は[storage-service-implementation-todo.md](../todo/storage-service-implementation-todo.md)を正とする）。2026-09-28に[ADR-0061](../adr/0061-storage-service-self-hosted-seaweedfs.md)〜[ADR-0066](../adr/0066-storage-service-assumes-role-with-own-credentials-not-webidentity.md)・[ADR-0068](../adr/0068-environment-deletion-via-hook-with-grace-period-bucket-purge.md)で設計し、2026-09-29にStorage ServiceをEnvironmentから独立させ、Bucketを独立したProjectスコープのCRDに改めた（ADR-0072、[ADR-0065](../adr/0065-bucket-creation-owned-by-environment-reconciler-versioning-for-overwrite-protection.md) Decision 1を置き換え）。同日、本設計をApplication実行基盤の設計書から独立した文書に分離した。実装可能な単位への分解は[storage-service-implementation-todo.md](../todo/storage-service-implementation-todo.md)を参照。

## 1. スコープ方針

| 対象 | 扱い |
|---|---|
| Bucketの作成・参照・ポリシー管理・論理削除/復元 | 本設計の対象。`Bucket` CRDへの薄い翻訳層（`storage-admin`）と、実体をreconcileする`storage-controller` |
| SeaweedFSのバックエンド運用 | 本設計の対象（`deploy/helm/seaweedfs/`）。方式は[ADR-0061](../adr/0061-storage-service-self-hosted-seaweedfs.md) |
| WorkloadIdentityBindingを持つ呼び出し元への一時資格情報ブローカー（`GetStorageCredentials`） | 本設計の対象。IAM側のWorkload Identity federation（[ADR-0063](../adr/0063-workload-identity-federation-consolidated-in-iam.md)）の実装に依存する |
| 内部システムバケット（Container Registryのblob、Buildログ、監査ログアーカイブ） | 本設計の対象。テナントの`Bucket` CRDとは別に、プラットフォームが用意する。利用側の設計は各文書を参照 |
| Application/Build/Release/Environment | **依存しない**。これらがStorage Serviceの利用者になる側（[application-execution-design.md](./application-execution-design.md)） |
| 外部（他社クラウド）オブジェクトストレージへの認証情報 | **スコープ外**。プラットフォーム提供のStorage Serviceは解決済みだが、テナントが真に外部のオブジェクトストレージを指定するケース（[control-plane-architecture.md](../architecture/control-plane-architecture.md) §10）は別問題として残る |
| Metering/Billing、バケット単位のストレージクォータ強制 | **スコープ外** |

## 2. サービス構成（プロセス分離）

| プロセス | 責務 |
|---|---|
| `storage-admin`（`services/storage`） | Bucketの作成・参照・ポリシー管理・論理削除/復元（`Bucket` CRDへの書き込みのみでSeaweedFSには触れない。[ADR-0072](../adr/0072-bucket-as-independent-project-scoped-crd-decoupled-from-environment.md)）、WorkloadIdentityBindingを持つ呼び出し元へのSeaweedFS一時資格情報ブローカー（`GetStorageCredentials`、自身のSTS資格情報で`AssumeRole`する。[ADR-0066](../adr/0066-storage-service-assumes-role-with-own-credentials-not-webidentity.md)）。詳細は[ADR-0061](../adr/0061-storage-service-self-hosted-seaweedfs.md)・[ADR-0063](../adr/0063-workload-identity-federation-consolidated-in-iam.md) |
| `storage-controller`（`services/storage`の別プロセス、`cmd/storage-controller`、controller-runtime） | `Bucket` CRD（3章）をwatchし、SeaweedFSへのバケット作成（バージョニング有効化込み）・ポリシー適用・猶予期間後のパージを行う。Orchestratorには置かない（ADR-0072） |

gRPC層（`storage-admin`）とreconcile層（`storage-controller`）を分けるのは、`build-admin`/`build-controller`・IAM Admin/Authz・Audit Admin/Writerと同じ理由（gRPC CRUD層とreconcileという性質の異なる処理を分ける）による。

## 3. Bucket CRD（Namespace-scoped、Projectごとの専用Namespace）

`paas.dev/v1beta1`グループ。

```yaml
apiVersion: paas.dev/v1beta1
kind: Bucket
metadata:
  name: <bucket_name>                 # テナント指定。DNS-1123ラベル。Namespace内一意 = Project内一意
  namespace: proj-<project_id>-storage
  labels: {paas.dev/project-id: <project_id>}
  finalizers: [paas.dev/bucket-purge]
spec:
  projectID: string
  deletionRequestedAt: timestamp      # 論理削除。未設定なら有効
  environmentRef: string              # 任意。利用先を示すメタデータのみ。ライフサイクルには影響しない
status:
  physicalName: string                # SeaweedFS上の実バケット名 = bkt-<metadata.uid>
  versioningEnabled: bool
  conditions: [{type: Ready, status, reason, message}]
```

- **Namespaceは`storage-admin`が初回のCreateBucket時にidempotentに作る**（`proj-<project_id>-storage`、49文字）。Environment用の`env-<environment_id>`とは別のNamespaceで、Project単位のRBAC・ResourceQuota・一覧の絞り込みの境界になる。作成時に`ResourceQuota`（`bucket-quota`）も作り、Projectあたりのバケット数を既定50に制限する（`count/buckets.paas.dev`、`STORAGE_ADMIN_MAX_BUCKETS_PER_PROJECT`で変更、ADR-0072）。論理削除中のBucketもパージまで数え、超過した`CreateBucket`は`RESOURCE_EXHAUSTED`を返す
- **Environmentとの関係は`environmentRef`（任意メタデータ）のみ**。Environmentを作ってもバケットは付かず、Environmentを消してもバケットは残る。ApplicationからBucketを使うには、Project管理者が`storage.data.*`のRoleBindingとWorkloadIdentityBindingを明示的に作る（4章）。「Environment + Bucket + RoleBinding」をまとめて作りたい需要はCLI/Consoleのテンプレートで補う
- **削除は論理削除**: `DeleteBucket`は`deletionRequestedAt`をセットするのみ。`storage-controller`が既定7日経過後にCRDを削除し、finalizerでSeaweedFS上のバケットをパージする。猶予期間内は`RestoreBucket`で取り消せる。`DeleteProject`では`OnProjectDeleted`フックで全バケットに論理削除をかける（ADR-0072 Decision 4）
- **バージョニングは必須**: `storage-controller`が常に有効化し、無効化するAPIは提供しない（[ADR-0065](../adr/0065-bucket-creation-owned-by-environment-reconciler-versioning-for-overwrite-protection.md) Decision 2）
- **`Ready`はセルの疎通も反映する**（2026-12-12）: 作成済みのBucketは自分ではreconcileされないので、`storage-controller`はセルごとに1分に1回だけS3の疎通を確かめ（`ListBuckets`）、応答の有無が変わったセルのBucketをreconcileし直す。`Ready`を決めるのはreconcileの呼び出し（作成・バージョニング）で、セルが止まっていれば`Ready=False`（`BackendFailure`）、戻れば`Ready=True`になる。呼び出し数はBucket数ではなくセル数に比例する（停止と復旧の時だけ、そのセルのBucket数の呼び出しと、Bucketごとの失敗通知が出る）。応答しないセルのBucketのreconcileは、呼び出しの打ち切り（30秒）まで並行数を1つ占めるので、chartは`reconcileConcurrency.bucket`の既定を8にする。全件に反映するまでの時間はBucket数に比例する

```mermaid
flowchart LR
    bkt["Bucket CRD<br/>(proj-&lt;project_id&gt;-storage)"] -->|storage-controller| bucket[("Bucket実体<br/>(SeaweedFS)")]
    env["Environment CRD<br/>(Application実行基盤)"] -.->|environmentRef(任意、メタデータのみ)| bkt
    app["デプロイ済みApplication"] -->|Projected ServiceAccountToken| wi["IAM<br/>ExchangeWorkloadIdentityToken"]
    wi -->|Minerva access token| sts["storage-admin<br/>GetStorageCredentials"]
    sts -->|一時資格情報| bucket
```

## 4. 認可

| 権限キー | 対象操作 |
|---|---|
| `storage.buckets.read` | GetBucket, ListBuckets（[ADR-0061](../adr/0061-storage-service-self-hosted-seaweedfs.md)）。応答は`Bucket` CRDの読み取りから組み立てる（ADR-0072） |
| `storage.buckets.create` | CreateBucket（Environmentとは独立に作成できる。ADR-0072） |
| `storage.buckets.update` | UpdateBucket（`labels`だけ。[ADR-0130](../adr/0130-declarative-apply-with-names-field-mask-updates-and-etag.md)決定16）, RestoreBucket |
| `storage.buckets.delete` | DeleteBucket（論理削除。既定7日の猶予期間後にパージ。ADR-0072） |
| `storage.data.read` | GetStorageCredentials（読み取り専用スコープ） |
| `storage.data.write` | GetStorageCredentials（書き込みスコープ）。削除・上書き権限は含めない（[ADR-0051](../adr/0051-audit-archive-uses-storage-write-role-not-dedicated-permission.md) Decision 3）。上書き不可の担保はバケットのバージョニングで行う（S3の`PutObject`は新バージョンを作るのみで既存データは保持される。ADR-0065） |
| `storage.data.delete` | GetStorageCredentials（バージョンの完全削除を含む削除スコープ） |
| `storage.objects.read` | GetObject、ListObjects。`storage.data.read`も要る（[ADR-0167](../adr/0167-small-objects-are-read-and-written-through-the-storage-service-for-agents.md)） |
| `storage.objects.write` | PutObject。`storage.data.write`も要る（同上） |

Storage Serviceは`pkg/authz`クライアントを持ち、既存サービスと同じくNode Agent経由UDS優先・フォールバック直接gRPC（[ADR-0012](../adr/0012-fail-closed-authz-with-node-agent-fallback.md)）のパターンをそのまま再利用する。permission catalogへの登録は既存の`AllPermissionKeys`パターンを踏襲する。ADR-0051 Decision 2の通り、`storage.data.write`のみを含む書き込み専用の事前定義ロールを`PredefinedRoleSpecs`として登録する（Audit Log Serviceのアーカイブ書き込みがこのロールを使う）。

Environmentは権限スコープを持たない既存決定（[project-service-design.md](./project-service-design.md) 1章）を踏襲し、Project権限で一律判定する。

**資格情報ブローカー（Workload Identity）**: デプロイ済みApplicationからのデータアクセスは、静的な資格情報ではなく、OrchestratorがApplicationごとに自動生成するK8s ServiceAccountのProjected TokenをIAMの`ExchangeWorkloadIdentityToken`（仮称）で短命なMinerva access tokenへ交換する方式を既定とする（交換の詳細は[application-execution-design.md](./application-execution-design.md) 6章・[ADR-0063](../adr/0063-workload-identity-federation-consolidated-in-iam.md)・[ADR-0067](../adr/0067-workload-identity-token-exchange-via-hydra-jwt-bearer-grant.md)）。その先でStorage Serviceがブローカーとなり、Minerva access tokenでの`CheckPermission`の後、**Storage Service自身のSTS資格情報**でSeaweedFSの`AssumeRole`を呼んで一時資格情報を発行する（アプリ側・SeaweedFS側のいずれもMinerva/K8sのトークンを直接検証しない。[ADR-0066](../adr/0066-storage-service-assumes-role-with-own-credentials-not-webidentity.md)）。セッションポリシーは、リクエストされた`Bucket`（呼び出し元と同一Projectのもの）と許可された操作（read/write/delete）に限定する（ADR-0072 Decision 6）。権限の紐付けは、サービス自身による自己申告ではなく、通常のRoleBindingと同じくProject管理者が明示的に行う。

**オブジェクトを誰でも読める状態にはできない**: 発行する資格情報は、ACLを `private` だけ送れる（SeaweedFS 4.49以降は、ACLを付けたアップロードに `s3:PutObjectAcl` が要り、zotのように必ず `private` を付けるクライアントがあるため）。`public-read` などは拒否する。multipartアップロードのACLはSeaweedFSがこの確認を通さないので、バケットを用意する時にBlock Public Accessの4項目を有効にし、公開のACLを拒否、無視する。

## 5. データストア

`storage-admin`は独自Postgresを持たない。Bucketメタデータの情報源は`Bucket` CRD（3章）とし、`storage-admin`はステートレスにK8s API経由で読み書きする（ADR-0072）。WorkloadIdentityBinding・認証バインディング（ADR-0063）はIAM Service自身のPostgresに持ち、Storage Serviceは独自に持たない。

## 6. 横断的関心事との接続

- **監査ログ**: CUD操作は既存の`pkg/auditlog`（[ADR-0048](../adr/0048-audit-log-ingest-without-broker.md)）でaudit-writerへ送信する
- **通知**: 既存の`pkg/platformevents`（[ADR-0053](../adr/0053-notification-ingest-without-broker.md)）で送信する。送るイベントと送らないイベントは6.1節
- **Observability**: 既存のgRPCインターセプタ（[observability-design.md](./observability-design.md)）をそのまま適用する
- **サービス有効化（[ADR-0030](../adr/0030-project-service-enablement.md)）**: ワークロード機能として`OPT_IN`（Projectごとに`EnableService`で有効化する）。依存するサービスはなく、`depends_on`は空（[ADR-0076](../adr/0076-service-enablement-policy-core-always-on-workload-opt-in.md)・[ADR-0075](../adr/0075-service-lifecycle-declaration-in-service-operator-contract.md)）。レジストリのblobやBuildログの内部システムバケットはプラットフォーム全体のもので、Projectごとの有効化とは無関係
- **Project削除**: Project Serviceの非同期カスケード（[ADR-0074](../adr/0074-project-lifecycle-soft-delete-and-async-cascade.md)）から、猶予期間の満了後に`OnProjectDeleted(project_id)`を受ける。冪等で、`DONE / IN_PROGRESS / FAILED`を返す。そのProjectの全`Bucket`を、猶予期間を経ているため**即時パージ**する（個別の`DeleteBucket`の7日猶予は適用しない）

### 6.1 通知イベント

発行元は`storage-admin`のみ（`source_service="storage"`、監査ログと同じ名前）。Notification Serviceは`event_type`の中央カタログを持たず、何をどのscopeで送るかは送信元の責任（[notification-service-design.md](./notification-service-design.md) 3.3節）なので、ここで決める。通知の目的は「人に知らせて行動を促す」ことで、証跡は監査ログが担う。両者の使い分けは、通知は**チームの他のメンバーが知っておくべき状態変化**に絞る。

**送るイベント**（いずれも`PROJECT` scope、`project_id`付き。`pkg/platformevents.Event`）

| event_type | 契機 | severity | payload | 狙い |
|---|---|---|---|---|
| `bucket.delete_requested` | `DeleteBucket`成功（論理削除の開始） | `WARNING` | `{"name"}`（バケットは`name`が識別子で別IDを持たない） | 猶予期間内なら`RestoreBucket`で取り消せる。削除の事実を他のメンバーが知らないままデータが消えるのを防ぐ |
| `bucket.restored` | `RestoreBucket`成功 | `INFO` | `{"name"}` | 上の`delete_requested`が取り消されたことを伝える（前の通知を読んだ人が慌てないため） |

- `name`は呼び出し元が決める文字列なので、`services/project`/`services/organization`と同じく長さ上限（256バイト）で切り、JSONエンコードして入れる（上限超過のイベントは`platformevents`が再送せず捨てるため）
- 通知の送信失敗・キュー溢れはRPCの結果を変えない（`Recorder.Record`は非ブロッキング・非失敗）。`WithNotificationRecorder`が無い、またはnilなら何も送らない
- 発行は`DeleteBucket`/`RestoreBucket`が成功を返す直前。`Bucket` CRDの更新が失敗した場合は送らない

**送らないイベントと理由**

- `bucket.created`: 日常的な操作で、受信者に求める行動が無い。Project作成・Organization作成と違い、作成者本人以外の可視性が低リスク。監査ログで足りる（必要になれば追加するだけで契約は変わらない）
- `GetStorageCredentials`/`GetSystemBucketCredentials`の発行: 高頻度で、1件ずつ人に知らせる価値が無い。監査ログのみ（秘密は記録しない）
- パージ完了（猶予期間満了後の実削除）・プロビジョニング失敗: どちらも`storage-controller`側で起きる。controllerは信頼済みSAの資格情報と`platformevents`の送信者を持たない別プロセスなので、送るにはcontrollerへの配線（Hydraクライアント・ingest audience）が新たに要る。通知の価値に見合うか分からないため、実際に「消えたことに気づけなかった」という需要が出るまで見送る（`delete_requested`で事前に知らせているため、最悪ケースの情報欠落は小さい）。猶予期間の長さもcontrollerの設定（`STORAGE_CONTROLLER_DELETION_GRACE_PERIOD`）で、storage-adminは知らないため、`purge_after`のような時刻はpayloadに入れない
- `OnProjectDeleted`によるバケットの一括パージ: Projectの削除開始・取り消しは`project.delete_requested`/`project.undeleted`（[ADR-0074](../adr/0074-project-lifecycle-soft-delete-and-async-cascade.md) addendum c）が既に知らせる。重複させない
- 内部システムバケット（`sys-*`）: 利用者の操作ではなく、受信するProjectも存在しない

**宛先と権限**: `PROJECT` scopeのfan-outは`storage.notifications.receive`（[ADR-0054](../adr/0054-notification-scope-and-permission-gated-fanout.md) Decision 2の固定命名規約）で絞る。**tier=writer**で登録する。理由: 受信して意味があるのは、取り消し（`RestoreBucket`は`storage.buckets.update`）できる人だけで、readerまで流すと「見えても何もできない」通知になる。`project.notifications.receive`はtier=reader、`iam.notifications.receive`はtier=adminで、各サービスが「行動できる人」に合わせて選んでいる（IAMの前例）。このキーは`AllPermissionKeys`には入れず（どのRPCも`requirePermission`に渡さないため、`services/project`・`services/iam/admin`と同じ）、`PermissionSpecs`だけに加えてカタログ（`DescribeCatalog`）で伝える。notification-workerのRoleBinding読み取りは、`CreateProject`時に自己申告で付与済みの`iam.security.reviewer`（[ADR-0055](../adr/0055-notification-fanout-role-binding-instead-of-platform-admin-bypass.md)）をそのまま使うので、Storage側の追加配線は要らない。

**設定**: `STORAGE_ADMIN_NOTIFICATION_WORKER_ADDR`（空なら送らない）・`STORAGE_ADMIN_NOTIFICATION_SOURCE_SERVICE`（既定`storage`）。Hydra資格情報は監査ログと共用の`STORAGE_ADMIN_HYDRA_*`。送信元のSAには、ingest専用audienceが付与済みであること（notification-worker用audienceは`trustedSystemServiceIngestAudiences`で全trusted SAに付与される）。

## 7. リポジトリ構成への追加

```
/proto/paas/storage/         # (新規) ADR-0061
/apis/paas/v1beta1/         # Bucket CRD Go型（kubebuilderマーカー付き。他CRDとパッケージを共有）
/services/storage/           # storage-admin と bucket_reconciler
/cmd/
  storage-admin/
  storage-controller/        # ADR-0072。Bucket CRDのreconcile
/deploy/helm/seaweedfs/           # ADR-0061。バックエンド
```

## 8. 他サービスとの関係

- **Container Registry**: zotのblobバックエンドとして、Storage Serviceの内部システムバケットを使う（[container-registry-design.md](./container-registry-design.md)）。Storage Serviceはレジストリを知らない
- **Application実行基盤**: BuildログはStorage Serviceの内部システムバケットへ、`build-controller`が退避する（[application-execution-design.md](./application-execution-design.md) 3.3節）。Build CRDの`tarballObjectRef`はこのStorage Service上のオブジェクトを指す。EnvironmentReconcilerはバケットに関与しない
- **Audit Log Service**: アーカイブ層の書き込みが`storage.data.write`のみの事前定義ロールを使う（[ADR-0044](../adr/0044-audit-log-storage-strategy.md)/ADR-0051、[audit-log-implementation-todo.md](../todo/audit-log-implementation-todo.md) Phase 7）

## 9. 未決定・要検討事項

### 引き続きスコープ外（意図的に保留）

- **外部（他社クラウド）オブジェクトストレージへの認証情報**: 1章の通り
- **バケットポリシー（`UpdateBucketPolicy`）は提供しない**（2026-10-03決定）: 認可はIAMのRBAC（`storage.data.*`）とSTSのセッションポリシーに一本化し、バケット側に二重の認可モデルを持たない。Object Lock・バージョニング・保持期間などのバケットの設定は、需要が出た時点で個別のspecフィールドとRPCとして設計する。
- **公開配信（ホスティング）は将来検討**: バケットは非公開のまま、配信用のコンポーネントが自前の資格情報で読み、ドメイン・TLS・Traefik経由で配信する案を第一候補とする（匿名読み取りのフラグを`Bucket`に足す案は、バケット全体が公開されTraefikを経由しないため第二候補）。設計時にADRを起こす。

### 解決済み

- ~~Bucketの実体と作成主体~~: **[ADR-0072](../adr/0072-bucket-as-independent-project-scoped-crd-decoupled-from-environment.md)で解決（2026-09-29、ADR-0065 Decision 1を置き換え）**。独立CRD、`storage-admin`がCUD、`storage-controller`がreconcile、独自Postgresなし
- ~~上書き不可の担保~~: **[ADR-0065](../adr/0065-bucket-creation-owned-by-environment-reconciler-versioning-for-overwrite-protection.md)で解決**。SeaweedFSのバケットバージョニングで担保する（Object Lockは導入しない）
- ~~SeaweedFS STSの呼び出し方式とスコープ~~: **[ADR-0066](../adr/0066-storage-service-assumes-role-with-own-credentials-not-webidentity.md)で解決**。Storage Service自身のSTS資格情報で`AssumeRole`する（`AssumeRoleWithWebIdentity`は既知のSDK互換性バグがあり使わない）
- ~~Environment削除時のバケットの後始末~~: **ADR-0072で解決**。バケットはEnvironmentと独立で、`DeleteBucket`の論理削除＋既定7日後パージ、`DeleteProject`は`OnProjectDeleted`フック
- ~~サービス有効化の適用~~: **ADR-0076で置き換え**。`OPT_IN`のワークロード機能とする（6章）
