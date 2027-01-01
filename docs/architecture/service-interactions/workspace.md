# Workspace

最終確認: 2026-12-20（`feat/agent-platform` ブランチの `b37f023f9` 時点のコード）

Workspace Service（`workspace-admin`）と、Pod を作る Orchestrator の `WorkspaceReconciler` の連携を図にします。Workspace に Volume を見せる部分と、Application の名前付きポートへ届かせる部分（ADR-0174）も含みます。
共通の認証・認可・記録は [00-common-flows.md](./00-common-flows.md) を参照します。設計は [workspace-design.md](../../design/workspace-design.md)、決定は ADR-0161、ADR-0174、ADR-0176 です。

## 先に押さえる構造

`workspace-admin` は DB を持ちません。正本は環境の Namespace にある **Workspace CRD** です（`services/workspace/service.go` の `Service`）。

| 役割 | 担当 | 呼ぶ相手 |
|---|---|---|
| Workspace CRD の作成・削除、コマンド実行、ファイルの出し入れ | workspace-admin（`WorkspaceService`） | IAM Authz、Project Service、Kubernetes API（exec を含む） |
| Pod と NetworkPolicy の作成、期限切れの削除、状態の書き戻し | Orchestrator（`WorkspaceReconciler`） | Kubernetes API |
| Application の ExternalName Service（名前で引ける別名）の作成 | Orchestrator（`ApplicationReconciler`） | Kubernetes API |

- `workspace-admin` と Orchestrator は gRPC で互いを呼びません。Workspace CRD を介して連携します。
- Environment を持つ RPC は、最初の kube 呼び出しの前に project-admin へクラスタを問い合わせます（[共通 E](./00-common-flows.md#共通-e-ワークロードクラスタの振り分け)）。
- exec は、そのクラスタの apiserver の `pods/exec` に直接つなぎます（`KubeExecutor`）。Pod の中の動きはすべて apiserver 経由で、Workspace の Pod へ inbound の通信路はありません。
- Pod の通信は既定で全拒否です。許可は作成時に 3 つに分かれ、それぞれ別の権限を要ります（下表）。

## RPC 一覧

| RPC | 認可（permission_key） | 他サービス呼び出し | 図 |
|---|---|---|---|
| CreateWorkspace | `workspace.workspaces.create`。加えて、internet なら `useInternet`、Volume を見せるなら `mountVolume`、Application に届かせるなら `useApplication` | Project Service（環境の確認） | [あり](#workspace-の作成) |
| DeleteWorkspace | `workspace.workspaces.delete` | なし（CRD を消す。Pod は owner 参照で消える） | 表のみ |
| ExecCommand / StartExec / GetExec / WriteFile / ReadFile | `workspace.workspaces.exec`。呼び出しごとに監査 | なし（apiserver の exec） | [あり](#コマンドの実行) |
| GetWorkspace / ListWorkspaces / ListWorkspaceImages | `workspace.workspaces.read` / `list` / `list` | なし | 表のみ |
| （内部）OnProjectServiceEnabled / OnProjectDeleted / OnEnvironmentDeleted / DescribeCatalog | 信頼済みサービス | IAM Platform、Kubernetes API | [あり](#project--環境の削除時の後始末) |

権限は上のとおり分けています。`useInternet`、`mountVolume`、`useApplication` は admin 階層で、既定のロール `workspace.operator` には入っていません。internet だけは `workspace.internetUser` で足せます（`services/workspace/permissions.go`）。

## Workspace の作成

`workspace-admin` は、入力の形、Volume、Application の状態を確かめ、名前を予約し、上限を確かめてから CRD を書きます。Pod を作るのは Orchestrator です。

```mermaid
sequenceDiagram
    autonumber
    participant U as 利用者
    participant WA as workspace-admin
    participant PA as project-admin
    participant K as ワークロードクラスタ apiserver
    participant O as Orchestrator

    U->>WA: CreateWorkspace(image, network, volumes, application_access)
    Note over WA: 共通 B: create を確認。<br/>internet / volumes / application_access があれば、それぞれの権限も確認
    WA->>WA: 入力の形、画像の許可リスト、TTL を検査
    WA->>PA: 環境の確認（Namespace が無ければ UNAVAILABLE）
    WA->>K: Volume を取得（Project 内、削除中でない、READ_WRITE_MANY）
    WA->>K: Application と active Release を取得（Ready、ポートを宣言している）
    WA->>K: 名前の予約（namereserve）と、Project 内の件数の確認
    WA->>K: Workspace CRD を作成
    WA-)WA: 監査ログ（workspace.create）
    WA-->>U: Workspace（phase = PROVISIONING）
    K-->>O: Workspace CRD の変更
    O->>K: deny の CiliumNetworkPolicy が環境にあるかを確認（無ければ待つ）
    O->>K: applicationAccess があれば NetworkPolicy を作る（下の図）
    O->>K: Pod を作る（gVisor、Volume は subPath 付きでマウント）
    K-->>O: Pod の状態
    O->>K: Workspace の status を書く（READY、または理由付きの FAILED）
```

- 件数の上限は Project あたり 10（`DefaultMaxWorkspaces`）で、予約はしません。数えるのは期限内の Workspace だけです。期限切れの削除は Orchestrator が行い、予約を返せないためです。
- Volume を見せるときの置き場所は、呼び出し側が選べません。`task_id` があれば `tasks/<task_id>`、無ければ `workspaces/<workspace_id>` で、他の Workspace のファイルは見えません。共有の `shared/` は読み取り専用で見せます（`volumeMounts`）。`task_id` は置き場所の名前にだけ使い、Task が Workspace を所有するわけではありません。
- Application に届かせる指定は 1 件につきポート 1〜4 個、Application は 4 件までで、作成後は変えられません。Application が AVAILABLE でない、active Release が無い、宣言したポートと違う、のいずれかなら FAILED_PRECONDITION で拒否します（`resolveApplicationAccess`）。
- Pod より先に NetworkPolicy を作るので、閉じすぎも開きすぎもない状態で Pod が起動します。

### Application への通信許可（ADR-0174）

`applicationAccess` を持つ Workspace には、Orchestrator が NetworkPolicy を次のとおり作ります。すべて Workspace の owner 参照付きで、Workspace と一緒に消えます。

```mermaid
flowchart LR
    W["Workspace の Pod<br/>paas.dev/workspace-id"]
    D["kube-system の kube-dns<br/>(UDP/TCP 53)"]
    A["Application の Pod<br/>(指定したポートだけ)"]
    W -- "egress: &lt;ws&gt;-egress" --> D
    W -- "egress: &lt;ws&gt;-egress" --> A
    W -. "ingress: &lt;ws&gt;-to-&lt;app&gt;<br/>(Application 側で許可)" .-> A
```

- Workspace の Pod には egress の NetworkPolicy を 1 つ作ります。DNS と、指定した Application のポートだけを許可します。
- Application ごとに ingress の NetworkPolicy を作ります。許可する相手は、その Workspace の Pod だけです。
- 環境の Cilium の egress 全拒否は、`paas.dev/workspace-access` ラベル付きの Pod を除外します。このラベルと `paas.dev/workspace-id` は、admission の `confine-workspace-pods` が固定します。
- Application が消えたあとの NetworkPolicy は、選ぶ Pod が無いので何も開きません。
- `ApplicationReconciler` は、ポートを持つ worker に、Application と同じ名前の ExternalName Service を作ります。`postgres:5432` のように名前で引けます。

## コマンドの実行

```mermaid
sequenceDiagram
    autonumber
    participant U as 利用者または MCP クライアント
    participant WA as workspace-admin
    participant PA as project-admin
    participant K as ワークロードクラスタ apiserver
    participant P as Workspace の Pod

    U->>WA: ExecCommand(workspace_id, command, timeout)
    Note over WA: 共通 B: exec を確認
    WA->>PA: 環境のクラスタを解決（共通 E）
    WA->>K: Workspace を取得（READY、期限内、削除中でないこと）
    WA->>K: pods/exec（timeout -s KILL N コマンド）
    K->>P: コマンドを実行
    P-->>K: stdout / stderr / 終了コード
    K-->>WA: ストリーム
    WA-)WA: 監査ログ（workspace.exec。コマンドも記録、失敗時は ERROR）
    WA-->>U: 出力（256KiB で打ち切り）、終了コード、timed_out
```

- コマンドは `timeout` で包みます。リクエストが終わってもコンテナ内のコマンドは止まらないため、コンテナ側で止めます。
- StartExec / GetExec は長いコマンド用です。WriteFile / ReadFile は 4MiB までで、書いたあとにサイズとハッシュを読み戻します。
- 状態が READY でない Workspace は FAILED_PRECONDITION（理由つき）で断ります。Pod が失われた Workspace は FAILED になり、ファイルも失われます。

## Project / 環境の削除時の後始末

| 契機 | 呼び出し元 | 処理 |
|---|---|---|
| Project の有効化 | project-admin → `OnProjectServiceEnabled` | 自サービスの principal に `project.environments.reader` を付与（クラスタの問い合わせに使う） |
| Project の削除 | project-admin → `OnProjectDeleted`（信頼済みサービスのみ） | 全クラスタの Workspace を削除。残りがあれば IN_PROGRESS、失敗は FAILED（RPC エラーにしない） |
| 環境の削除 | project-admin → `OnEnvironmentDeleted`（信頼済みサービスのみ） | その Namespace の Workspace を削除 |

## 根拠

| 内容 | 場所 |
|---|---|
| 作成、上限、予約 | `services/workspace/service.go` の `CreateWorkspace`、`checkLimit` |
| Volume の検査とマウント | `services/workspace/volume.go` の `checkVolumes`、`volumeMounts` |
| Application の検査 | `services/workspace/application_access.go` の `resolveApplicationAccess` |
| 権限の分け方 | `services/workspace/connect_server.go` の `CreateWorkspace`、`permissions.go` |
| exec | `services/workspace/exec.go` の `run`、`executor.go` の `KubeExecutor` |
| Pod の作成と期限 | `services/orchestrator/workspace_reconciler.go` の `reconcile`、`start` |
| NetworkPolicy | `services/orchestrator/workspace_access.go` の `buildWorkspaceAccessPolicies`、`ensureAccessPolicies` |
| ExternalName Service | `services/orchestrator/application_workload.go` の `buildNameAlias` |
| 後始末 | `services/workspace/service_operator_server.go`、`cleanup.go` |
