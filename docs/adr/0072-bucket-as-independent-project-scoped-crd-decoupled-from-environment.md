# ADR-0072: BucketはEnvironmentから切り離したProjectスコープの独立CRDとし、Storage Serviceが単独で作成・削除する

**Date**: 2026-09-29
**Status**: accepted (Decision 4の`OnProjectDeleted`の発火時点と契約は[ADR-0074](0074-project-lifecycle-soft-delete-and-async-cascade.md)で置き換え)
**Deciders**: lon9, Claude

## Context

[ADR-0065](0065-bucket-creation-owned-by-environment-reconciler-versioning-for-overwrite-protection.md)はバケットの作成主体を`EnvironmentReconciler`単独とし、Environmentと1:1の既定バケットとして`Environment.status`に統合した。この結果、Storage Serviceは次の点でApplication実行基盤（Environment）に結合していた。

- Environmentを持たないProjectはオブジェクトストレージだけを使うことができない
- `storage-admin`にCreateBucket/DeleteBucketがなく、テナントは既定バケット以外を作れない
- バケットのメタデータの情報源がEnvironment CRDで、`storage-admin`はEnvironmentの存在を前提に動く
- バケットの削除がEnvironment削除（[ADR-0068](0068-environment-deletion-via-hook-with-grace-period-bucket-purge.md)）に連動する。データの寿命がワークロード実行環境の寿命に縛られる

Storage Serviceは、Application/Build/Releaseとは独立に、単体で利用できるべきである（Audit Logのアーカイブ先・コンテナレジストリのblobバックエンドはもともとEnvironmentと無関係）。

## Decision

### 1. Bucketは独立したNamespace-scoped CRDとする

`buckets.paas.dev/v1beta1`の`Bucket`を新設する。EnvironmentReconcilerはバケットに一切関与せず、`Environment.status.bucketCreated`と`BucketReady` conditionは廃止する。

```yaml
apiVersion: paas.dev/v1beta1
kind: Bucket
metadata:
  name: <bucket_name>                 # テナントが指定。DNS-1123ラベル。Namespace内で一意 = Project内で一意
  namespace: proj-<project_id>-storage
  labels: {paas.dev/project-id: <project_id>}
  finalizers: [paas.dev/bucket-purge]
spec:
  projectID: string
  deletionRequestedAt: timestamp      # 論理削除。未設定なら有効
  environmentRef: string              # 任意。利用先Environmentを示すメタデータのみ。ライフサイクルには影響しない
status:
  physicalName: string                # SeaweedFS上の実バケット名 = bkt-<metadata.uid>
  versioningEnabled: bool
  conditions: [{type: Ready, status, reason, message}]
```

- テナント指定の名前を`metadata.name`にすることで、Project内の一意性をK8sのNamespace内一意制約でそのまま得る。SeaweedFS上の実バケット名は`metadata.uid`から導出する（`bkt-<uid>`、40文字）ので、globally uniqueなS3バケット名の長さ・文字種の制約を受けず、削除後の同名再作成でも別バケットになる
- `environmentRef`は表示・絞り込み用の参照でしかない。Environmentの削除・作成は`Bucket`に影響せず、`Bucket`も`Environment`を検証しない

### 2. CRDを置くNamespaceはProjectごとの専用Namespace（`proj-<project_id>-storage`）とする

Environment用のNamespace（`env-<environment_id>`）とは別にする。Project単位のRBAC・ResourceQuota（バケット数の上限）・一覧の絞り込みをNamespaceの境界で素直に表現できる。名前は49文字でDNS-1123ラベルの上限（63）に収まる。

Namespaceは`storage-admin`が初回のCreateBucket時にidempotentにensureする。Storage ServiceのServiceAccountには`namespaces`の`create`権限を付与する。`Bucket` CRDの書き込みがNamespaceの完成待ちで失敗する問題（[ADR-0059](0059-environment-crd-for-namespace-bootstrap.md)）を、Namespace作成だけは同期的に行うことで避ける（NetworkPolicy・ResourceQuotaのようなreconcile対象を持たないため）。

### 3. `storage-admin`がバケットのCUDを持ち、`storage-controller`が実体をreconcileする

- `storage-admin`（gRPC層）: `CreateBucket`/`GetBucket`/`ListBuckets`/`UpdateBucketPolicy`/`DeleteBucket`/`RestoreBucket`。いずれも`Bucket` CRDへの書き込み・読み取りで、SeaweedFSには触れない。独自Postgresは持たない（CRDが正、ADR-0003）
- `storage-controller`（`cmd/storage-controller`、controller-runtime）: `Bucket` CRDをwatchし、SeaweedFSの管理APIへバケット作成（バージョニング有効化込み）・ポリシー適用・削除を行う。**Orchestratorには置かない**（OrchestratorはStorageの存在を知らない）。gRPC層とreconcile層の分離は`build-admin`/`build-controller`と同じ理由による

上書き防止のためのバージョニング必須（[ADR-0065](0065-bucket-creation-owned-by-environment-reconciler-versioning-for-overwrite-protection.md) Decision 2）は、この`storage-controller`が強制する。バージョニングを無効にするAPIは提供しない。

### 4. 削除は論理削除＋猶予期間後のパージとし、Storage Service側で完結する

- `DeleteBucket`は`spec.deletionRequestedAt`をセットするだけで、データは消さない。`RestoreBucket`で猶予期間内は取り消せる
- `storage-controller`が`deletionRequestedAt`から既定7日（コード上の定数）経過後にCRDを削除し、finalizer（`paas.dev/bucket-purge`）でSeaweedFS上の実バケットをパージしてから外す
- Environmentの削除ではバケットに一切影響しない。[ADR-0068](0068-environment-deletion-via-hook-with-grace-period-bucket-purge.md)のバケット関連部分は本Decisionに置き換わる
- **`DeleteProject`のカスケード**: Project Serviceの`OnEnvironmentDeleted`と同型のフックとして`OnProjectDeleted(project_id)`を追加し、Storage Serviceへ通知する。Storage Serviceはそのprojectの全`Bucket`に対して論理削除をかける（猶予期間は通常の`DeleteBucket`と同じ）。Project Serviceが「K8sに触れない」不変条件は維持される

### 5. Environmentからバケットを使うには、明示的なRoleBindingを作る

権限の付与は従来どおり、Project管理者による`storage.data.*`のRoleBindingとWorkloadIdentityBinding（[ADR-0063](0063-workload-identity-federation-consolidated-in-iam.md)）で行う。Environmentがバケットを自動で用意・紐付けすることはない。「Environment + Bucket + RoleBinding」を一度に作りたい需要は、CLI/Web Consoleのテンプレートとして提供し、プラットフォーム本体の結合にはしない。

### 6. `GetStorageCredentials`のセッションポリシーはBucket単位とする

[ADR-0066](0066-storage-service-assumes-role-with-own-credentials-not-webidentity.md)の「当該Environmentのバケット」を「リクエストされた`Bucket`（同一Project内）」に読み替える。呼び出し元のprojectと`Bucket.spec.projectID`の一致確認と、バケット名・操作を限定するセッションポリシーの生成が、テナント分離の境界としてTDDの対象になる点は変わらない。

## Alternatives Considered

### Alternative 1: ADR-0065を維持し、既定バケットをopt-inにするだけ
- **Pros**: 変更が小さい
- **Cons**: EnvironmentReconcilerがStorageのAPIを呼ぶ結合が残る。バケットの寿命がEnvironmentに縛られる。テナントが複数バケットを持てない
- **Why not**: 「Storageを単独で使える」という要件を満たさない

### Alternative 2: バケットのメタデータを`storage-admin`専用のPostgresに持つ
- **Pros**: Projectを跨ぐ一覧・集計が容易
- **Cons**: 独自Postgresを持たない方針（省リソース優先、ADR-0003のCRDが正）から外れる。実体（SeaweedFS）とのreconcileもCRDの方が自然
- **Why not**: CRDで十分（ユーザー判断、2026-09-29）

### Alternative 3: 全Projectのバケットを単一のシステムNamespaceに置く
- **Pros**: Namespaceが増えない
- **Cons**: Project単位のRBAC・ResourceQuota・一覧の絞り込みをNamespaceの境界で表現できず、名前にProject IDを埋め込む規約に頼ることになる
- **Why not**: Projectごとの専用Namespaceの方が境界が明確（ユーザー判断、2026-09-29）

### Alternative 4: reconcileをOrchestratorに置く
- **Pros**: 常駐プロセスが増えない
- **Cons**: OrchestratorがStorage（SeaweedFS）を知る結合が復活する
- **Why not**: Storage Service単体で導入・運用できることが本ADRの目的

## Consequences

### Positive
- Storage ServiceがEnvironment/Application/Buildなしで単独に使える（オブジェクトストレージだけを必要とするProjectに提供できる）
- テナントが複数のバケットを持てる
- バケットのデータの寿命がEnvironmentの寿命から独立する
- EnvironmentReconcilerからStorage依存が消える

### Negative
- Projectごとに専用Namespaceが1つ増える（Storageを使うProjectのみ、遅延作成）
- `storage-controller`という新しいプロセスが増える
- Environmentを作ってもバケットは自動では付かない（テンプレートで補う）
- `storage-admin`にNamespace作成権限を持たせる必要がある

### Risks
- `storage-admin`が`namespaces`の`create`権限を持つのは広い権限である。作成するNamespace名を`proj-<project_id>-storage`形式にコード上で固定し、`storage-admin`が受け取るproject_idは認可（`storage.buckets.write`のCheckPermission）を通ったものに限る。実装時に、任意名のNamespaceを作れない経路になっていることをテストで確認する
- `OnProjectDeleted`フックの通知が失われると、削除済みProjectのバケットが残り続ける。ADR-0068と同様、定期スイープでProjectの実在を確認する経路の要否を実装時に検討する
- ~~Project内のバケット数の上限（ResourceQuota）の具体値は未決定~~: **2026-10-01に決定**。既定は**Projectあたり50バケット**（`count/buckets.paas.dev: 50`）。`storage-admin`がNamespaceと同時に`ResourceQuota`（`bucket-quota`）をidempotentに作り、既定値は`STORAGE_ADMIN_MAX_BUCKETS_PER_PROJECT`（Helm values）で変える。作成済みのQuotaは上書きしない（運用者がNamespaceのQuotaを直接編集して個別に引き上げる。Project単位の上書きAPI・CRDフィールドはv1では設けない）。主な外部サービスは100〜1万以上（アカウント単位）で、省リソース優先の方針から小さめの50で始め、必要に応じて引き上げる。論理削除の猶予期間（既定7日）中のBucketもパージまで件数に数える。超過は`RESOURCE_EXHAUSTED`で返す。SeaweedFSのcollection増加による実コストは未計測で、実測が出たら既定値を見直す
- `storage-admin`の`ResourceQuota`作成には`resourcequotas`の`create`権限が追加で必要（`namespaces`の`create`と同様、`bucket-quota`の名前・内容をコードで固定している）

## Related

- [storage-service-design.md](../design/storage-service-design.md)・[storage-service-implementation-todo.md](../todo/storage-service-implementation-todo.md): 本ADRを受けて2026-09-29にStorage Serviceの設計・実装TODOをApplication実行基盤から分離した
- [ADR-0065](0065-bucket-creation-owned-by-environment-reconciler-versioning-for-overwrite-protection.md): Decision 1を置き換える。Decision 2（バージョニング）は有効のまま
- [ADR-0068](0068-environment-deletion-via-hook-with-grace-period-bucket-purge.md): バケット関連部分を置き換える。Namespaceの後始末は有効のまま
- [ADR-0061](0061-storage-service-self-hosted-seaweedfs.md): Decision 2を置き換える
- [ADR-0059](0059-environment-crd-for-namespace-bootstrap.md): Namespace未作成時の扱いの踏襲元
- [ADR-0066](0066-storage-service-assumes-role-with-own-credentials-not-webidentity.md): セッションポリシーの対象がBucket単位になる
