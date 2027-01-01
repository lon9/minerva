# Task と Volume

最終確認: 2026-12-20（`feat/agent-platform` ブランチの `b37f023f9` 時点のコード）

エージェントの作業単位である Task（ADR-0157）が、期限や閉じる操作で Environment と資源を消す流れと、Task が Volume を所有する仕組み（ADR-0176）を図にします。
共通フローは [00-common-flows.md](./00-common-flows.md) を参照します。Volume の作成・マウントは application-admin（`VolumeService`）、Task を持つのは project-admin です。

## 先に押さえる構造

| 役割 | 担当 | 呼ぶ相手 |
|---|---|---|
| Task の作成・延長・クローズ、期限切れの検出、掃除の進行 | project-admin（`TaskService`、`TaskSweeper`） | IAM（外された agent の確認）、各サービスの `OnTaskClosed`、自身の `DeleteEnvironment` |
| `task_id` 付きの資源作成時に、Task が開いているかの確認 | 作成するサービス（`pkg/taskowner`） | project-admin の `CheckTaskOpen`（信頼済みサービスのみ） |
| Volume CRD の作成・削除、Task の Volume の掃除 | application-admin（`VolumeService`） | Project Platform（クォータ）、Kubernetes API |
| Volume CRD から PVC を作る | Orchestrator（`VolumeReconciler`） | Kubernetes API |

- Task は Project Service の DB（`projectrepo`）が正本です。Volume は CRD が正本です。
- Task が持てる資源は、Environment と、`TaskServicesBeforeEnvironments`（routing）、`TaskServicesAfterEnvironments`（pubsub、storage、secret、application）の資源です。

## Task の状態

`ACTIVE`（開いている）→ `CLOSING`（掃除中。失敗は理由つきで残り、再試行）→ `CLOSED`（90 日後に行を削除）。子 Task は親より長く生きられず、親を閉じると子も閉じます。

## 期限切れ・クローズから掃除まで

`TaskSweeper.Tick` が一定間隔で動きます。ロックを取れたインスタンスだけが進めます。ユーザーが `CloseTask` を呼ぶと即座に `CLOSING` にし、同じ掃除を行います。

```mermaid
sequenceDiagram
    autonumber
    participant S as project-admin (TaskSweeper)
    participant I as iam-admin
    participant N as notification-worker
    participant R as routing-admin
    participant E as 自身の DeleteEnvironment
    participant X as pubsub / storage / secret / application の admin

    S->>S: 期限切れの Task を CLOSING にする（監査 task.expired）
    S->>I: CheckRevokedMcpClients（agent が外されたか）
    I-->>S: 外された agent
    S->>S: その agent の Task を CLOSING にする（監査 task.agentRemoved）
    S-)N: task.expiring（期限が近い Task の作成者へ。送る前に印を付ける）
    loop CLOSING の各 Task
        S->>R: OnTaskClosed（一度でも有効化した場合のみ）
        S->>E: Task が持つ各 Environment を削除（通常の削除と同じ保護・フック）
        S->>X: OnTaskClosed（Environment が消えたあと、一度でも有効化した場合のみ）
        X-->>S: done / 残りあり / 拒否（ユーザーが直すべきこと）
    end
    S->>S: 全部 done なら CLOSED（監査 task.closed）。失敗は backoff で再試行し、理由を Task に残す
```

- 1 つのサービスが拒否しても、他のサービスには通知します（`OnTaskClosed` は拒否のあとも続けます）。
- 通知先は有効化の履歴（`ListEverEnabled`、2026-12-23 に確認）で決めます。無効化したサービスもデータを持つためです。
- 拒否は `DeletionBlocked` として Task に残ります。例えば Volume の削除保護や、他のワークロードからのマウントが原因です。
- Environment の削除は通常の `DeleteEnvironment` と同じ経路なので、削除保護はここでも効きます。

## Task が Volume を持つ

```mermaid
sequenceDiagram
    autonumber
    participant U as 利用者または agent
    participant AA as application-admin
    participant PA as project-admin
    participant PP as Project Platform
    participant K as ワークロードクラスタ apiserver
    participant O as Orchestrator

    U->>AA: CreateVolume(task_id, access_mode, size)
    Note over AA: 共通 B: volumes.write と volumes.delete を確認<br/>（Task が消すので、作る側に delete も要る）
    AA->>PA: CheckTaskOpen（作成前）
    AA->>K: 名前の重複、環境の容量、Project の件数を確認し、名前を予約
    AA->>PP: 件数のクォータを予約
    AA->>K: Volume CRD を作成（task_id をラベルに）
    AA->>PA: CheckTaskOpen（作成後にもう一度）
    Note over AA: その間に Task が閉じていたら、作った Volume を消す
    AA-->>U: Volume
    K-->>O: Volume CRD の変更
    O->>K: PVC を作る（READ_WRITE_MANY は RWX の StorageClass）
    O->>K: Volume の status を書く
```

Task が閉じるときの `OnTaskClosed` は `VolumeService.PurgeTask` を呼び、全ワークロードクラスタで Task の Volume を消します（上の図の application）。次の Volume は消さずに拒否として返します。

- 削除保護が付いている。
- Application や Job がマウントしている。

PVC は Volume の finalizer が外れてから消え、残りがあるうちは `done` になりません。

使用量は、application-admin の `VolumeUsageSource` が `volume_storage`（確保したサイズ）として Metering に渡します（[metering.md](./metering.md)）。

## 根拠

| 内容 | 場所 |
|---|---|
| Task の規則 | `services/project/task_service.go` の `CreateTask`、`CloseTask` |
| 掃除の進行 | `services/project/task_sweeper.go` の `Tick`、`cleanUp` |
| 通知する先と順序 | `services/project/task_resource_hook.go` |
| 外された agent の Task | `services/project/task_revoked.go` の `closeRemovedAgentsTasks` |
| Task の確認 | `pkg/taskowner/taskowner.go` の `Create`、`CheckOpen` |
| Volume の作成 | `services/application/volume_service.go` の `CreateVolume` |
| Volume の掃除 | `services/application/volume_task.go` の `PurgeTask` |
| PVC の作成 | `services/orchestrator/volume_reconciler.go` |
| 使用量 | `services/application/volume_usage_source.go` |
