# 作業場所（Workspace）設計

決定は[ADR-0161](../adr/0161-workspaces-are-gvisor-pods-run-over-kube-exec-with-no-network.md)（proposed）。根拠の実測は[agent-workspace-spike-results.md](../spikes/agent-workspace-spike-results.md)。10章の順序1〜5を実装した（2026-12-13）。

この文書のうち、ADR-0161の「決定」と8章の値に無い名前と数値は提案であり、実装の前に確認する。

## 1. 範囲

作業場所は、エージェントが検証のためにコマンドを実行し、ファイルを出し入れする隔離環境である。

通信は既定で全て止め、選んだ作業場所だけインターネットへ出られる（5章）。

v1に含めないもの: 停止と再開、ファイルの永続化、宛先を絞った許可、対話的な端末、port-forwardや公開URL、ウォームプール。

## 2. 構成

| 部品 | 置き場所 | 役割 |
|---|---|---|
| `workspace-admin`（新しいサービス`workspace`） | Platform | `WorkspaceService`、認可、クォータ、CRDの読み書き、exec。Postgresなし |
| `WorkspaceReconciler` | 各ワークロードクラスタのorchestrator | `Workspace` CRDからPodを作り、状態を返し、期限で削除する |
| `Workspace` CRD | Environment Namespace | 望む状態 |

`workspace-admin`は、KVと同じ型で、Project Serviceの`cluster_id`から引いたワークロードクラスタへ書き、execもそのクラスタのAPIサーバーへ行う。

## 3. `Workspace` CRD

- IDは`ws-`＋10文字（`pkg/workloadid`に足す）。Pod名もIDと同じにする。execの制限（6章）がこの接頭辞に依存する
- ラベルは`paas.dev/project-id`、`paas.dev/environment-id`、`paas.dev/workload-kind=workspace`、`paas.dev/workspace-network`（`none`／`internet`）。Podには、これに加えて`paas.dev/workspace-id`（Workspace名）と、`applicationAccess`がある時だけ`paas.dev/workspace-access=true`が付く（[ADR-0174](../adr/0174-workspace-reaches-only-named-application-ports-in-its-environment.md)）
- `spec`: `name`（不変、Environment内で一意）、`displayName`、`image`、`plan`、`network`（`None`が既定、`Internet`。不変）、`applicationAccess`（同じEnvironmentのApplicationの名前・id・ポートの組、最大4。不変。ADR-0174）、`volumes`（見せるVolumeのid・マウント先・subPath・読み取り専用か、最大4マウント。不変。ADR-0176）、`expireTime`（必須）
- `status`: 共通の`ResourceStatus`（[ADR-0136](../adr/0136-resources-report-one-common-status-and-a-single-terminal-state-rule.md)）。`phase`は`Provisioning`／`Ready`／`Failed`／`Deleting`

Podが失われた場合（ノードの停止など）は作り直さず`Failed`にする。作り直すと、ファイルの消えた環境を同じものとして使わせてしまう。

## 4. Pod

- `runtimeClassName: gvisor`、非root、`capabilities.drop: [ALL]`、`allowPrivilegeEscalation: false`、`seccompProfile: RuntimeDefault`
- `runAsUser`を固定する。rootで動く前提のイメージも非rootで起動する
- `automountServiceAccountToken: false`、`enableServiceLinks: false`。Secret、Config、projected tokenをマウントしない
- `restartPolicy: Never`。コマンドは待機だけで、イメージの`ENTRYPOINT`は使わない
- 作業ディレクトリは`emptyDir`（`sizeLimit`あり）。`ephemeral-storage`のrequestとlimitを持つ
- イメージは、`sh`、`sleep`、`timeout`と、ファイル転送に使う`cat`、`head`、`wc`、`sha256sum`、`mkdir`、`tail`、`date`を持つこと

**使えるイメージ。** 次の2つだけを受け付ける。

- プラットフォームが用意する固定の一覧（Helmの値で運用者が指定する）
- そのProjectのRegistryのイメージ（`<registryHost>/<project_id>/…`）。他のProjectの共有イメージ（ADR-0132）はv1では受け付けない

判定は、Buildの`existing_image`と同じ`OwnRegistryImageProject`で行う。タグでの指定も認め、pullの認証はApplicationと同じ経路を使う。

必要なコマンドが無いイメージは、後のexecの失敗ではなく、作業場所の`Failed`として返す。待機のコマンドが最初に`sleep`、`timeout`、`cat`、`head`、`wc`、`sha256sum`、`mkdir`、`tail`、`date`の有無を確かめて、無ければ理由を出して終了し、`WorkspaceReconciler`がPodの状態から理由を写す。`sh`が無い場合は、コンテナの起動の失敗として同じく写す。`wait_for_resource`はこの理由を返す。

## 5. 通信

| `spec.network` | 外向き | 内向き |
|---|---|---|
| `NONE`（既定） | 全て拒否（DNSも） | 全て拒否 |
| `INTERNET` | 公開インターネットと、kube-dnsへの53番 | 全て拒否 |

`EnvironmentReconciler`が各Environment Namespaceに次を置く。

**拒否（`CiliumNetworkPolicy`）。** 拒否は許可より優先される。`egressDeny`の対象は`NotIn`で選ぶので、ラベルが無いPodも閉じる。

```yaml
# 全ての作業場所: 内向きを拒否
spec:
  endpointSelector: {matchLabels: {paas.dev/workload-kind: workspace}}
  ingressDeny: [{fromEntities: [all]}]
---
# internet以外の作業場所: 外向きを拒否
spec:
  endpointSelector:
    matchLabels: {paas.dev/workload-kind: workspace}
    matchExpressions: [{key: paas.dev/workspace-network, operator: NotIn, values: [internet]}]
  egressDeny: [{toEntities: [all]}]
```

**有効化。** orchestratorの`PLATFORM_WORKSPACES_ENABLED`（Helmの`workspacesEnabled`）で、拒否と`INTERNET`の許可を置き、`WorkspaceReconciler`を動かす。除外は無効でも常に掛ける。

**`application_access`の許可（ADR-0174）。** Cilium拒否は許可に勝つため、`paas.dev/workspace-access=true`のPodは外向きの拒否の対象から外す（内向きの拒否は変えない）。代わりに、Workspaceごとに、Workspaceを所有者とするNetworkPolicyを`WorkspaceReconciler`がPodより先に作る: 作業場所側のegress（kube-dnsの53番と、指定したApplicationのPodの指定したポートのTCPだけ。同じNamespaceのみ）と、Applicationごとのingress（そのApplicationのPodに、この作業場所のPodから指定したポートのTCPだけ）。Workspaceが消えると、ポリシーも所有者の連鎖で消える。作業場所からは、Applicationの名前をホスト名にして届く（`postgres:5432`）。Serviceの名前はApplicationのidなので、`ApplicationReconciler`が、ポートを持つworkerに、名前を同じNamespaceのServiceのidへ引くExternalName Serviceを足す（Functionと同じ手法）。同じ名前の別のServiceがあるときは触らず、idで届く。Applicationが先に消えた場合、ポリシーは何も選ばないので何も開かない。

**除外。** Environmentの既存の許可ポリシー（DNS、インターネット、同じNamespace、Storage、minervaの入り口、Registry、Functionの内部URLなど）は、全て作業場所のPodを対象から外す。外さないと`INTERNET`の作業場所が、同じEnvironmentのPodやminervaの入り口にも出られる。`EnvironmentReconciler`が作る全ての許可ポリシーが除外していることを、テストで確かめる。`workload-rbac`のクラスタ全体の許可（`tenant-public-ingress-egress`）も除外する。

**`INTERNET`の許可。** `paas.dev/workspace-network: internet`のPodだけを対象に、次を許可する`NetworkPolicy`を足す。

- `allow-egress-internet`と同じ範囲（プライベート、リンクローカル、共有アドレス、IPv6のULA、`PLATFORM_EGRESS_DENY_CIDRS`を除く`0.0.0.0/0`と`::/0`）。ポート限定で許可する宛先（`PLATFORM_EGRESS_PORT_LIMITS`）は足さない
- kube-dnsへの53番

`WorkspaceReconciler`は、必要なポリシーがあることを確かめてからPodを作る。execとファイル転送はkubelet経由なので影響を受けない。

## 6. 権限

| 権限キー | できること |
|---|---|
| `workspace.workspaces.read`／`list` | 状態を読む |
| `workspace.workspaces.create`／`delete` | 作る、消す |
| `workspace.workspaces.exec` | コマンドの実行、ファイルの読み書き |
| `workspace.workspaces.useInternet` | `network: INTERNET`で作る（`create`に加えて要る） |
| `workspace.workspaces.useApplication` | `application_access`を付けて作る（`create`に加えて要る。`INTERNET`と併用するなら両方要る） |
| `workspace.workspaces.mountVolume` | `volumes`を付けて作る（`create`に加えて要る。書き込める共有領域は隔離の穴になるため分ける） |

`get`／`list`はreader、`delete`はwriter、`create`／`exec`／`useInternet`／`useApplication`／`mountVolume`はadminの段に置く（writerに自動では含めない）。定義済みのロールは、`workspace.operator`（get、list、create、delete、exec）と`workspace.internetUser`（useInternet）の2つ。

クラスタ側では、`workspace-admin`のServiceAccount（別クラスタではPlatformのユーザー名）に`pods/exec`の`create`と`pods`の`get`を与え、ValidatingAdmissionPolicyで次に限る。

- 操作は`CONNECT`、サブリソースは`exec`だけ（`attach`と`portforward`は拒否）
- Namespaceが`env-`で始まり、Pod名が`ws-`で始まる

execの制限はPodの名前で、5章の拒否はラベルで選ぶ。名前だけが合いラベルの無いPodは、execの対象になるのに通信が開く。そのため、同じValidatingAdmissionPolicyで次も拒否する（`env-*`の`ws-`で始まるPod）。

| 操作 | 拒否する条件 |
|---|---|
| `CREATE` | 作成者がorchestratorでない、`paas.dev/workspace-id`がPod名と違う、`paas.dev/workspace-access`が`true`以外、`paas.dev/workload-kind=workspace`が無い、または`paas.dev/workspace-network`が`none`／`internet`でない |
| `UPDATE`（作成者を問わない） | `paas.dev/workload-kind`、`paas.dev/workspace-network`、`paas.dev/workspace-access`、`paas.dev/workspace-id`のどれかの値が変わる、または無くなる |

orchestratorのPodの権限は`get`／`list`／`watch`に`create`と`delete`を足し、同じ内容を扱うValidatingAdmissionPolicy（`confine-workspace-pods`、実装済み）で「orchestratorが直接作成・削除できるPodは、`env-*`の`ws-`で始まるものだけ」に限る。`CONNECT`の制限は`workspace-admin`と一緒に足す。

## 7. API（`paas.workspace.v1.WorkspaceService`）

| RPC | 内容 |
|---|---|
| `ListWorkspaceImages` | 使える固定のイメージの一覧と、Projectのレジストリの接頭辞を返す |
| `CreateWorkspace` | `name`の一意性で二重作成を防ぐ |
| `GetWorkspace`／`ListWorkspaces` | `wait_for_resource`で`Ready`を待てる |
| `DeleteWorkspace` | 削除系 |
| `ExecCommand` | コマンドを実行し、終了コードと出力を返す（短いコマンド用。最大45秒） |
| `StartExec`／`GetExec` | 長いコマンドを開始し（最大2時間）、状態と出力を、オフセットを指定して取得する |
| `WriteFile`／`ReadFile` | 作業ディレクトリ配下のファイルを書く、読む |

**実行の打ち切り。** クライアントの中断では中のコマンドが止まらないので、`workspace-admin`が必ず`timeout`で包んで実行する。MCPの1回の呼び出しに収まるよう、時間の上限は既定30秒・最大45秒とする。長い処理は`StartExec`で始め、`GetExec`で読む（ADR-0173）。

**Volumeのマウント（ADR-0176）。** `volumes`で、同じEnvironmentのRWX（`READ_WRITE_MANY`）のVolumeを最大2つ見せられる。Volumeは同じProjectのもので、削除中でないこと。RWOは1つのノードに固定されて誰とも共有できないので拒否する。見せる場所は呼び出し側が選べない。`task_id`があれば`tasks/<task_id>`、無ければ`workspaces/<workspace_id>`をsubPathにして`mount_path`へ書き込み可で、Volume全体の`shared/`は`shared_mount_path`へ読み取り専用で見せる。他の作業場所のファイルは見えない。`task_id`は置き場所の名前にだけ使い、Taskが作業場所を所有するわけではない。ただし同じProjectの開いているTaskでなければ、作成の前後の確認で拒否する（`FAILED_PRECONDITION`。2026-12-24）。マウント先に`/proc`、`/sys`、`/dev`、`/etc`、`/var/run`と、作業ディレクトリの`/workspace`は使えない。

**非同期のexec（`StartExec`／`GetExec`）。** 状態はサーバーに持たず、作業場所の中の`/tmp/.minerva/exec/<exec_id>/`（`out`、`err`、`status`）に置く。`workspace-admin`が再起動しても続き、作業場所の削除と一緒に消える。`StartExec`は`timeout`で包んだコマンドをバックグラウンドで起動して`ex-`＋12桁の16進を返す（既定10分、最大2時間）。`status`は終了後に最後に作るので、あれば出力は揃っている。`GetExec`は`wait_seconds`（最大30）だけ`status`を待ち、`stdout_offset`／`stderr_offset`から各256KiBまでを返す。続きは返した`*_next_offset`で読む。UTF-8の途中で切れた文字は次の読み取りに回す。`exec_id`は正規表現で検証し、パスの一部にならないようにする。コマンドの行は`StartExec`で監査に残し、`GetExec`は記録しない。取り消しは無く、`timeout`か作業場所の削除で止まる。イメージには`tail`と`date`も要る（待機のコマンドが確かめる）。出力はディスク（プランの上限）を使う。

**大きさの上限。** 出力は標準出力と標準エラーがそれぞれ256KiBまでで、超えたら切り詰めたことを返す。ファイルは1回4MiBまで。MCPでは、返した内容がそのままLLMの文脈に入る。

**書き込みの照合。** `WriteFile`は、大きさを指定して受け取り（`head -c`）、書いた後に大きさとハッシュを送った内容と照合して、違えばエラーを返す。execの標準入力は途中で欠けても成功になることがある（[スパイク結果](../spikes/agent-workspace-spike-results.md)）。

**実行の打ち切りの見分け方。** `timeout`の終了コードは実装で異なる（coreutilsは124、busyboxは143）ため、終了コードだけで時間切れと判断しない。

**パス。** 作業ディレクトリからの相対パスだけを受け付ける。コマンドの文字列に埋め込まず、引数として渡す。

**監査。** `ExecCommand`は、作業場所のID、終了コード、コマンドの行（引数の列。4KiBで切り詰め、切り詰めたことを残す）を記録する。標準出力と標準エラーは記録しない。`WriteFile`と`ReadFile`はパスと大きさを記録し、内容は記録しない。MCPの`ExecCommand`の説明には、秘密を引数に書かずファイルで渡すことを書く。

**再試行。** `ExecCommand`は送り直すと二度実行する。影響は作業場所の中に限られる。

**MCP。** `ExecCommand`、`WriteFile`、`ReadFile`は書き込みの同意を要する（今の規則で読み取り扱いになるのは`Get`／`List`／`Query`／`Peek`で始まるRPCだけである。`ReadFile`はexecの権限を使うので、そのままにする）。確認（elicitation）が要る削除系にはしない（無人で使えなくなるため。影響は作業場所の中に限られる）。

## 8. 期限と上限

| 項目 | 初期値（2026-12-13決定） |
|---|---|
| 期限 | 必須。既定1時間、最長24時間 |
| プラン | `ws.small`（0.5 CPU、512Mi、ディスク2Gi）、`ws.medium`（1 CPU、1Gi、ディスク4Gi）、`ws.large`（4 CPU、8Gi、ディスク20Gi。EnvironmentのQuotaの既定では1個で使い切るので、Quotaを上げて使う。[ADR-0173](../adr/0173-workspace-constraints-are-relaxed-except-the-safety-base-and-a-large-plan-is-added.md)） |
| 同時の数 | EnvironmentのQuota（Pod、CPU、メモリ、ephemeral-storage）と、Projectの作業場所の数 |

Projectの作業場所の数（既定10、`WORKSPACE_ADMIN_MAX_WORKSPACES`）は、CRDを数えて確かめる。Helmの`config.maxWorkspaces`で上げられ、数を上げてもEnvironmentのQuotaが先に止める。同時の作成では超えることがあり、超えた分はEnvironmentのQuotaが止める。クラスタの容量クォータ（[ADR-0097](../adr/0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)）には数えない。

期限は、Taskを使わないEnvironmentでも片付くように、作業場所自身が持つ。Taskが所有するEnvironmentでは、Environmentの削除でも消える（[ADR-0157](../adr/0157-tasks-are-project-service-resources-and-clean-up-what-they-own.md)）。

何もしていないgVisorのPodは約24MB（このほかshimが約8MB）を使う。起動は約1秒（イメージ取得済み）。

## 9. agent-sandboxへ移る場合

公開するAPIに、PodやCRDの形、agent-sandboxの概念を出さない。移る場合に変わるのは主に`WorkspaceReconciler`で、ラベル、拒否のポリシー、execの経路はそのまま使う。`ws-`で始まるPod名は、`Sandbox`の名前を`ws-`で始めれば保てる。停止と再開、ウォームプールが必要になった時に見直す（ウォームプールはNamespaceごとに待機Podが要る）。

## 10. 実装の順序

1. 確認: マルチクラスタでのexec、拒否ポリシーの反映の速さ、`INTERNET`のポリシーで公開インターネットだけに出られること
2. CRD、`WorkspaceReconciler`、拒否ポリシー
3. `workspace-admin`と権限、admission policy
4. proto、3言語のSDK、CLI、MCPの説明（`Instructions`）
5. Console、計量、監査

Consoleは一覧と削除だけを持つ。作成、コマンドの実行、ファイルの読み書きは、CLI、SDK、MCPで行う。

Project・Environmentの削除、Project Serviceの「有効なサービス」、クォータ、Helm chart、Kindスタックへの追加は、KV Serviceと同じ手順で行う。
