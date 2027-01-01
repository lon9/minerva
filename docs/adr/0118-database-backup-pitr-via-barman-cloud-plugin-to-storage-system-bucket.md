# ADR-0118: DatabaseのバックアップとPITRはBarman Cloud PluginでStorage Serviceのシステムバケットに置き、復元は常に新しいDatabaseとして行う

**Date**: 2026-10-17
**Status**: accepted
**Deciders**: lon9

Phase 0のスパイク（[結果](../spikes/database-service-spike-results.md) D5）でWALアーカイブ・ベースバックアップ・PITRを実機確認して`accepted`にした。資格情報の粒度は2026-11-14にProject prefixでの発行として解消した（Risks参照）。保持期間の掃除は実時間が要るため未検証。

## Context

マネージドDBではバックアップと復元が中核の価値になる。CNPGはWALアーカイブ＋ベースバックアップをS3互換ストレージへ置ける。ネイティブのBarman Cloud機能はCNPG 1.26で非推奨になり、Barman Cloud Pluginへの移行が推奨されている（削除時期は延期されており、1.31.0とされている。実装時に公式のリリースノートで再確認する）。自前ホストのS3互換は[Storage Service](../design/storage-service-design.md)（SeaweedFS）で、各サービスがシステムバケット`sys-<service>-<purpose>`を作る方針（[ADR-0092](./0092-system-buckets-created-via-storage-platform-rpc-namespaced-by-caller.md)）がある。

## Decision

1. **Barman Cloud Pluginを使う**（非推奨のin-tree機能は使わない）。連続WALアーカイブと日次のベースバックアップ（`ScheduledBackup`）を、全`Database`で既定有効にする。
2. **保管先はStorage Serviceのシステムバケット**`sys-database-backups`（purpose=`backups`、ハイフンを含まない）。1バケットにProject・Databaseごとのプレフィックス（`<project_id>/<database_id>/`）を切る。
3. **保持期間は7日（PITR可能な範囲）**。全プラン共通の静的上限として持ち、per-Databaseの設定はプラン・課金の要件が出るまで持たない。期限切れのバックアップ・WALはBarmanの保持ポリシーで掃除する。
4. **復元は常に新しい`Database`の作成として行う**（`CreateDatabase`に`restore_from`＝元DatabaseのID＋`target_time`（省略時は最新）を指定）。既存DBの上書き（in-place restore）は提供しない。誤操作で現行データを失わないため。
5. **削除時の猶予**: `DeleteDatabase`後もバックアップは7日間残し、その間は削除済みDatabaseのIDを`restore_from`に指定できる。猶予後に掃除する。実装は、削除時にEnvironment Namespaceへ書く墓標ConfigMap（版・サイズ・最古の復元点・削除時刻）を`restore_from`の検証に使い、期限切れを定期的に消す（Namespaceごと消えるEnvironment/Project削除では猶予なし）。Cluster削除後はBarmanの保持ポリシーを走らせるものが無いため、削除済みDatabaseのS3プレフィックスの掃除は別途要る（未解決）。Project削除（`OnProjectDeleted`、[ADR-0074](./0074-project-lifecycle-soft-delete-and-async-cascade.md)）のカスケードでは**猶予を設けず、バックアップも同時に削除する**（2026-10-18決定。Project単位の復元は対象外）。削除済みDatabaseのS3プレフィックスの掃除は、Storage側のバケットライフサイクル（プレフィックス単位の有効期限）で行う方針（Storage ServiceとSeaweedFSの対応は未確認。database-service-design.md 9章）。
6. **バックアップ失敗は通知**する。最終成功バックアップが26時間を超えたら、メトリクスと通知（Project管理者向け）を出す。
7. **S3資格情報**: CNPG Podが必要とするS3資格情報は、`registry-s3-credentials`と同じ方式で、Storageの資格情報ブローカーから取得してワークロードクラスタ内のSecretへ書くサイドカー/Jobで供給する。静的な長期鍵をSecretに置かない。

## Alternatives Considered

### Alternative 1: ボリュームスナップショット（CSI VolumeSnapshot）のみ
- **Pros**: 取得・復元が速い。
- **Cons**: CSIドライバがスナップショットに対応している前提。PITR（任意時点への復元）ができない。devのlocal-pathでは使えない。
- **Why not**: PITRを満たせない。将来、補助として併用する余地はある。

### Alternative 2: ネイティブのBarman Cloud（in-tree）
- **Pros**: 単純。
- **Cons**: CNPG 1.26で非推奨。移行が必須になる。
- **Why not**: 作った直後に作り直しになる。

### Alternative 3: プロジェクトごとのバケット（テナント所有）
- **Pros**: テナントがバックアップを自分のバケットとして扱える。
- **Cons**: 利用者のバケットに書くにはテナント権限を中継する必要がある。バケット数が増える。
- **Why not**: 運営側のシステムバケットのほうが責務が単純。テナント向けのエクスポートは別途`pg_dump`で足す余地がある。

## Consequences

### Positive
- 7日以内の任意時点に新しいDatabaseとして復元できる。誤削除・誤更新から戻せる。
- 保管先を既存のStorage Serviceに寄せ、新しいストレージ基盤を増やさない。

### Negative
- WALアーカイブの書き込み量が、稼働中DB数に比例してStorageに負荷をかける（Storageの容量計画に影響）。
- 復元は新しいDatabaseを作る分、旧エンドポイントから新エンドポイントへの切り替えを利用者が行う必要がある。

### Risks
- **Pluginの成熟度**（確認済み、D5）: v0.15.1がdevのSeaweedFS（パススタイル、リージョン`us-east-1`、`endpointURL`指定）でWALアーカイブとベースバックアップ（小さなDBで18秒）を書き、PITRで新Clusterとして復元できた（目標時点の2,000行で一致、以降は含まれない、約54秒）。80MBのマルチパートアップロードも成功したが、Barman自身の大きなバックアップでは測っていない。
- **PITRの上限**: 目標時刻がアーカイブ済みWALの範囲を超えると、復元はリトライし続けて失敗する（`recovery ended before configured recovery target was reached`）。`ListRestorePoints`は「最後にアーカイブされたコミット時刻」を上限として返し、`CreateDatabase`の`restore_from`はその範囲外を事前に拒否する。
- **S3への到達性**: devのSeaweedFSは`paas.dev/project-id`ラベル付きのNamespaceからしか届かない（`paas-storage`のNetworkPolicy）。DB PodはProjectのEnvironment Namespaceにあるため満たされる。
- **Podの構成**: Pluginのサイドカーはネイティブサイドカー（initContainer）としてPodに加わる。リソースの集計はpostgresだけを前提にしない。
- **バケットの共有**（2026-11-14 解消、IMP-11）: 1バケットに全Databaseのバックアップが入るが、資格情報は**ProjectのprefixにSTSのセッションポリシーで絞って発行する**。`GetSystemBucketCredentials` は `prefix`（`<project_id>`）を受け、オブジェクト操作は `<bucket>/<prefix>/*` に、`s3:ListBucket` などは `s3:prefix` が `<prefix>/*` のときに限る。credentials reconcilerはObjectStoreの `paas.dev/project-id` ラベルのProjectごとに1組を取得し、ラベルが無いObjectStoreには発行しない。SeaweedFSのSTSがこのポリシーを強制することはDocker（`TestSTSIssuer_SessionPolicyEnforcesPrefixAndListCondition`）とKindで確認した。**Barmanプラグインは最初に `HeadBucket`（`s3:prefix` なし）を送る**ため、条件つきの `ListBucket` だけでは WAL アーカイブが Forbidden で止まる。`s3:prefix` が**無い**ときの `ListBucket` を許す文（`Null` 条件、値は配列でなく文字列）を足すと HeadBucket が通り、バケット全体のLISTと他prefixは拒否のままになる（`TestSTSIssuer_PrefixPolicyFromStorageAdmitsHeadBucketButNotAWholeBucketList`）。DELETEは、`retentionPolicy: "7d"` の掃除にプラグインが使うので同じ資格情報に残し、prefixの内側に限る。**DELETEは分離しない**（2026-11-19決定、DES-03）。分離には掃除を行う別の資格情報と担い手が要り、プラグイン自身がDELETEを発行する保持管理と両立しない。資格情報を発行するRPCは `pkg/caller` の許可表でtrusted system serviceに限られ、追加の権限は設けない。残るリスクは「env Namespaceの資格情報を奪った者が、同じProjectのバックアップを消せる」ことで、他Projectへは届かない。この残余は、クラスタ外へのバックアップの複製（OPS-03）と、複製先のオブジェクトロックで受ける。`retentionPolicy` による掃除の実時間での確認は未了。
- **段階導入**: `ObjectStore`の作成はPhase 4で実装済み（Namespaceごとに1つ、全Databaseで共有）。S3資格情報の供給は`cmd/database-backup-credentials`（ワークロードクラスタごとに1つ、`database-admin`と同じtrusted system serviceとして`EnsureSystemBucket`と`GetSystemBucketCredentials`を呼び、ObjectStoreのあるNamespaceへSTS一時資格情報のSecret（`ACCESS_KEY_ID`/`ACCESS_SECRET_KEY`/`ACCESS_SESSION_TOKEN`）を期限前に書き直す）で実装済み。バケットは起動時にも作る（2026-12-13）。`backup-replicator`はどのインストールでもこのバケットを複製し、無ければ失敗とするため、テナントのDatabaseが1つも無くても必要になる。Barmanプラグインが書き換わったSecretを再起動なしで拾うかは実機未確認。`PLATFORM_DATABASE_BACKUP_OBJECT_STORE`が空のあいだ`DatabaseReconciler`は`PLATFORM_DATABASE_BACKUP_OBJECT_STORE`が空ならプラグインも`ScheduledBackup`も付けず、`restoreFrom`付きのDatabaseは`BackupNotConfigured`で失敗させる。
