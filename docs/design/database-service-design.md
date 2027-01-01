# Database Service 設計（`database-admin`）

[control-plane-architecture.md](../architecture/control-plane-architecture.md)のテナント向けマネージドデータベースの詳細設計。決定は次のADR（いずれもaccepted。Phase 0の実測は[database-service-spike-results.md](../spikes/database-service-spike-results.md)）。

- [ADR-0116](../adr/0116-database-service-cloudnativepg-dedicated-postgres-per-database-crd.md): CloudNativePGで、Databaseごとに専用Postgresを`Database` CRDから実体化
- [ADR-0117](../adr/0117-database-connection-in-cluster-only-with-secret-reference-and-credentials-permission.md): 接続はv1ではクラスタ内のみ。資格情報はSecret参照で注入
- [ADR-0118](../adr/0118-database-backup-pitr-via-barman-cloud-plugin-to-storage-system-bucket.md): Barman Cloud PluginでPITR、復元は常に新しいDatabase

実装状況（2026-10-17）: Phase 2（`database-admin`: CRUD・停止/再開・認可・クォータ・監査・Operator向けAPI）まで実装済み。通知、接続情報・資格情報（Phase 3）、バックアップ・復元（Phase 4）以降は未着手。実装計画は[database-service-implementation-todo.md](../todo/database-service-implementation-todo.md)。

## 1. スコープ方針

| 対象 | 扱い |
|---|---|
| PostgreSQLインスタンスのCRUD（プラン・ストレージ・HA・削除保護） | 本設計の対象 |
| 停止・再開（hibernation） | 本設計の対象（v1） |
| 日次ベースバックアップ＋WALアーカイブ、PITR（新Databaseとして復元） | 本設計の対象（ADR-0118） |
| 接続情報の提供、Application/Functionへの資格情報注入、パスワードローテーション | 本設計の対象（ADR-0117） |
| クォータ（Database数・合計ストレージ・HA数） | 本設計の対象。全Project共通の静的上限（per-Projectの設定はプラン・課金の要件が出るまで持たない）。`database-admin`が自分で強制する（既定10個・500GB・HA 3個）。別に、クラスタの容量には`ReserveQuota`（種別`database`、`db.nano`＝1単位、プランのメモリ比×instancesで重み付け: small=4・medium=16・HAは3倍）を載せる |
| 利用量メトリクス（ストレージ使用量・接続数） | 本設計の対象。課金は対象外（[ADR-0087](../adr/0087-supply-chain-scan-sbom-and-usage-signals-without-metering-service.md)） |
| クラスタ外からの接続（ローカルpsql等） | **スコープ外（Phase 6で別ADR）**。経路はSNIパススルーのスパイクが要る |
| コネクションプーラ（PgBouncer） | **未決（9章）**。Functionの急なスケールアウトに必要だが、Podが1つ増える |
| MySQL・Redis・MongoDB等 | **スコープ外**（Postgresのみ） |
| 共有Postgres上の論理DBプラン | **スコープ外**（ADR-0116 Alternative 1。Pod数が支配的になったら再検討） |
| リードレプリカ（読み取り専用エンドポイント）、クロスリージョン複製 | **スコープ外**（HAは同一クラスタ内の同期レプリカのみ） |
| superuser・任意拡張・`postgresql.conf`の自由指定 | **スコープ外**（許可リストの拡張のみ、パラメータはプランから導く） |
| メジャーバージョンの自動アップグレード | **スコープ外**（利用者が指示した時のみ。CNPGのin-place、ダウンタイムあり） |

## 2. サービス構成

| プロセス | 置き場所 | 責務 |
|---|---|---|
| `database-admin`（`services/database`） | Platform | gRPC（`DatabaseService`）、認可、クォータ、`Database` CRDの書き込み・読み取り、`ServiceOperatorService`、`DatabasePlatformAdminService`。**Postgresを持たない**（状態の正はCRD、ADR-0003） |
| `orchestrator`の`DatabaseReconciler` | 各ワークロードクラスタ | `Database` CRD → CNPG `Cluster` / `Pooler`（任意）/ `ScheduledBackup` / NetworkPolicy を生成・収束。statusの更新 |
| CloudNativePG operator | 各ワークロードクラスタ | `Cluster`からPostgres Pod・PVC・Service・証明書・Secretを作る。HA・フェイルオーバー・バックアップ |
| Barman Cloud Plugin | 各ワークロードクラスタ | WAL/ベースバックアップのS3転送（ADR-0118） |

```mermaid
flowchart LR
    user["利用者 / CLI / Console"] -->|"gRPC (Traefik: ForwardAuth)"| admin["database-admin"]
    admin -->|"CheckPermission"| iam["IAM Authz"]
    admin -->|"Database CRD (cluster_id解決)"| k8s["ワークロードクラスタ apiserver"]
    k8s --> recon["orchestrator<br/>DatabaseReconciler"]
    recon -->|"Cluster / NetworkPolicy"| cnpg["CNPG operator"]
    cnpg --> pg[("Postgres Pod(s)<br/>+ PVC")]
    pg -->|"WAL / base backup"| s3["Storage Service<br/>sys-database-backups"]
    app["Application / Function<br/>(同一Environment)"] -->|"5432 TLS<br/>secretKeyRef"| pg
```

置き場所は`FunctionReconciler`と同じ（新しいcontrollerプロセスを増やさない）。`database-admin`はPlatformに1組。Projectの`cluster_id`から書き込み先クラスタを引く処理は、既存の「Projectからクラスタを引く」1か所の関数を使う（ADR-0097）。

## 3. `Database` CRD

Environment Namespaceに置くNamespace-scopedリソース（`apis/paas/v1beta1/database_types.go`）。

```yaml
metadata:
  name: db-xxxxxxxxxx         # 生成したID
  labels:                     # Application等と同じ作法。specには持たない
    paas.dev/project-id: <uuid>
    paas.dev/environment-id: <uuid>
    paas.dev/database-id: db-xxxxxxxxxx
spec:
  name: orders-db             # Environment内で一意。DNS-1035ラベル、40文字以内、不変（ADR-0130）
  displayName: Orders         # 人向けの表示名。一意でなくてよい（省略時はnameと同じ）
  engine: Postgres            # v1はPostgresのみ
  version: "17"               # メジャーバージョン。16/17/18/19。イメージは`<版>-standard-trixie`。前進のみ
  plan: db.small              # 固定プラン
  storageGB: 20               # 拡張のみ可
  highAvailability: false     # true=3インスタンス
  suspended: false            # true=hibernation
  deletionProtection: true    # 省略時true。falseは明示的に送る
  extensions: [vector]        # 任意。プラットフォームが有効にする拡張。追加だけでき、外せない
  restoreFrom:                # 新規作成時のみ。作成後は不変
    databaseID: <uuid>
    targetTime: 2026-10-17T03:00:00Z   # 省略=最新
status:
  phase: Provisioning | Ready | Updating | Stopped | Failed | Deleting
  endpoint: {host, port}      # クラスタ内のService名
  readyInstances: 1
  lastSuccessfulBackup: ...
  earliestRecoveryPoint: ...
  conditions: [Ready]         # reason: Provisioning/Updating/EnablingExtensions/Resizing/Stopping/Starting/Stopped/ClusterUnrecoverable/BackupNotConfigured/Deleting
```

- 名前の一意性は`(environmentID, spec.name)`。`metadata.name`は生成したID（Application等と同じ作法）。`spec.name`は作成後に変えられない（CELで強制）。一意性は`database-admin`が`paas.dev/name`ラベルで見る（CRDでは強制しない）。`displayName`は表示用で一意でなくてよい（ADR-0130で`name`を新設し、一意性の役割を移した）。更新は`resource`＋`update_mask`、`etag`は`resourceVersion`
- CEL検証: `engine`・`version`の許可値、`version`と`storageGB`の単調増加（`version can only move forward` / `storageGB can only grow`）、`extensions`は追加だけ（`extensions can only be added`）、`restoreFrom`の不変（追加・変更・削除のいずれも拒否）、`plan`ごとの`storageGB`上限（nano 10 / small 100 / medium 500）。CEL式に`''`を書かない（gofmtがコメント内で書き換える罠、既知）。`size()`を使う
- `phase`の`Updating`は、ローリング更新・プラン/HA変更・メジャーアップグレード・停止/再開の途中・ボリューム拡張を含む。理由は`Ready`条件の`reason`で区別する
- `Stopped`の判定はCNPGの`cnpg.io/hibernation`条件で行う（休止中もCNPGの`phase`は健全のまま。スパイクD4）
- `suspended`中は`plan`/`storageGB`/`highAvailability`の変更を許す（再開時に反映）。バックアップとWALアーカイブは停止中は動かない
- `deletionProtection: true`では`DeleteDatabase`を拒否する。解除は`UpdateDatabase`で明示する

## 4. プランとCNPGへの写像

プランはCPU・メモリ・最大ストレージ・`max_connections`の固定の組。nanoはスパイクD2で実測して確定した（256Miで成立、アイドル53MiB）。small/mediumは同じ比率で置いた仮の値で、本番相当のノードで再測定する（Phase 6）。

| プラン | CPU requests / limits | メモリ requests = limits | 最大ストレージ | `max_connections` | `shared_buffers` |
|---|---|---|---|---|---|
| `db.nano` | 100m / 500m | 256Mi | 10GB | 20 | 64MB |
| `db.small` | 500m / 1 | 1Gi | 100GB | 100 | 256MB |
| `db.medium` | 1 / 2 | 4Gi | 500GB | 200 | 1024MB |

- `shared_buffers`はメモリの25%。CNPG既定（128MB）のままだとnanoの半分を占める
- CPU limitを置くのは、Environment NamespaceのLimitRangeが既定のCPU limit（500m）を補うため。明示しないとmediumが500mに絞られる
- メモリは request = limit。evictされるとページキャッシュを失う

`DatabaseReconciler`が`Database`を次へ展開する（純関数`buildCluster(spec)`に切り出す）。

- **CNPG `Cluster`**: `instances`（1または3、HA時は`postgresql.synchronous`で1台の確認を待つ。`dataDurability: preferred`なので、レプリカが両方無い間も書ける）、`imageName`（`<リポジトリ>:<メジャー>-standard-trixie`。未指定だと最新メジャーになるので必ず置く）、`resources`（プラン）、`storage.size`、`postgresql.parameters`（`shared_buffers`・`max_connections`等をプランから導出、利用者指定なし）、`postgresql.pg_hba: ["hostnossl all all all reject"]`（CNPG既定の平文許可規則の前に入る）、`enableSuperuserAccess: false`、`bootstrap.initdb`（所有者ロール・DB名は`app`）または`bootstrap.recovery`（`restoreFrom`。`externalClusters`にBarmanプラグインの元Database）、`plugins`（Barman Cloud Plugin。`ObjectStore`名が設定されたときだけ、Phase 4）、`affinity`（HA時。`podAntiAffinityType`は設定で`required`/`preferred`。devの1ワーカーでは`preferred`）、`inheritedMetadata.labels`（Podにproject/environment/database/workloadのラベル）
- **hibernation**: `suspended`で`cnpg.io/hibernation: "on"|"off"`アノテーション
- **ScheduledBackup**: 日次（`immediate: true`）。時刻はDatabaseのIDのハッシュで分散する（全DBが同時刻に取らないため）。`suspended`中は`suspend: true`。`ObjectStore`名が設定されたときだけ作る（Phase 4）
- **NetworkPolicy**: Environment Namespaceの`allow-same-namespace`が同一Namespaceからの5432をすでに許すため、Databaseごとの許可規則は足さない（ADR-0117）。足すのは、`cnpg-system`のoperatorからインスタンスマネージャの8000へのingressのみ（欠くとoperatorがstatusを取れない。[spike結果D1](../spikes/database-service-spike-results.md)）。kube-apiserverへのegressは標準NetworkPolicyでは書けない（Ciliumではipblockがkube-apiserverに一致せず、実機でdropされた）ため、`deploy/helm/workload-rbac/templates/cilium-database-apiserver-egress.yaml`の`CiliumClusterwideNetworkPolicy`（`toEntities: kube-apiserver`、`paas.dev/workload-kind=database`のPodだけ）で開ける。バックアップ先のStorageへのegressは既存の`allow-egress-storage`が許す
- **ResourceQuota**: Environment Namespaceの既存Quota（ADR-0081）にDBのrequestsが乗るため、Environment Quotaの設計値にDB分を加算する。詳細は9章
- **Pod**: PSS restricted。RuntimeClassはgVisorにしない（ADR-0116 Decision 7）

## 5. 認可

### 5.1 権限

| 権限 | 内容 |
|---|---|
| `database.databases.create` | `CreateDatabase`（`restoreFrom`を指定するときは元Databaseの`database.databases.restore`も要る） |
| `database.databases.read` / `database.databases.read` | 取得・一覧（接続情報はパスワードを含まない） |
| `database.databases.update` | プラン・ストレージ・HA・削除保護 |
| `database.databases.stop` / `database.databases.start` | 停止 / 再開（spec は変えない運用操作） |
| `database.backups.create` | バックアップの手動実行 |
| `database.databases.delete` | 削除 |
| `database.credentials.read` | パスワードの平文取得（呼び出しごとに監査） |
| `database.credentials.rotate` | パスワードの再生成 |
| `database.databases.restore` | 当該Databaseのバックアップから新しいDatabaseを作る |

スコープはProject。`OPT_IN`、`handles_project_deletion: true`。`pkg/authz`の`CheckPermission`を**全RPCの先頭**で呼ぶ（Project Service・IAM Adminの過去の認可欠落を繰り返さないため、各RPCのRED第一テストは認可拒否にする）。運営向け（Operator）は`DatabasePlatformAdminService`に、cross-projectの一覧と強制停止を置く（ガードはOperator（`is_operator`）のみ。`ApplicationPlatformAdminService`と同じで、信頼済みサービスは通さない）。

権限カタログには、RPCが実際に検査するキーだけを宣言する。実装済みは`database.databases.create/read/update/delete`（tierは`read`がreader、他はwriter）。`database.databases.stop`/`database.databases.start`/`database.backups.create`は`StopDatabase`/`StartDatabase`/`TriggerBackup`を守る（`update`と分け、spec を変えずに運用操作だけを許すロールを作れる。いずれもwriter tier）。`database.credentials.read/rotate`はPhase 3で宣言した（どちらもwriter tier。パスワードを読める権限を読み取りtierに渡さない）。`database.databases.restore`はPhase 4で宣言した（writer tier。`CreateDatabase`が`restore_from`を持つときに`database.databases.create`に加えて検査する）。

### 5.2 テナント境界

- 利用者はK8s APIを触らない。CNPG・Secret・Podへの直接アクセスはない
- DB所有者ロールはsuperuserでない。所有者が`CREATE EXTENSION`できるのはtrusted extension（`pgcrypto`・`uuid-ossp`・`pg_trgm`・`citext`・`hstore`等、イメージ同梱分）だけ。`pgvector`（PostgreSQLでの名前は`vector`）はsuperuserが要るので、`Database.extensions`で頼まれた時にプラットフォームが作る。CNPGの`Database`リソース（同名）の`extensions`に書き、CNPGのinstance managerが適用する。適用されるまで`Ready`にせず、理由は`EnablingExtensions`。外すと使っている列ごと消えるので、追加だけを許す（APIとCRDのCELの両方で拒否）。復元先は、元のDatabase（またはtombstone）の拡張を引き継ぐ。`COPY ... PROGRAM`・`pg_read_server_files`等のファイルシステム系は不可
- 他Environment・他Projectからの5432はNetworkPolicyで届かない

## 6. 接続と資格情報の注入

- **接続先**: `<databaseName>-rw.<env-namespace>.svc:5432`。HA時もこの名前がprimaryに向く。TLS必須（`sslmode=verify-full`、CAは`GetConnectionInfo`で返す）
- **`GetConnectionInfo`**: host・port・dbname・user・CA証明書・接続URI（**パスワードなし**）。権限`database.databases.read`
- **`ReadDatabaseCredentials`**: パスワードを含む接続URI。権限`database.credentials.read`、監査イベント`database.credentials.read`
- **Applicationへの注入**: ConfigRevisionの値の出どころに`database_ref{database_id, key}`を追加する。`key`は`uri`/`host`/`port`/`dbname`/`user`/`password`/`ca.crt`。Release生成時に`secretKeyRef`（CNPGの`<name>-app`Secret）のPod環境変数へ展開する。値はAPI・DB・CRD specに入らない
- **Functionへの注入**: Functionも同じConfigの仕組みを使う。FunctionVersionは不変なので、パスワードのローテーション後は新しいFunctionVersionを切るまで古い値のまま（`RotateDatabaseCredentials`の応答で「再デプロイが必要」と伝える）
- **参照の整合**: `database_ref`のDatabaseが同一Environmentでなければ、Config作成時に拒否する（クロスEnvironmentはNetworkPolicy上も届かない）
- **削除・ローテーション時**: 参照中のDatabaseを`DeleteDatabase`/`RotateDatabaseCredentials`するときは、参照しているConfigRevision名を応答の`referencing_config_revisions`で返す（拒否はしない）。サービス依存グラフ（ADR-0075）には、Configが`database`にSOFT依存する形で載せた

## 7. 停止・バックアップ・復元・更新

### 7.1 停止・再開

`StopDatabase`/`StartDatabase`はCNPGのhibernation。PVCは残り、Podは0になる（ストレージ課金のみ）。停止中のDatabaseへ接続するアプリは接続失敗になる（利用者が止める責務）。ADR-0086の停止と同じく、自動スケールtoゼロはしない。

### 7.2 バックアップ・復元（ADR-0118）

- 日次ベースバックアップ＋WALアーカイブを既定で有効にし、保持は7日
- 復元は`CreateDatabase`に`restore_from`（元DatabaseのID、`target_time`）を指定し、**新しいDatabase**として作る。上書きはしない
- `ListRestorePoints`で復元可能な範囲（最古〜最新）を返す
- 削除後7日は削除済みのIDを`restore_from`に指定できる
- 最終成功バックアップが26時間を超えたら通知とメトリクス

### 7.3 更新

- マイナーバージョンとCNPGのパッチは、プラットフォームがイメージを更新し、CNPGのローリング更新（HAならプライマリのスイッチオーバー、単一インスタンスは短いダウンタイム）で反映する。メンテナンス時間帯は9章
- メジャーバージョンは`UpdateDatabase`の`version`で利用者が指示する（CNPGのin-place、オフライン）。実行前に直前のバックアップを取り、失敗時は新Databaseとして復元する手順をRUNBOOKに書く

### 7.4 ストレージ拡張

`storageGB`の増加をPVC拡張に反映する。縮小は不可。StorageClassが拡張非対応の環境（devのlocal-path）では`UpdateDatabase`が`FAILED_PRECONDITION`を返す。

## 8. API（`paas.database.v1.DatabaseService`）

| RPC | 概要 |
|---|---|
| `CreateDatabase` / `GetDatabase` / `ListDatabases` / `UpdateDatabase` / `DeleteDatabase` | CRUD。`Create`はクォータを`ReserveQuota`（ADR-0097）で予約してからCRDを書く。`Update`は`update_mask`で部分更新 |
| `StopDatabase` / `StartDatabase` | 7.1 |
| `GetConnectionInfo` | 6章。パスワードなし |
| `ReadDatabaseCredentials` | 6章。平文パスワード |
| `RotateDatabaseCredentials` | 所有者ロールのパスワード再生成 |
| `ListBackups` / `TriggerBackup` / `ListRestorePoints` | 7.2 |
| `GetUsage` | ストレージ使用量・接続数・直近のバックアップ（CNPGのメトリクスから） |

- `List*`は`pkg/apipage`のページング作法に従う
- 長時間操作（作成・更新）は即座に返し、進捗は`GetDatabase`の`status`が正。通知は再取得の合図にとどめる（[ADR-0102](../adr/0102-provisioning-progress-ui-uses-get-as-truth-and-notifications-as-refetch-signal.md)）

## 9. 未決定・要検討事項

- **コネクションプーラ**: Postgresの接続は1接続あたり数MBで、`max_connections`はプランで上限がある。Functionが急にスケールアウトすると接続が枯渇する。CNPG `Pooler`（PgBouncer、transactionモード）を`pooler: true`で提供するのが有力だが、Podが1つ増える。**決定（Phase 3）**: v1は提供しない。スパイクD7で枯渇の再現（Pooler 1つ35MiBで200接続）を確認したが、transaction poolingはセッション状態を壊し接続先も変わるため、実際に枯渇が出てからopt-inの`pooler`として足す
- **Pod数の収容**: 稼働中Databaseは最低1 Pod。ADR-0097の「1クラスタ50,000 Application」とは別にDBのPodがPod数上限を食う。停止（hibernation）とクォータで抑える前提だが、実測と容量計画（DB数の目標、ワークロードクラスタをDB専用にするか）は[暫定版](../spikes/database-service-capacity-plan.md)を書いたが、本番相当ノードでの実測は未実施。**共有Postgresプラン**（ADR-0116 Alternative 1）を後から足すかは、この実測で決める
- **Environment Quota**: DBのrequestsをEnvironment NamespaceのResourceQuota（ADR-0081）に含めるか、DB専用のNamespace/Quotaに分けるか。分けるとNetworkPolicyの許可が増える。**推奨**: 同一Namespaceに置き、Quotaにプランのrequestsを加算する
- **メンテナンス時間帯**: 単一インスタンスのローリング更新はダウンタイムが出る。**決定（2026-10-18）**: `maintenanceWindow`はv1のAPIに含めず、プラットフォーム側の固定の時間帯（Project単位でずらす）にする
- **サービス依存グラフ**（ADR-0075）: 決定済み。`database_ref`を持つConfigが`database`にSOFT依存する（Application/Function側には宣言しない）。削除時の警告は依存グラフではなく`referencing_config_revisions`で返す
- **Project削除時の猶予**: ADR-0118の7日猶予をProject削除のカスケードにも適用すると、削除済みProjectのバックアップが残る。**決定（2026-10-18）**: Project削除では猶予を設けずバックアップも同時に削除する（Project単位の復元は対象外）。ADR-0118に反映済み。墓標はEnvironment Namespaceに置くのでカスケードで一緒に消える。S3側のプレフィックスもProject削除時に同時に消す（掃除方式は下の「S3プレフィックスの掃除」）
- **S3プレフィックスの掃除**: 削除済みDatabaseのバックアップ・WALはCluster削除後にBarmanの保持ポリシーが走らず残る。**決定（2026-10-18）**: Storage側のバケットライフサイクル（プレフィックス単位の有効期限）で消す。Orchestratorは削除しない。前提としてStorage ServiceとSeaweedFSがプレフィックス単位のライフサイクルを扱えるかを確認する（未確認）
- **CNPGの版**: 今はCloudNativePG 1.31.0（chart 0.30.0）、Barman Cloud Plugin v0.16.0。スパイクはCloudNativePG 1.30.1（chart 0.29.1）、Barman Cloud Plugin v0.15.1で実施済み。Barman Cloud PluginのSeaweedFS互換、hibernationの挙動、in-placeメジャーアップグレードの制約は[スパイク結果](../spikes/database-service-spike-results.md)のとおり
- **Environment ResourceQuotaのPVC**: 解消済み（2026-10-17）。`EnvironmentReconciler`がNamespace内のDatabaseからPod数・PVC数・`requests.storage`・CPU/メモリ（プラン×instances＋barmanサイドカー）を加算する
- **外部接続**: [ADR-0119](../adr/0119-database-external-access-opt-in-sni-passthrough-with-ip-allowlist.md)（proposed。opt-in、SNIパススルー、IP許可リスト、接続数制限）。**決定（2026-10-18）**: 先にスパイクして判断する。通ればaccepted化して実装。スパイクはkindで`SSLRequest`の扱い・接続数制限・証明書再発行を確かめられるが、`ipAllowList`が実クライアントIPで効くか（IP保持）は本番のロードバランサ構成でないと確認できない
- **強制停止の理由**: **決定（2026-10-18）**: `ForceStopDatabaseRequest`に`reason`を必須で足し、監査（`database.databases.forceStop`）と通知に載せる。監査は実装済み（メタデータ`reason`）、通知・Operator Consoleは未
- **容量目標とQuota単位**: **決定（2026-10-18）**: 1クラスタ1,000 Database（`db.nano`換算）を暫定目標とし、Applicationと同居させる。`ReserveQuota`の単位はプラン×instancesの重み付け（`db.nano`=1、small/mediumはメモリ比、HAはinstances倍）にする。係数と`db.nano`のrequests引き下げは容量実測（pgbenchのp99を含む）の後に確定する。詳細は[容量計画](../spikes/database-service-capacity-plan.md)

## 10. 横断的関心事

- **監査ログ**: アクション名は既存サービスと同じ`service.resource.verb`（audit-log-design.md 4.1節）。実装済みは`database.databases.create/update/delete/stop/start`、Operatorの`database.databases.forceStop`、`database.credentials.read/rotate`（呼び出しごと、秘密は載せない）。Phase 4で`database.backups.create`、`database.databases.restore`（復元のCreate。`database.databases.create`も併せて残る）を足した。`pkg/auditlog`の既存recorderパターン
- **通知**: プロビジョニング完了/失敗、バックアップ失敗（26時間超）、ストレージ使用率80%/95%、HAのフェイルオーバー
- **メトリクス**: reconcileの結果別カウンタとレイテンシ、Database数（phase別）、CNPGのメトリクス（接続数・レプリケーション遅延・ストレージ使用量）。ワークロードの観測（[workload-observability-design.md](./workload-observability-design.md)）に固定クエリとして足す（Phase 4）
- **Project削除**: `OnProjectDeleted`でDatabaseを削除（`deletionProtection`を無視）。冪等で、再実行がポーリング（ADR-0074/0075）
- **セキュリティ**: 入力検証（名前・プラン・バージョンの許可値）、TLS必須、superuser無効、`pg_hba`は`hostssl`のみ、Secretの平文をログ・API・specに出さない、NetworkPolicy既定拒否。DB Podがgvisorを使わない分、PSS restrictedとリソースlimitを必須とする
- **ローカルdev**: `make dev FEATURES=application`のkind上にCNPG operatorを入れる（devのlocal-pathは拡張非対応、バックアップはdevのSeaweedFSへ）。Procfileの`database-admin`はopt-in（audit-writer等と同じ扱い）

## 11. リポジトリ構成への追加

```
cmd/database-admin/
services/database/                # gRPC、認可、クォータ、CRD書き込み
services/orchestrator/            # DatabaseReconciler（buildClusterは純関数）
proto/paas/database/v1/database.proto
apis/paas/v1beta1/database_types.go
deploy/helm/cloudnative-pg/       # operator（ワークロードクラスタごと）
deploy/helm/database-admin/
```

## 12. 他サービスとの関係

| 相手 | 関係 |
|---|---|
| IAM | 権限・ロールの`DescribeCatalog`登録、`CheckPermission` |
| Project Service | サービス有効化、`OnProjectDeleted`、`cluster_id`によるクラスタ解決 |
| Storage Service | `sys-database-backups`のバケット作成とバックアップ先（ADR-0118） |
| Config/Secrets | `database_ref`の値の出どころ（6章） |
| Application / Release / Function | `secretKeyRef`による資格情報の注入。同一Environmentに限る |
| Orchestrator | `DatabaseReconciler`の置き場所 |
| Workload Observability | DBのログ・メトリクス（Phase 4） |
| Audit / Notification | 送信側 |
| Web Console / CLI / SDK / MCP | Databasesタブ、`minerva database ...`、SDK、MCPツール（パスワード取得は破壊的でなくとも機密操作として確認を挟む） |
