# KV

最終確認: 2026-12-06（`feat/cache-service` ブランチの `bb938176` 時点のコード）

KV Service（`kv-admin`）と、実体の Valkey を作る Orchestrator の `KVStoreReconciler` の連携を図にします。
共通の認証・認可・記録は [00-common-flows.md](./00-common-flows.md) を参照します。設計は [kv-service-design.md](../../design/kv-service-design.md)、決定は [ADR-0154](../../adr/0154-kv-service-dedicated-valkey-per-kvstore-crd-no-persistence-in-v1.md) です。

## 先に押さえる構造

`kv-admin` は DB を持ちません。正本は、環境の Namespace にある **KVStore CRD** です（`services/kv/service.go` の `Service` のコメント）。

| 役割 | 担当 | 呼ぶ相手 |
|---|---|---|
| KVStore CRD と接続用 Secret の作成・更新・削除、停止・再開、資格情報の読み出し・再生成 | kv-admin（`KVService`） | IAM Authz、Project Service、Kubernetes API |
| KVStore CRD を Valkey の Deployment・Service に変換、状態の書き戻し、通知 | Orchestrator（`KVStoreReconciler`） | Kubernetes API、notification-worker |
| Application の Pod へ接続情報を渡す（`kv_refs` を `secretKeyRef` に展開） | Orchestrator（Application の Pod 生成） | Kubernetes API |

重要な点が 4 つあります。

- `kv-admin` と Orchestrator は **gRPC で互いを呼びません**。KVStore CRD と Secret を介して連携します。Valkey の Deployment を触るのは Orchestrator だけです。
- 接続用 Secret（パスワード・ACL・TLS）は **kv-admin が作ります**（`pkg/kvsecret`）。Orchestrator は Secret に触れません。
- 永続化はありません（`persistence` は `NONE` のみ）。**停止・プラン変更・パスワード再生成のいずれでも中身は失われます**。
- `kv-admin` は **通知を送りません**。監査ログだけを記録し、通知（`kv.provisioned`・`kv.failed`）は Orchestrator が送ります。

Environment を持つ RPC は、最初の kube 呼び出しの前に project-admin へクラスタを問い合わせます（[共通 E](./00-common-flows.md#共通-e-ワークロードクラスタの振り分け)）。以降の表の「他サービス呼び出し」には、この問い合わせを書いていません。

## RPC 一覧

### `KVService`（テナント向け）

| RPC | 認可（permission_key） | 他サービス呼び出し | 図 |
|---|---|---|---|
| CreateKVStore | `kv.stores.create` | Project Service（環境の確認）、Project Platform（クォータ） | [あり](#kvstore-の作成) |
| DeleteKVStore | `kv.stores.delete` | Project Platform（クォータ返却） | [あり](#kvstore-の削除) |
| RotateKVCredentials | `kv.credentials.rotate` | なし（Secret と CRD を書く） | [あり](#パスワードの再生成) |
| UpdateKVStore | `kv.stores.update` | Project Platform（大きくなる変更のときだけ） | 表のみ（制約は下記） |
| StopKVStore / StartKVStore | `kv.stores.stop` / `kv.stores.start` | なし（`spec.suspended` を書く） | 表のみ |
| ReadKVCredentials | `kv.credentials.read` | なし（Secret を読む）。呼び出しごとに監査 | 表のみ |
| GetKVStore / ListKVStores / GetConnectionInfo | `kv.stores.read` / `kv.stores.read` / `kv.stores.read` | なし（GetConnectionInfo はパスワードを返さない） | 表のみ |
| （内部）OnProjectServiceEnabled / DescribeCatalog / OnProjectDeleted / OnEnvironmentDeleted | 信頼済みサービス | Project Service ほか | [あり](#project--環境の削除時の後始末) |

UpdateKVStore の主な制約（`services/kv/service.go` の `applyChange`、`admitGrowth`）:

- 変えられるのは `display_name`・`plan`・`eviction_policy` で、`update_mask` で指定する。`suspended` は Stop / Start 専用。
- `plan` と `eviction_policy` の変更は Pod の作り直しを伴い、**中身が失われる**。
- クォータの確認はプランを大きくするときだけ行う（`admitGrowth`）。小さくするときは確認しない。

Operator 向けの `KVPlatformAdminService`（全 Project 横断の一覧・強制停止）は **置いていません**（設計書 9 章の未決 10。推奨は v1 では置かない）。

## KVStore の作成

`kv-admin` は、Namespace の用意を確認し、名前を予約し、上限とクォータを確認してから、Secret 2 つと KVStore CRD を書きます。Deployment を作るのは Orchestrator です。

```mermaid
sequenceDiagram
    autonumber
    participant U as 利用者
    participant KA as kv-admin
    participant PP as Project Platform
    participant K as ワークロードクラスタ apiserver
    participant O as Orchestrator<br/>(KVStoreReconciler)
    participant N as notification-worker

    U->>KA: CreateKVStore
    Note over KA: kv.stores.create を確認（共通 B）
    KA->>K: Environment の Namespace を確認（なければ作る）
    KA->>K: 名前を予約（Environment 内で一意）
    KA->>K: Project の KVStore を一覧して<br/>個数・合計 maxmemory の上限を確認
    KA->>PP: ReserveQuota（種別 kv、maxmemory を 64MiB 単位で換算）
    KA->>K: 接続用 Secret・サーバー用 Secret を作成
    KA->>K: KVStore CRD を作成
    KA->>K: Secret の owner を KVStore にする
    KA-->>U: KVStore（phase は Provisioning）
    O->>K: Deployment（replicas 1、Recreate）・Service を作成
    O->>K: status を Ready に更新
    O->>N: kv.provisioned（PROJECT スコープ）
```

- 途中で失敗したら、確保済みのクォータを返し、作った Secret・CRD を消し、名前の予約を解放します（`createReserved`）。
- 長い処理は待ちません。進捗は `GetKVStore` の `status` が正です。通知は再取得の合図です。
- `kv.failed` は、Deployment が進まず諦めたときに送ります。通知の本文に接続情報は入れません。

## KVStore の削除

```mermaid
sequenceDiagram
    autonumber
    participant U as 利用者
    participant KA as kv-admin
    participant PP as Project Platform
    participant K as ワークロードクラスタ apiserver
    participant O as Orchestrator<br/>(KVStoreReconciler)

    U->>KA: DeleteKVStore
    Note over KA: kv.stores.delete を確認（共通 B）
    KA->>K: KVStore CRD を削除
    KA->>PP: ReserveQuota（delta をマイナス）
    KA-->>U: 削除した旨と、参照中の ConfigRevision 名
    O->>K: Deployment・Service を削除し、Pod が消えるまで待つ
    O->>K: Finalizer を外す（Secret は owner 連鎖で消える）
```

- 削除保護はありません。誤削除でアプリが落ちる危険は、応答の `referencing_config_revisions`（`kv_refs` が指す ConfigRevision の名前）で知らせます。拒否はしません。
- 返却するのは、実際に削除を成功させた呼び出しだけです。並行する削除が `NotFound` になった場合は返却しません（二重返却の防止）。
- Orchestrator は Pod が消えるまで Finalizer を外しません。同じ名前で作り直した KVStore が古い Pod と出会わないためです。

## パスワードの再生成

```mermaid
sequenceDiagram
    autonumber
    participant U as 利用者
    participant KA as kv-admin
    participant K as ワークロードクラスタ apiserver
    participant O as Orchestrator<br/>(KVStoreReconciler)

    U->>KA: RotateKVCredentials
    Note over KA: kv.credentials.rotate を確認（共通 B）
    KA->>K: サーバー用 Secret を新しいパスワードに更新
    KA->>K: 接続用 Secret を更新
    KA->>K: spec.credentialsGeneration を 1 増やす
    KA-->>U: 参照中の ConfigRevision 名
    O->>K: Pod を作り直す（新しい ACL を読み込む）
```

- サーバー用 Secret を先に書きます。接続用が失敗しても、動いている Pod とクライアントは古いパスワードで一致したままで、もう一度呼べば完了します。
- Pod の再起動を伴うので **中身が失われます**。停止中のストアも再生成でき、再開時に新しいパスワードで起動します。
- 接続 Secret を `secretKeyRef` で読む Application は、Pod を作り直さない限り古い値のままです。

## 接続情報の注入（Application）

Config の `kv_refs` が KVStore の接続情報を Application に渡します（`database_refs` と同じ作法）。

- `services/config` が `kv_refs` を検証します。キーの重複や、`data`・`secret_refs`・`database_refs` との衝突を拒否します。
- Orchestrator が Application の Pod を作るとき、`kv_refs` を **KVStore 自身の接続 Secret への `secretKeyRef`** に展開します（`services/orchestrator/application_workload.go` の `kvRefEnv`）。値は API にもログにも出ません。
- Function への注入は、Orchestrator 側に実装がありません（設計書 6 章は Database と同じとしていますが、`kv_refs` を読むのは Application の Pod 生成だけです）。

## Project / 環境の削除時の後始末

`kv-admin` は `ServiceOperatorService` を持ち、Project Service の削除の連鎖（ADR-0068、ADR-0074）から呼ばれます。

| RPC | 動き |
|---|---|
| OnProjectServiceEnabled | `project.environments.reader` を自分に付与する（Environment のクラスタを引くため） |
| OnProjectDeleted | Project の全 KVStore を、全ワークロードクラスタで削除する。Finalizer 待ちの分も数え、残りがあるあいだ呼び出し側が再試行する。冪等 |
| OnEnvironmentDeleted | Environment の KVStore を削除し、クォータを返す。Namespace の削除はクォータを返さずに KVStore を消してしまうため、先にここで返す。すでに削除中の分は二重に返さない |

削除用の部品が配線されていないと、どちらの RPC も `FAILED_PRECONDITION` で明示的に失敗します。成功と報告すると、KVStore が動いたまま Project が消えるためです。

## 記録

- **監査**: `kv.stores.create` / `update` / `delete` / `stop` / `start`、`kv.credentials.read` / `rotate`。権限の拒否も記録します。秘密は載せません。
- **通知**: `kv.provisioned`（最初に Ready になったとき）、`kv.failed`。Orchestrator が PROJECT スコープで送ります。
- **クォータ**: 種別 `kv`。`maxmemory` を 64MiB 単位に換算した値を Project Platform の `ReserveQuota` で確保・返却します。個数と合計 `maxmemory` の静的上限は `kv-admin` 自身が見ます。
