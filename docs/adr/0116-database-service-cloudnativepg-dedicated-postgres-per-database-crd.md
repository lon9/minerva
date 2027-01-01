# ADR-0116: Database ServiceはCloudNativePGで、Databaseごとに専用のPostgresインスタンスを`Database` CRDから実体化する

**Date**: 2026-10-17
**Status**: accepted
**Deciders**: lon9

Phase 0のスパイク（2026-10-17、[結果](../spikes/database-service-spike-results.md)）で実測し、Decision 7・8と下のRisksを確定して`accepted`にした。

## Context

テナント向けのマネージドデータベースを提供する。Application・Function・PubSub・Storageが揃い、ステートフルなアプリを載せるにはDBが次に必要になる。制約は次のとおり。

- 技術選定は省リソースを優先する（使用リソースを最小化したうえでコスパ最大化）。
- Application実行基盤の状態はCRDでワークロードクラスタに置く（[ADR-0003](./0003-crd-based-state-management.md)）。規模はワークロードクラスタを増やして賄う（[ADR-0097](./0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)）。
- テナントはK8s APIを直接触らず、コントロールプレーンのAPIだけを使う。
- テナントのPodはgVisor必須・NetworkPolicy既定拒否（[ADR-0081](./0081-tenant-runtime-pod-isolation-gvisor-pss-networkpolicy-quota.md)）。
- Postgresの自前運用（HA・フェイルオーバー・バックアップ・PITR・TLS・ローリング更新）をゼロから書くのは割に合わない。

## Decision

1. **エンジンはPostgreSQLのみ**（v1）。MySQL・Redis・MongoDB等は対象外。
2. **実体化はCloudNativePG（CNPG）に委譲する**。各ワークロードクラスタにCNPG operatorを1つ入れ、`Database` CRD（Environment NamespaceにNamespace-scoped）から`orchestrator`の`DatabaseReconciler`がCNPGの`Cluster`・NetworkPolicy・接続用Secretを生成する。新しいcontrollerプロセスは増やさない（`FunctionReconciler`と同じ置き方）。
3. **1 `Database` = 1つの専用Postgresインスタンス**（CNPG `Cluster` 1個）。共有Postgresに論理DB＋ロールを切る方式は採らない（Alternative 1）。論理DBの追加・ロール・スキーマは利用者がSQLで管理する。
4. **状態はCRDが正**。`database-admin`（Platform）はPostgresを持たず、Project Serviceの`cluster_id`から引いたワークロードクラスタへ`Database` CRDを書く（Application/Function/Storageと同じ）。
5. **サイズは固定のプラン**（CPU/メモリ/最大ストレージの組）から選ぶ。CPU・メモリの自由指定はしない。ストレージはGB単位で指定し、拡張のみ可能（縮小不可）。
6. **利用者にsuperuserは渡さない**。`enableSuperuserAccess: false`で、渡すのはDB所有者ロール`app`（`CREATEDB`/`CREATEROLE`なし）のみ。使える拡張は許可リスト（trusted extensionと、イメージに同梱するpgvector等）に限る。実測（D6）で、`pgcrypto`・`pg_trgm`・`uuid-ossp`・`hstore`・`citext`は作れ、`file_fdw`・`dblink`・`postgres_fdw`・`COPY ... PROGRAM`・`ALTER SYSTEM`は拒否された。`pgvector`はtrusted extensionでなく、所有者は作れない（2026-12-25に確認）。利用者が`Database.extensions`で頼んだ時に、プラットフォームがCNPGの`Database`リソースを通して作る。所有者の権限は広げない。
7. **DB Podにはgvisorを使わない**。DB Podはプラットフォームが選んだイメージで動かし、テナントのコードを含まない。隔離はNetworkPolicy・PSS restricted・専用Namespace・リソースlimitで行う。実測（D3）では`fsync`は差が出ず、書き込みTPSは低並行度で約28%（1接続）、8接続で約7%、32接続で約2%gVisorが低かった。性能差は致命的でないが、(a) 小さなDBほど遅延が悪化する、(b) CNPGの`Cluster`が`runtimeClassName`を持たず、強制には別のadmissionが要る、(c) DB Podはテナントのコードを含まない、の3点から得るものが少ないため維持する。本番相当ディスクでの再測定は持ち越し。
8. **停止（hibernation）をv1から提供する**。`StopDatabase`はCNPGのdeclarative hibernation（`cnpg.io/hibernation`）で、PVCを残してPodを0にする。省リソース方針の主要手段であり、Applicationの停止・再開（[ADR-0086](./0086-explicit-application-suspend-resume-instead-of-auto-scale-to-zero.md)）と対になる。実測（D4）でPVC・データは保持され、HA構成でも復帰した。ただし**休止中も`status.phase`は健全、`Ready=True`のまま**なので、休止の判定は`cnpg.io/hibernation`の条件を見る。
9. **HAは`high_availability`フラグ**。falseは1インスタンス、trueは3インスタンス（同期レプリカ1）。2インスタンスは提供しない。
10. **PostgreSQLのイメージは必ずメジャーバージョンで固定する**（`imageName`）。未指定だとCNPGの最新メジャーになる（D8）。メジャーアップグレードはCNPGのin-place（ダウンタイム約87秒、小さなDBで実測）で、**ダウングレードはwebhookが拒否する**ため、`Database.spec.version`は前進のみとし、戻すときはバックアップからの復元（ADR-0118）にする。アップグレードの前提条件は、直近のベースバックアップがあること。
11. **TLSを必須にする**。CNPG既定の`pg_hba`は平文を許す規則で終わるため、`hostnossl all all all reject`を先頭に足す（D6）。
12. **`shared_buffers`などのパラメータはプランから導く**。CNPG既定の`shared_buffers=128MB`はnano（256Mi）の半分を占める。メモリlimitの25%に固定する（D2）。

## Alternatives Considered

### Alternative 1: 共有Postgresクラスタに論理DB＋ロールを切る
- **Pros**: 1テナントあたりのリソースが最小。Pod数がテナント数に比例しない。
- **Cons**: noisy neighbor（CPU/IO/コネクション/WAL）をPostgres内で制限できない。拡張・パラメータ・メジャーバージョンがテナント間で共有される。バックアップ/PITRがテナント単位にならない。1つの脆弱性・設定ミスで全テナントに波及する。
- **Why not**: 隔離とテナント単位のバックアップ/復元を満たせない。ただし10万Project規模でPod数が支配的になった場合の逃げ道として、後から「共有プラン」を足す余地は残す（本ADRはそれを禁じない）。まずは隔離を優先し、停止（hibernation）とクォータで資源を抑える。

### Alternative 2: operatorを使わずStatefulSetを自前で書く
- **Pros**: 依存が増えない。
- **Cons**: フェイルオーバー・レプリケーション・PITR・証明書更新・ローリング更新を全部書く必要がある。
- **Why not**: 作る価値のない部分であり、CNPGは実績がある。

### Alternative 3: Zalando postgres-operator / CrunchyData PGO
- **Pros**: 実績がある。
- **Cons**: CNPGはPatroni不要でK8s APIだけでHAを組み、依存が少なく軽い。宣言的なhibernation・in-placeメジャーアップグレード・Barman Cloud Pluginがある。
- **Why not**: 省リソース方針と依存の少なさでCNPGが優る。

### Alternative 4: 外部のマネージドDB（RDS/Cloud SQL）に委譲
- **Pros**: 運用不要。
- **Cons**: クラウド固有。自前ホストを前提とするStorage/Registryの方針と合わない。
- **Why not**: 自己完結のPaaS基盤という方針に反する。

## Consequences

### Positive
- HA・バックアップ・TLS・ローリング更新をoperatorに任せ、自前コードは「CRD→CNPG」の翻訳と認可・クォータ・監査に集中できる。
- 状態をCRDに置くため、新しいPostgresスキーマ・マイグレーションを増やさない。
- テナント間の隔離がインスタンス単位になり、拡張・パラメータ・バックアップがテナントごとに独立する。

### Negative
- 1 Database = 最低1 Podのため、稼働中DB数がワークロードクラスタのPod数（ADR-0097の収容計画）を押し上げる。
- CNPGのバージョンに追従する必要がある（operatorはクラスタごとに運用）。メジャーアップグレードはCNPGのin-place（オフライン、ダウンタイムあり）に従う。
- gVisorを使わないため、DB Podの隔離はNetworkPolicyとPSSに依存する。ADR-0081の`require-gvisor-runtimeclass`は`paas.dev/workload-kind=database`のPodを除外する（実機で、CNPGのPodがこのVAPに拒否された。2026-10-17）。ラベルはOrchestratorがCNPG `Cluster`の`inheritedMetadata`で付け、テナントはenv-*でPodもラベルも作れない。PSS restrictedのVAPは引き続きDB Podに効く。
- 標準NetworkPolicyでは、DB Pod（インスタンスマネージャ）からkube-apiserverへのegressを許せない。Ciliumはkube-apiserverを専用の予約アイデンティティで扱い、`ipBlock`は`/16`でも`/32`でも、`policyCIDRMatchMode=nodes`でも一致しない（実機で`Policy denied`）。そのため`deploy/helm/workload-rbac/templates/cilium-database-apiserver-egress.yaml`の`CiliumClusterwideNetworkPolicy`（`toEntities: kube-apiserver`、DB Podのみ）をワークロードクラスタごとに適用する。ADR-0081 Alternative 2（CiliumNetworkPolicyの採用）を退けた判断は変えない: テナント隔離は標準NetworkPolicyのままで、Ciliumに依存するのはプラットフォーム管理のDB Podのこの1本だけ。Orchestratorは`CiliumNetworkPolicy`を発行しない。

### Risks
- **Podあたりのリソース下限**（実測済み、D2）: `db.nano`（requests 100m/256Mi、`shared_buffers=64MB`）のアイドルは53MiB・4mで、pgbench負荷時も256Miに収まる（OOM 0、実使用 約107MiB）。省リソース方針を満たす。
- **収容数**（D10）: 20 Databaseが126秒で全て起動。etcdは約180KiB/Database（Function・Applicationの約2倍）、postgresは平均67MiB、operatorは57MiB。1 Database = 1 Podなので1クラスタの上限はメモリとPod数で決まる。共有Postgresプラン（Alternative 1）を足すかは、本番相当のノードでの再測定まで決めない。
- **PVC/CSIの前提**（D9）: ボリューム拡張（`allowVolumeExpansion`）に対応するStorageClassが前提。拡張不可のStorageClassでは、webhookは受理するのにoperatorが失敗し、**statusは健全のまま**になり、縮小もwebhookが拒否するため元に戻せない。`UpdateDatabase`で`StorageClass.allowVolumeExpansion`を先に確認して拒否し、`DatabaseReconciler`は未拡張のPVCを`Updating`（理由`Resizing`）として見せる。devのlocal-pathは拡張不可なので、devでは拡張を検証しない。拡張が成功する側は未検証。
- **接続の枯渇**（D7）: nano（`max_connections=50`）に60接続で13失敗した。Functionの急なスケールアウトで起きうる。CNPG `Pooler`（PgBouncer）は35MiBで200接続を捌いたが、transaction poolingはセッション状態を壊すため、opt-inにとどめる（Phase 3で判断）。
- **CNPGのAPI変更**: Barman Cloudがin-tree機能からPluginへ移行中のため、バージョンを固定する。検証した組み合わせは CloudNativePG 1.30.1（chart 0.29.1）、Barman Cloud Plugin v0.15.1、PostgreSQL 16〜18。
