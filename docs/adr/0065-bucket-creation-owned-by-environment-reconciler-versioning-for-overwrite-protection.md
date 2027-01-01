# ADR-0065: テナント向けバケットの作成主体はEnvironmentReconciler単独とし、上書き防止はSeaweedFSのバージョニングで担保する

**Date**: 2026-09-28
**Status**: accepted (Decision 1 は [ADR-0072](0072-bucket-as-independent-project-scoped-crd-decoupled-from-environment.md) で置き換え。Decision 2 のバージョニングは有効)
**Deciders**: lon9, Claude

## Context

[application-execution-design.md](../design/application-execution-design.md) 10章で、バケットの実体・作成主体について2つの記述が並立していることを指摘していた。

1. `EnvironmentReconciler`がEnvironmentと1:1のバケットをensureする（[ADR-0061](0061-storage-service-self-hosted-seaweedfs.md) Decision 2）
2. `storage-admin`がBucketの参照・ポリシー管理（作成/削除を含む）を持つ、という2章の記述

SeaweedFSへバケットを作る主体が2つ存在すると、どちらが先に作るか・二重作成時の競合解決をどう扱うかという問題が生じる。

また[ADR-0051](0051-audit-archive-uses-storage-write-role-not-dedicated-permission.md) Decision 3は`storage.data.write`から上書き権限を除く方針を決めているが、S3互換APIの`PutObject`は既存キーを上書きできるため、権限の分離だけでは上書きを防げない。バケットのバージョニングまたはObject Lockが必要だが、SeaweedFSでの対応状況が未確認だった。

調査の結果、SeaweedFSはS3 APIとしてバージョニング（`.versions`サブディレクトリに旧バージョンを保持、逆順タイムスタンプでバージョンID生成）とObject Lock/WORM（保持期間・リーガルホールド）の両方をネイティブ実装していることを確認した。ただし両方を同時に有効化した場合の既知の互換性バグ（バージョン一覧にディレクトリのプレースホルダーキーが混入する、条件付き書き込みが壊れる）が報告されている。

## Decision

### 1. バケット作成の唯一の主体はEnvironmentReconcilerとする

`EnvironmentReconciler`が、Namespace/ResourceQuota/NetworkPolicyの払い出しと同じreconcile loopの中でSeaweedFSへバケット作成をensureし、`Environment.status.bucketCreated`/`BucketReady` conditionを更新する（実装は[application-execution-implementation-todo.md](../todo/application-execution-implementation-todo.md) Phase 4）。

`storage-admin`はバケットのCUDを持たない。

- `GetBucket`/`ListBuckets`は独自の永続化を持たず、Environment CRD（cluster-scoped、K8s API経由の読み取り）を情報源として応答を組み立てる。**Storage Serviceは独自Postgresを持たない**（[application-execution-design.md](../design/application-execution-design.md) 7章の未確定事項を解決）
- `UpdateBucketPolicy`のみ実際にSeaweedFSへの書き込みを行う（バケット作成そのものとは別軸の操作として残す）
- `CreateBucket`/`DeleteBucket`はv1では提供しない。**テナントはEnvironmentの既定バケット以外を作成できない**（YAGNI、[application-execution-design.md](../design/application-execution-design.md) 6章の未確定事項を解決）。将来複数バケットの需要が出た時点で別途設計する

### 2. 上書き防止はバケットバージョニングで担保し、Object Lockは導入しない

`EnvironmentReconciler`はバケット作成時にSeaweedFSのバージョニングを既定で有効化する。

- `storage.data.write`（`PutObject`）は常に新バージョンを作成し、既存バージョンは保持される。これにより「上書き」に見える操作も実際にはデータを破壊しない
- `storage.data.delete`は、バージョンの完全な削除（`DeleteObject`/`DeleteObjectVersion`によるオブジェクト・旧バージョンの実削除）に対応する権限とする
- Object Lock（WORM、リーガルホールド）はv1では導入しない。今回の要件は「上書きによる意図しないデータ消失の防止」であり、コンプライアンス用途の不可逆な保持義務（WORM）はオーバースペックである。加えてバージョニングとObject Lockを同時に使う既知の互換性バグを踏まない
- 保存コスト増（不要になった旧バージョンの扱い）はライフサイクルルールの設計として別途の課題に残す（[application-execution-design.md](../design/application-execution-design.md) 10章）

## Alternatives Considered

### Alternative 1: `storage-admin`がバケット作成を担当し、EnvironmentReconcilerはensure呼び出しのみ行う
- **Pros**: バケット管理ロジックが`storage-admin`に閉じる
- **Cons**: reconcile loopの中からgRPC呼び出しを行うことになり、Namespace/ResourceQuota生成（K8s APIへの直接書き込み）という既存パターンから外れる。`storage-admin`未起動時にEnvironmentReconcilerがブロックされる新たな依存が生まれる
- **Why not**: Namespace/ResourceQuota/NetworkPolicyと同じ「Orchestratorが直接バックエンドAPIを叩く」パターンに揃える方が一貫している

### Alternative 2: バケット用の独立Namespace-scoped CRDを新設する
- **Pros**: バケットのライフサイクルをCRDのstatus/conditionとして独立に表現できる
- **Cons**: 1 Environment : 1 バケットという単純な関係にCRDを1つ追加する必要性が薄い
- **Why not**: YAGNI。Environment CRDの`status`に直接持たせれば十分（3.1節で既にそう設計されている）

### Alternative 3: Object Lock（WORM）で上書き防止を担保する
- **Pros**: コンプライアンス要件が将来発生した場合にも対応できる
- **Cons**: バージョニングとの同時使用に既知の互換性バグがある。保持期間・リーガルホールドの管理という運用上のオーバーヘッドが本要件に対して過剰
- **Why not**: 「上書きによるデータ消失防止」にはバージョニングで十分

## Consequences

### Positive
- バケット作成主体が1つに定まり、二重作成の競合を考慮する必要がなくなる
- `storage-admin`がステートレスになり、独自Postgresを持たない
- 上書き防止がSeaweedFSの標準機能（バージョニング）だけで実現でき、追加のポリシー機構が要らない

### Negative
- テナントは追加バケットを持てない（複数バケットが必要になった時点で別途RPC追加が要る）
- バージョニングにより保存コストが増える（旧バージョンのライフサイクル管理は未設計のまま残る）

### Risks
- EnvironmentReconcilerが停止しているとバケットが作られない状態になりうる。ADR-0059のNamespace未作成時と同様、`BucketReady` conditionで可視化する
- バージョニング有効化後の`storage.data.delete`（旧バージョンの実削除）の権限境界はテナント分離に関わるため、実装時のTDDで網羅する

## Related

- [ADR-0051](0051-audit-archive-uses-storage-write-role-not-dedicated-permission.md): 上書き防止方針の起点
- [ADR-0059](0059-environment-crd-for-namespace-bootstrap.md): reconcile loopでのensureパターンの踏襲元
- [ADR-0061](0061-storage-service-self-hosted-seaweedfs.md): 本ADRが解決する未確定事項の出所
