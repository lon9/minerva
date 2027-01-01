# Database

最終確認: 2026-11-21（main の `216d905a` 時点のコード）

Database Service（`database-admin`・`database-backup-credentials`）と、実体を作る Orchestrator の `DatabaseReconciler` の連携を図にします。
共通の認証・認可・記録は [00-common-flows.md](./00-common-flows.md) を参照します。

## 先に押さえる構造

`database-admin` は DB を持ちません。正本は、環境の Namespace にある **Database CRD** です（`services/database/service.go` の `Service` のコメント）。

| 役割 | 担当 | 呼ぶ相手 |
|---|---|---|
| Database CRD の作成・更新・削除、Backup の手動実行、資格情報の読み出し | database-admin（`DatabaseService`） | IAM Authz、Project Service、Kubernetes API |
| Database CRD を CloudNativePG の Cluster に変換、状態の書き戻し、通知 | Orchestrator（`DatabaseReconciler`） | Kubernetes API、notification-worker |
| バックアップ先 S3 の資格情報を Secret に書く | database-backup-credentials（別バイナリ） | Storage Platform |
| 削除済み Database の復元用メモ（tombstone）の掃除 | Orchestrator（`DatabaseTombstoneSweeper`） | Kubernetes API |

重要な点が 3 つあります。

- `database-admin` と Orchestrator は **gRPC で互いを呼びません**。Database CRD を介して連携します。Postgres や CNPG の Cluster を直接触るのは Orchestrator だけです。
- バックアップを実際に取るのは CNPG の Barman Cloud Plugin です。Database Service は `Backup` CRD を作る（手動）か、状態を読むだけです。
- `database-admin` は **通知を送りません**。監査ログだけを記録し、通知（`database.provisioned` など）は Orchestrator が送ります。

Environment を持つ RPC は、最初の kube 呼び出しの前に project-admin へクラスタを問い合わせます（[共通 E](./00-common-flows.md#共通-e-ワークロードクラスタの振り分け)）。以降の表の「他サービス呼び出し」は、この問い合わせを除いた呼び出しを指します。

## RPC 一覧

### `DatabaseService`（テナント向け）

| RPC | 認可（permission_key） | 他サービス呼び出し | 図 |
|---|---|---|---|
| CreateDatabase | `database.databases.create`（`restore_from` ありなら `database.databases.restore` も） | Project Service（環境の確認）、Project Platform（クォータ） | [あり](#database-の作成) |
| CreateDatabase（`restore_from` あり） | 同上 | 同上 | [あり](#バックアップからの復元) |
| TriggerBackup | `database.backups.create` | なし（Backup CRD を書く） | [あり](#手動バックアップと定期バックアップ) |
| DeleteDatabase | `database.databases.delete` | Project Platform（クォータ返却）、Storage Platform（バックアップの期限設定） | [あり](#database-の削除とバックアップの後始末) |
| UpdateDatabase | `database.databases.update` | Project Platform（増えた分のクォータ） | 表のみ（制約は下記） |
| StopDatabase / StartDatabase | `database.databases.stop` / `database.databases.start` | なし（`spec.suspended` を書く） | 表のみ |
| RotateDatabaseCredentials | `database.credentials.rotate` | なし（Secret を書き換える） | 表のみ |
| ReadDatabaseCredentials | `database.credentials.read` | なし（Secret を読む） | 表のみ |
| GetDatabase / ListDatabases / GetConnectionInfo / ListBackups / ListRestorePoints / GetUsage | `database.databases.read` / `database.databases.read` | なし（GetUsage は使用量の取得元を読む） | 表のみ |
| （内部）OnProjectDeleted / OnEnvironmentDeleted | 信頼済みサービス | Storage Platform | [あり](#project--環境の削除時の後始末) |

UpdateDatabase の主な制約（`services/database/service.go` の `applyChange`、`checkVersionChange`）:

- `storage_gb` は増やすだけ。増やすときは StorageClass がボリューム拡張に対応しているか確認する。
- `version` は進める方向だけ。進めるには **成功したバックアップが 1 つ必要**（`ErrBackupRequired`）。CNPG のメジャーアップグレードは戻せないため。
- プランや HA を大きくするときは、増える分のクォータを先に確保し、書き込みに失敗したら返す。

### `DatabasePlatformAdminService`（Operator と信頼済みサービス向け、内部）

| RPC | 呼び出し元の制限 | 備考 |
|---|---|---|
| ListDatabasesAcrossProjects | Operator または信頼済みサービス | 全 Project 横断の一覧 |
| ForceStopDatabase | 同上 | 通常の Stop と同じ書き込みに、理由（`force-stop-reason` 注釈）を足す。Stopped になると Orchestrator が `database.force_stopped` 通知を出す |

## Database の作成

`database-admin` は、Namespace の用意を確認し、名前を予約し、クォータを確保してから、Database CRD を 1 つ書きます。Cluster を作るのは Orchestrator です。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant DA as database-admin
    participant P as project-admin<br/>(GetEnvironment)
    participant PP as Project Platform<br/>(ReserveQuota)
    participant K as Kubernetes API
    participant O as Orchestrator<br/>(DatabaseReconciler)
    participant NW as notification-worker

    C->>DA: CreateDatabase(project_id, environment_id, name, plan, storage_gb, ...)<br/>(共通 A・共通 B: database.databases.create)
    DA->>DA: 名前・バージョン・プラン・容量を検証
    DA->>P: GetEnvironment(project_id, environment_id)
    P-->>DA: 環境 (Project が違えば NotFound 扱い)
    DA->>K: Environment CRD を作成 (無ければ)
    alt Namespace が未準備
        DA-->>C: 再試行可能なエラー (NamespaceNotReady)
    end
    DA->>K: 同名の Database が無いか確認
    DA->>K: 名前を予約 (namereserve)
    DA->>K: Project の Database を一覧し、Project の上限を確認<br/>(Database の数・容量の合計・HA の数)
    alt Project の上限を超える
        DA->>K: 名前の予約を解放
        DA-->>C: ResourceExhausted
    end
    DA->>PP: ReserveQuota(kind=database, delta=プランの重み × インスタンス数)
    alt クラスタに空きが無い
        PP-->>DA: ResourceExhausted
        DA->>K: 名前の予約を解放
        DA-->>C: 上限エラー
    end
    DA->>K: Database CRD を作成 (削除保護は既定で有効)
    alt 作成に失敗
        DA->>PP: ReserveQuota(delta=-units) で返却
        DA->>K: 名前の予約を解放
        DA-->>C: エラー
    end
    DA->>K: 名前の予約を Database に紐付け (owner)
    alt 紐付けに失敗
        DA->>K: Database を削除
        DA->>PP: ReserveQuota(delta=-units) で返却
        DA->>K: 名前の予約を解放
        DA-->>C: エラー
    end
    DA-)DA: 監査イベント database.databases.create (共通 D)
    DA-->>C: Database (status は空)

    Note over O,K: ここから非同期 (Database CRD の変更で起動)
    K-)O: Database 作成イベント
    O->>K: finalizer を付与
    O->>K: NetworkPolicy を作成
    opt バックアップが設定済み
        O->>K: ObjectStore (Namespace で 1 つ) と ScheduledBackup (毎日) を作成
    end
    O->>K: CNPG Cluster を作成 (bootstrap: initdb)
    loop Cluster が Ready になるまで
        K-)O: Cluster の状態変化
        O->>K: Database.status に phase・endpoint・ReadyInstances を書く
    end
    O-)NW: database.provisioned (初めて Ready になったとき)
```

押さえておく点:

- **クォータの単位**は「プランの重み × インスタンス数」。`db.nano` が 1、`small` が 4、`medium` が 16、HA は 3 インスタンス（`services/database/quota.go`）。係数は容量計測までの暫定値。
- **名前の予約**は、同名の Database が同時に 2 つ作られないようにするための仕組み。作成に失敗すると解放し、成功すると Database を所有者として付ける。
- **上限は 2 段階**。Project ごとの上限（数・容量の合計・HA の数）はこのサービス自身が数えて確認し、ワークロードクラスタの空きは Project Platform の `ReserveQuota` が確認する。どちらも `ResourceExhausted` で返る。
- Project がアクティブでないとき、Project Platform が `FailedPrecondition` を返し、`ErrProjectNotActive` になる。
- 返ってきた Database はまだ Ready ではない。Ready になったかは Get や通知で知る。
- Orchestrator の失敗は `database.failed` 通知（Cluster が復旧できない状態になったとき）で届く。`database-admin` の応答には出ない。

## 手動バックアップと定期バックアップ

バックアップには 2 種類あり、どちらも CNPG の `Backup` を Barman Cloud Plugin が実行します。

| 種類 | 作るもの | 名前 |
|---|---|---|
| 定期 | Orchestrator が作る `ScheduledBackup`（毎日 1 回、時刻は Database 名のハッシュで分散） | `<database>-<timestamp>` |
| 手動 | `database-admin` が作る `Backup`（ラベル `paas.dev/backup-trigger=manual`） | `<database>-manual-<timestamp>` |

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant DA as database-admin
    participant K as Kubernetes API
    participant BP as Barman Cloud Plugin<br/>(CNPG)
    participant S3 as SeaweedFS (S3)<br/>sys-database-backups
    participant O as Orchestrator<br/>(DatabaseReconciler)
    participant NW as notification-worker

    C->>DA: TriggerBackup(project_id, environment_id, database_id)<br/>(共通 A・共通 B: database.backups.create)
    DA->>K: Database を取得
    alt 削除中 / 停止中
        DA-->>C: ErrDatabaseDeleting / ErrDatabaseStopped
    end
    DA->>K: この Database の Backup を一覧
    alt 実行中の Backup がある
        DA-->>C: ErrBackupInProgress (待たせずに拒否)
    end
    DA->>K: Cluster の spec.plugins に barman-cloud があるか確認
    alt 無い / Cluster が未作成
        DA-->>C: ErrBackupNotConfigured
    end
    DA->>K: Backup CRD を作成 (Database を所有者に設定)
    DA-)DA: 監査イベント database.backups.create (共通 D)
    DA-->>C: Backup (phase=pending)

    Note over BP,S3: 以降は非同期
    K-)BP: Backup 作成イベント
    BP->>S3: ベースバックップを {project_id}/{database_id}/ に書く
    BP->>K: ObjectStore.status.serverRecoveryWindow[{database_id}] を更新

    K-)O: ObjectStore の変化 (同じ Namespace の全 Database を起こす)
    O->>K: ObjectStore から firstRecoverabilityPoint / lastSuccessfulBackupTime を読む
    O->>K: Database.status.lastSuccessfulBackup / earliestRecoveryPoint を更新
    O->>O: 最後の成功から 26 時間を超えたか判定
    opt 超えた (または作成から 26 時間バックアップ無し)
        O->>K: BackupHealthy 条件を False に
        O-)NW: database.backup_failed (False に変わった 1 回だけ)
    end
```

押さえておく点:

- **同時に 1 つだけ**。実行中の Backup があれば、キューに積まず拒否する（同じ I/O を取り合うだけのため）。CNPG の未知のフェーズは「実行中」と見なす。
- 復元できる範囲は `ListRestorePoints` が返す。値は Orchestrator が ObjectStore から Database.status に写したもので、`database-admin` は CNPG Cluster の status を読まない。
- 停止中の Database は、手動バックアップを拒否し、定期バックアップも `suspend` にする。バックアップの鮮度判定も停止中は対象外。
- 保持期間は 7 日で、すべての Database 共通（`databaseBackupRetention`、ADR-0118）。

## S3 資格情報の更新

Barman が S3 に書くための資格情報は、`database-backup-credentials` が Secret に書き続けます。長期の鍵は持たず、Storage Service の STS 資格情報を期限前に取り直します。

```mermaid
sequenceDiagram
    autonumber
    participant K as Kubernetes API
    participant BC as database-backup-credentials<br/>(Reconciler)
    participant SP as storage-admin<br/>(StoragePlatformAdminService)
    participant S3 as SeaweedFS STS

    K-)BC: ObjectStore の作成・変更 (名前で絞る)
    BC->>BC: ObjectStore の project_id ラベルを読む (無ければエラー)
    alt 保持中の資格情報が有効 (期限まで 20 分超)
        BC->>BC: 保持中のものを使う (Project ごとに 1 組)
    else 取り直す
        opt 初回のみ
            BC->>SP: EnsureSystemBucket(purpose=backups)
        end
        BC->>SP: GetSystemBucketCredentials(purpose=backups, prefix=project_id,<br/>read + write + delete)
        SP->>S3: STS (接頭辞を project_id に限定)
        S3-->>SP: 一時資格情報
        SP-->>BC: access key / secret / session token / 期限
    end
    BC->>K: Secret を作成・更新 (ObjectStore を所有者に設定)
    BC-->>K: 期限の 20 分前に再実行を予約
```

押さえておく点:

- 資格情報は **Project の接頭辞に限定** される。ある Project の Namespace の Secret を読んでも、別 Project のバックアップには届かない。
- 同じ Project の Namespace は 1 組を共有する。Storage への呼び出しは、Project あたり更新の周期ごとに 1 回。
- 取り直しに失敗しても、保持中の資格情報がまだ有効なら Secret はそのまま使い、1 分後に再試行する。有効なものが無ければエラーにして再実行する。
- バケット名は Storage が呼び出し元のサービス名から決める（`sys-database-backups`）ため、呼び出し元は `database-backup-credentials` の SA でなければならない。詳細は [storage-registry.md](./storage-registry.md) のシステムバケットの節。

## バックアップからの復元

復元は **常に新しい Database を作る** 操作です（ADR-0118）。既存の Database を巻き戻すことはしません。
元の Database が削除済みでも、7 日以内なら復元できます。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant DA as database-admin
    participant K as Kubernetes API
    participant O as Orchestrator<br/>(DatabaseReconciler)
    participant BP as Barman Cloud Plugin<br/>(CNPG)
    participant S3 as SeaweedFS (S3)

    C->>DA: CreateDatabase(..., restore_from{database_id, target_time?})<br/>(共通 A・共通 B: database.databases.create と database.databases.restore)
    DA->>K: 元の Database を Project 内から探す
    alt 見つからない
        DA->>K: tombstone (ConfigMap) を探す (期限内のもの)
        alt 無い / 期限切れ / 他 Project
            DA-->>C: InvalidArgument (どれも同じ応答。ID を漏らさない)
        end
    end
    alt 復元可能な時点が無い
        DA-->>C: ErrNoRecoveryPoint
    end
    DA->>DA: version は元と同じ (省略時は元の値)<br/>storage_gb は元以上<br/>target_time は復元可能な最古の時点以降 かつ 現在以前
    Note over DA,K: ここから「Database の作成」と同じ流れ (環境確認・名前予約・クォータ・CRD 作成)
    DA->>K: Database CRD を作成 (spec.restoreFrom を付ける)
    DA-)DA: 監査イベント database.databases.create と database.databases.restore (共通 D)
    DA-->>C: Database

    K-)O: Database 作成イベント
    O->>K: Cluster を作成 (bootstrap: recovery、<br/>externalCluster は serverName=元の database_id、<br/>target_time があれば recoveryTarget)
    BP->>S3: {project_id}/{元の database_id}/ のベースバックップと WAL を読む
    BP->>K: 新しい Cluster にデータを展開
    O->>K: Database.status を更新 (Ready へ)
    O-)O: database.provisioned 通知 (初めて Ready になったとき)
```

押さえておく点:

- 元の Database を探す順序は、Project 内の Database CRD、なければ tombstone。他 Project のものや期限切れのものは、存在しないものと同じ応答にする。
- tombstone は、Database が消えるときに Orchestrator が `ConfigMap` として残す記録（バージョン・容量・最古の復元時点）。期限は 7 日で、`DatabaseTombstoneSweeper` が 1 時間ごとに期限切れを消す（`services/orchestrator/database_tombstone_sweeper.go`）。
- 次の場合は tombstone を **残さない**: バックアップを 1 度も取っていない Database、`skip-tombstone` 注釈付き（Project・環境の削除）、Namespace が削除中。
- 物理バックアップはメジャーバージョンをまたげないため、`version` は元と一致が必要。
- バックアップが設定されていない Orchestrator では、復元付きの Database は `Failed`（理由 `BackupNotConfigured`）になる。

## Database の削除とバックアップの後始末

`DeleteDatabase` は Database CRD の削除だけを行います。Cluster と PVC を消すのは Orchestrator の finalizer です。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant DA as database-admin
    participant PP as Project Platform
    participant SP as storage-admin<br/>(StoragePlatformAdminService)
    participant K as Kubernetes API
    participant O as Orchestrator<br/>(DatabaseReconciler)

    C->>DA: DeleteDatabase(project_id, environment_id, database_id)<br/>(共通 A・共通 B: database.databases.delete)
    DA->>K: Database を取得
    alt 既に削除中
        DA-->>C: 成功 (何もしない)
    else 削除保護が有効
        DA-->>C: ErrDeletionProtected
    end
    DA->>K: Database CRD を削除
    alt 削除できた (競合で NotFound の側は返さない)
        DA->>PP: ReserveQuota(delta=-units)
    end
    DA->>SP: ExpireSystemBucketPrefix(backups, "{project_id}/{database_id}/", 7 日)
    Note right of SP: 失敗してもログのみ。Database は消えたまま。<br/>バックアップは手で消すまで残る。
    DA-)DA: 監査イベント database.databases.delete (共通 D)
    DA-->>C: 成功

    Note over O,K: 以降は非同期
    K-)O: 削除イベント (finalizer あり)
    O->>K: Cluster を削除
    loop Cluster と PVC が消えるまで 5 秒ごと
        O->>K: status を Deleting に (復元可能な範囲は引き継ぐ)
    end
    O->>K: tombstone を作成 (バックアップがあり、skip 注釈も無いとき)
    O->>K: finalizer を外す
```

押さえておく点:

- **バックアップの期限設定は Database の削除より後**。先に設定すると、削除に失敗した Database のバックアップを消すことになるため。
- 期限は Storage の **ライフサイクルルール** で設定する。Cluster が消えると Barman の保持ポリシーを動かす者がいなくなり、放っておくと永遠に残るため（ADR-0118）。
- クォータの返却と期限設定はどちらも **ベストエフォート**。失敗しても Database の削除は成功として返す。クォータの返却に失敗すると Project の削除まで残り、期限設定に失敗するとバックアップが手で消すまで残る（どちらもログに出る）。
- tombstone のおかげで、誤って消した直後でも [復元](#バックアップからの復元) できる。
- 削除を参照する ConfigRevision（`database_refs`）があっても削除は止まらない。`ReferencingConfigRevisions` は削除後の警告に使う。

## Project / 環境の削除時の後始末

Project Service の後始末の仕組みが、`database-admin` の `ServiceOperatorService` を呼びます（全体は [project.md](./project.md)）。どちらも **何度呼んでも同じ結果になる** 形です。

| 呼び出し | 動き | 応答 |
|---|---|---|
| OnProjectDeleted | Project の全 Database を、全ワークロードクラスタで削除する。削除保護は無視。各 Database に `skip-tombstone` 注釈を先に付ける。全クラスタで削除を受け付けた後に、Project 全体のバックアップに 1 日の期限を設定する | 残りが 0 なら `DONE`、削除中のものがあれば `IN_PROGRESS`、失敗は RPC エラーではなく `FAILED`（理由つき）。クォータの解放は Project Service 自身が行う |
| OnEnvironmentDeleted | 環境の Database を削除する。**1 つでも削除保護が有効なら全体を拒否**（`ErrEnvironmentHasProtectedDatabase`）。通れば注釈を付けて削除し、クォータを返し、バックアップに期限を設定する | 既に削除中の Database は処理済みとして扱い、クォータを二重に返さない |

押さえておく点:

- Project と環境の削除には **猶予期間がない**。Project は削除前に猶予を待っているため（ADR-0074）、tombstone も残さず、バックアップの期限は最短の 1 日にする。
- 削除中の Namespace には tombstone を作れず、finalizer が外れなくなる。そのため `skip-tombstone` を先に付ける。
- どちらも信頼済みサービスだけが呼べる（共通 C）。

## 根拠

| 内容 | 場所 |
|---|---|
| Database の作成・更新・削除・停止 | `services/database/service.go` |
| 認可と監査の呼び出し位置 | `services/database/connect_server.go`、`services/database/audit.go` |
| 権限キー | `services/database/permissions.go` |
| Backup、復元の検証、tombstone の参照 | `services/database/backup.go` |
| バックアップの期限設定（削除時） | `services/database/backup_cleanup.go`、`services/database/project_deleter.go`、`services/database/environment_delete.go` |
| クォータの重みと Project Platform 呼び出し | `services/database/quota.go` |
| 資格情報の読み出し・ローテーション | `services/database/credentials.go` |
| Project / 環境の削除フック | `services/database/service_operator_server.go` |
| 強制停止、横断一覧 | `services/database/platform_admin_server.go` |
| S3 資格情報の更新 | `services/database/backupcreds/reconciler.go` |
| Namespace の確認と Environment CRD の作成 | `pkg/envensure/envensure.go`、`pkg/envensure/project_directory.go` |
| Cluster・ObjectStore・ScheduledBackup の組み立て、復元の bootstrap | `services/orchestrator/database_cluster.go` |
| 収束、finalizer、tombstone の作成 | `services/orchestrator/database_reconciler.go` |
| 状態の写像、バックアップの鮮度（26 時間） | `services/orchestrator/database_status.go` |
| 通知 | `services/orchestrator/database_notify.go` |
| tombstone の掃除 | `services/orchestrator/database_tombstone_sweeper.go` |
| 呼び先の配線 | `cmd/database-admin/main.go` |

本書では確認していない点: Traefik での `database-admin` の経路、`database-admin` を呼ぶ側のクライアント（CLI / SDK / Console）、Orchestrator が複数のワークロードクラスタをどう扱うか。
