# ADR-0136: リソースは共通の `ResourceStatus`（粗い列挙＋理由＋文）で状態を返し、終端状態を1つの規則で判定する

**Date**: 2026-11-18
**Status**: accepted
**Deciders**: lon9

## Context

「使えるか、失敗したか、理由は何か」の表し方がサービスごとに違う。列挙だけを持つもの（Build、Release、Database、Project、Routing、Pub/Sub、Job実行）、`conditions` だけを持つもの（Application、Function、Job、Bucket）、両方を持つもの（Build、Release）があり、理由が無いもの（Topic、Subscription）や、`PENDING` の理由が読めないもの（Release）がある。CLI・SDK・Console・MCP・`apply` がリソースごとに判定を書いており、Applicationの失敗がConsoleで「準備中」と出たのも、この判定の分散による（PX-03、PX-07、PX-15、PXV-01）。

[ADR-0102](./0102-provisioning-progress-ui-uses-get-as-truth-and-notifications-as-refetch-signal.md) は状態の正本をCRDの `status` と定めている。この決定はその読み出し側の形を決める。初回リリース前で互換は要らない（DES-16、2026-11-18 に「全面的な作り直し」と決定済み）。

## Decision

1. **状態を持つリソースは `paas.common.v1.ResourceStatus status` を1つ持つ。** 中身は `phase`（粗い列挙）、`reason`（機械可読、PascalCase。例 `ProgressDeadlineExceeded`）、`message`（人が読む文）の3つ。リソースごとの `phase` / `state` の列挙は廃止し、置き換える。
2. **`phase` は6値。** `IN_PROGRESS`（準備中・実行中・待機中）、`AVAILABLE`（利用可能・成功）、`FAILED`、`STOPPED`（意図して動いていない、役目を終えた、またはまだ何もデプロイされていない。理由は `Suspended`、`Superseded`、`NoActiveRelease`、`NoActiveVersion`）、`DELETING`、`DELETED`。細かい区別は `reason` に載せる（`AwaitingPromotion`、`RollingOut`、`Superseded`、`Suspended`、`PendingDNS` など）。
3. **終端状態は1つの規則。** `AVAILABLE`、`FAILED`、`STOPPED`、`DELETED` は「落ち着いた」状態、`IN_PROGRESS` と `DELETING` は進行中。待機の関数、CLIの `--wait`、Console、MCP、`apply` は、この規則だけで判定し、リソースごとの列挙を見ない。判定はSDKの `status.Settled` / `status.Failed` の1か所に置く。
4. **`conditions` は詳細として残してよいが、契約ではない。** `conditions` を持つリソースは、`status` をサーバー側で `conditions` から導出して返す。クライアントは `status` だけで判定する。`conditions` だけのリソース（Application、Function、Job、Bucket）にも `status` を足す。
5. **一度 `AVAILABLE` だった後に壊れたときは、利用者の対応が要るかで分ける。** 自動で回復中なら `IN_PROGRESS`（例 `Reconciling`）、要対応なら `FAILED`。
6. **`IN_PROGRESS` の理由は必ず返す。** 人の操作を待つ状態（Releaseの `promote` 待ち）は `IN_PROGRESS` ＋ `AwaitingPromotion`。CLIは、この理由のときに「進まない」ことを案内する（IMP-37の方針）。
   - **追記（2026-12-13）。** 待っても終わらない状態は、SDK・Console・`wait_for_resource`が打ち切る。起動に失敗するコンテナの理由に加え、`DELETING`の`DeletionBlocked`と`AwaitingOperator`を含める（固定データは`sdk/testdata/blocked.json`）。呼び出し側の次の操作を待つ`AwaitingPromotion`、`AwaitingProvisioning`、`NoWorkloadServiceEnabled`は、SDKでは失敗にせず、`wait_for_resource`だけが`BLOCKED`を返す。
7. **一回きりのリソース**（Build、Job実行、Backup）は、成功を `AVAILABLE`、`SKIPPED` を `STOPPED`（`reason=Skipped`）で表す。

8. **例外: Project の `state` は残し、`status` を足す。** Project の `state`（ACTIVE / DELETE_REQUESTED / DELETING / DELETED）は、IAMの認可（削除要求中のアクセス制限）と `ProjectStateChanged` の購読側が判断に使うため、粗い列挙に置き換えない。`Project`・`ProjectDeletionSummary`・`GetProjectDeletionResponse` に `status` を足し、利用者向けの表示と待機はこちらを見る。削除タスクの `state`（PENDING / IN_PROGRESS / DONE / FAILED / SKIPPED）も、運用者の retry / skip の操作が依存するため残す。
9. **Database は `phase` の型だけを置き換える。** `DatabaseStatus` は `endpoint` やバックアップの時刻も持つため、`phase` を `ResourcePhase` にし、`reason`・`message` は同じ場所に残す。
10. **GitHub連携の `state` は対象外。** GitHubが最後に伝えた外部の事実（Active / Suspended / Deleted）を写したもので、プラットフォームが進めるリソースの進捗ではなく、「進行中」や「失敗」を持たない。`GitHubInstallationState` はそのまま残す。
11. **追記（2026-12-25、[ADR-0184](0184-public-names-follow-one-rule.md)）。** サービスの有効化（旧 `ServiceEnablementState`）と、ワークスペースのコマンド実行（旧 `ExecState`）も `status` で返す。コマンド実行は、終了コードによらず、終われば `AVAILABLE`（`reason=Exited`）、時間切れは `FAILED`（`reason=TimedOut`）とする。コマンドの成否は `exit_code` で見る。

### リソースごとの対応

| リソース | 旧 | `IN_PROGRESS` | `AVAILABLE` | `FAILED` | `STOPPED` | `DELETING` / `DELETED` |
|---|---|---|---|---|---|---|
| Build | `BuildPhase` | PENDING、RUNNING | SUCCEEDED | FAILED | — | — |
| Release | `ReleasePhase` | PENDING（`AwaitingPromotion`）、ROLLING_OUT | ACTIVE | FAILED | SUPERSEDED（`Superseded`） | — |
| Application | `conditions` | 準備中・更新中 | Ready | 失敗（Degraded） | 停止（`Suspended`） | 削除中 |
| Function / FunctionVersion | `conditions`、`FunctionVersionPhase` | PENDING | READY | FAILED | SUPERSEDED | 削除中 |
| Job / Job実行 | `conditions`、`JobRunPhase` | RUNNING | SUCCEEDED | FAILED | — | — |
| Database | `DatabasePhase` | PROVISIONING、UPDATING | READY | FAILED | STOPPED | DELETING |
| Backup | `BackupPhase` | PENDING、RUNNING | COMPLETED | FAILED | — | — |
| Bucket | `conditions` | 準備中 | Ready | 失敗 | — | 削除中 |
| Topic / Subscription | `PubSubResourceState` | PENDING | ACTIVE | （理由つきで）FAILED | — | DELETING、DELETED |
| CustomDomain | `CustomDomainState` | PENDING_DNS、PROVISIONING | ACTIVE | DNS_MISCONFIGURED、FAILED | EXPIRED、RELEASED | DELETING |
| Project | `ProjectState` | — | ACTIVE | — | — | DELETE_REQUESTED（`DeleteRequested`）、DELETING、DELETED |
| 削除タスク | `ProjectDeletionTaskState` | PENDING、IN_PROGRESS | DONE | FAILED | SKIPPED | — |
| GitHub連携 | `GitHubInstallationState` | 対象外 | 対象外 | 対象外 | 対象外 | 対象外 |

`DELETING` のProjectが一定時間を超えたときは、`reason=AwaitingOperator` と、止まった削除タスクの理由を `message` に返す（PX-15）。

## Alternatives Considered

### Alternative 1: 共通形を足し、リソースごとの列挙も残す
- **Pros**: 変更が小さい。
- **Cons**: 状態の表し方が二重になり、PX-07の問題が形を変えて残る。
- **Why not**: 互換が要らない今のうちに、1つにするほうが安い。

### Alternative 2: Kubernetes流の `conditions` に統一する
- **Pros**: 表現力が高い。
- **Cons**: 一覧の表示・絞り込み・待機が、クライアント側の導出になる。
- **Why not**: 判定の分散という、解きたい問題をそのまま残す。

### Alternative 3: 細かい共通列挙（リソースの種類ごとの値を合わせる）
- **Cons**: 値が増え、`SUPERSEDED` や `AWAITING_PROMOTION` のような固有の区別が共通の語彙を汚す。
- **Why not**: 区別は `reason` に載せれば足りる。

## Consequences

### Positive
- 「完了／失敗／進行中」の判定が、全リソースで1つの関数になる。CIの「ビルドして、成功したらリリースする」が書ける（IMP-42の残り）。
- `reason` が必ずあるので、Consoleは「準備中」の代わりに理由を出せる（IMP-57）。
- 一覧の状態の絞り込み・バッジの色が、`phase` の6値で足りる。

### Negative
- protoの破壊的変更が、約10サービスとCLI・SDK・Console・MCP・`apply`・e2eに広がる。
- 細かい区別が文字列（`reason`）になる。`reason` の語彙は、リソースごとに文書化し、テストで固定する。

### Risks
- 変更が広い。サービスごとに、サーバー・SDK・CLI・Console・MCPを1コミットで直し、各コミットでビルドとテストを通す。
- `reason` の綴りの揺れ。各サービスに定数を置き、クライアントは `phase` で分岐して、`reason` は表示と案内にだけ使う。
