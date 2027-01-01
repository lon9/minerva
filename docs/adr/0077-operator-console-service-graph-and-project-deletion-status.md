# ADR-0077: Operator Consoleにサービス依存グラフとProject削除状況の可視化を設け、失敗したタスクの再試行・スキップを運用者に許す

**Date**: 2026-09-29
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0074](0074-project-lifecycle-soft-delete-and-async-cascade.md)のProject削除は、依存順・非同期・状態管理付きのカスケードになった。[ADR-0075](0075-service-lifecycle-declaration-in-service-operator-contract.md)では、サービス間の依存を`HARD`/`SOFT`の辺で申告し、有効化・削除の順序をそこから導く。

これらは、運用者から見えないと扱えない。

- 依存グラフは、サービスの申告から動的に決まる。誰が何に依存しているかを、運用者がコードや設定を読まずに確認できる必要がある
- 削除は非同期で、何日も`DELETING`のまま残りうる。どのサービスが、どの段で、なぜ止まっているのかを、運用者が知る手段が要る
- `FAILED`が続くタスクは、運用者の介入（再試行・スキップ）でしか進まない（ADR-0074 Risks）

Operator Console（`web/operator-console`）は、Platform Operator向けの画面で、すでに信頼済みシステムサービスのレジストリ（`features/trusted-system-services`）や監査ログの照会画面を持つ。Tenant Consoleには、RBACグラフのエディタ（`@xyflow/react`と`@dagrejs/dagre`）がある。

## Decision

### 1. バックエンド: Operator専用の読み取りRPCと操作RPCを設ける

`ProjectPlatformService`（Project Service。内部エントリポイント、ADR-0022の境界）に、`pkg/caller`のOperator判定でガードしたRPCを追加する。

| RPC | 種別 | 内容 |
|---|---|---|
| `ListProjectDeletions(state_filter, page)` | 読み取り | `DELETE_REQUESTED / DELETING / DELETED`のProjectと、進捗の集計（`DONE/IN_PROGRESS/FAILED/SKIPPED`の件数、猶予期間の満了時刻） |
| `GetProjectDeletion(project_id)` | 読み取り | 状態と各時刻、宛先タスクの一覧（`service_name`・段・`state`・`attempts`・`last_error`・`updated_at`）、宛先間の依存の辺（種類つき） |
| `RetryProjectDeletionTask(project_id, service_name)` | 操作 | `FAILED`のタスクを`PENDING`に戻し、`attempts`をリセットする |
| `SkipProjectDeletionTask(project_id, service_name, reason)` | 操作（破壊的） | `FAILED`のタスクを`SKIPPED`にする。`reason`は必須 |

- 依存グラフそのものは、ADR-0075の`ListRegisteredServices`を使う。現状は信頼済みシステムサービス向けのガードなので、**Operatorも呼べる**ようにする（`IamPlatformAdminService`の既存の`requireOperator`と同型）
- 再試行・スキップは、監査イベントに記録する（誰が、どのProjectの、どのサービスの、どの理由で）。`SkipProjectDeletionTask`は、データが残るリスクがあるため、MCPのtool annotationでは`destructive`とする
- `SKIPPED`は、依存順序の判定では`DONE`と同様に扱う（ADR-0074の追記(d)）

### 2. Operator Console: サービス依存グラフの画面

`/services/graph`（既存の信頼済みシステムサービスの画面と同じ節にナビゲーションを置く）。読み取り専用。

- ノード: サービス。`ALWAYS_ON`と`OPT_IN`を色または形で区別する
- 辺: `HARD`は実線、`SOFT`は破線。向きは「依存元 → 依存先」
- 全サービスがIAMに依存するため、IAMへの辺は、初期表示では畳んで（非表示にして）ノイズを抑え、トグルで表示できるようにする
- Project選択（任意）: そのProjectで有効なサービスをハイライトし、無効なサービスを薄く表示する。削除カスケードの段（依存の逆トポロジカル順）も、番号で示す
- レイアウトは`@dagrejs/dagre`、描画は`@xyflow/react`を使う（Tenant Consoleと同じ依存）

### 3. Operator Console: Project削除状況の画面

- `/project-deletions`: 一覧。状態でフィルタし、進捗の集計を表示する。`FAILED`を含むProjectを、目立たせる
- `/project-deletions/:projectId`: 詳細。カスケードのタスクを依存の辺つきのDAGとして表示し、ノードの色で状態を示す。

| 状態 | 表示 |
|---|---|
| `PENDING` | 灰 |
| `IN_PROGRESS` | 青 |
| `DONE` | 緑 |
| `FAILED` | 赤（`last_error`と`attempts`をパネルに表示） |
| `SKIPPED` | 黄（`DONE`と区別できる。スキップした運用者と理由を表示） |

- `FAILED`のノードの選択時に、再試行とスキップのボタンを出す。スキップは確認ダイアログと理由の入力を要求する
- 更新はポーリング（`DELETING`の間は5秒間隔）とする。ストリーミングは、v1では導入しない
- 猶予期間中（`DELETE_REQUESTED`）は、満了までの残り時間を表示する。復元（`UndeleteProject`）の操作は、Tenant側の機能とし、この画面には設けない

### 4. スコープ外（v1）

- Operator CLI/SDKへの対応（operator-cli-sdk-design.md）は、Console画面が固まった後に別タスクとする
- グラフの編集。依存は、サービスの申告（コード）でのみ決まる
- 過去の削除履歴の長期保存。`DELETED`のトゥームストーンと監査イベントのみを正とする

## Alternatives Considered

### Alternative 1: メトリクスとダッシュボード（Grafana）のみにする
- **Pros**: 追加の画面実装が不要
- **Cons**: Projectごとのタスクの依存構造や、`last_error`の内容は、メトリクスでは表せない。再試行・スキップの操作もできない
- **Why not**: 「どこで止まっているか」の把握と、介入の両方が要る

### Alternative 2: Tenant Consoleに、Projectの削除状況を出す
- **Pros**: Project管理者が、自分のProjectの削除の進み具合を見られる
- **Cons**: 内部サービスの構成、エラー内容、依存グラフが、テナントに見える。再試行・スキップはOperatorの権限で行うべき
- **Why not**: 内部構成の情報はOperator専用とする（ADR-0017）。テナントには、`DELETE_REQUESTED`/`DELETING`/`DELETED`の状態のみを、既存のProject取得で見せれば足りる

### Alternative 3: 再試行・スキップの操作をCLI/APIのみにし、Consoleは表示だけにする
- **Pros**: 破壊的な操作の誤クリックを避けられる
- **Cons**: 状況を見ながらの介入が、画面と別の道具に分かれる
- **Why not**: 確認ダイアログと必須の理由入力、監査記録で、誤操作のリスクは抑えられる

## Consequences

### Positive
- 運用者が、依存関係と削除の停止箇所を、コードを読まずに把握できる
- `FAILED`のタスクに対する介入の手段が、監査記録つきで用意される
- 依存グラフの申告（ADR-0075）が、実態とずれた場合に、運用者が気づける

### Negative
- Project ServiceにOperator向けRPCが4つ増える
- Operator Consoleに、`@xyflow/react`と`@dagrejs/dagre`の依存が増える（バンドルサイズの増加。ルート単位の遅延ロードで抑える）
- 依存グラフの描画コンポーネントが、Tenant Consoleと重複する。共通化するなら、`web/packages/ui`へ読み取り専用のグラフ部品を切り出す（実装時に判断）

### Risks
- `SkipProjectDeletionTask`は、Projectのデータを削除しないまま`DELETED`にする操作である。スキップの理由・実行者を、監査イベントと画面の両方に残し、後から孤立データを追跡できるようにする
- ポーリング間隔が短いと、Project Serviceの負荷が増える。Operator専用で、同時に見るProjectが少ないため、v1では問題にならないと見込む。実測で確認する
- ADR-0075の`ListRegisteredServices`のガードを、Operatorにも広げることで、信頼済みシステムサービスのレジストリ情報がOperatorに見える。Operatorはすでに`trusted-system-services`の画面で同等の情報を見られるため、新たな情報漏えいにはならない

## Related

- [ADR-0017](0017-operator-authority-separated-from-tenant-rbac.md): Operator権限とテナントRBACの分離
- [ADR-0022](0022-iam-platform-admin-network-boundary.md): Platform Adminサーフェスの内部エントリポイント
- [ADR-0074](0074-project-lifecycle-soft-delete-and-async-cascade.md): 可視化の対象である削除カスケードと、タスク状態
- [ADR-0075](0075-service-lifecycle-declaration-in-service-operator-contract.md): 依存グラフの元になる申告契約と、`ListRegisteredServices`

## Addendum (2026-10-03): accepted とした時点の実装との差

決定の中心（Operator専用RPC 4つ、`ListRegisteredServices`のOperator対応、Consoleの画面）は2026-09-29に実装済み。次の点はADRの記述と実装に差がある。

- **スキップした運用者と理由は、画面に出ていない**。`ProjectDeletionTask`に載せておらず、監査ログにのみ残る（Risksの「監査イベントと画面の両方に残す」とは差がある）。`ProjectDeletionTask`に載せる拡張を別途の実装タスクとして扱う
- ~~サービスグラフのProject選択は公開`ProjectService`の権限に依存する~~ → 2026-11-03に解消。サービスグラフはProjectごとの有効化状態を見せるのをやめ、Project選択を廃止した
- Operator ConsoleのPlaywright E2Eは、`/services/graph`が未カバー。画面は英語固定で、既存のOperator Consoleの画面に揃えた

## Addendum (2026-11-03): サービスグラフは依存関係の確認に絞り、Projectごとの有効化表示を外した

サービスグラフの目的は、サービスの依存関係とProject削除の実行順を見せることに絞った。死活の監視はこの画面の責務にしない（Prometheusの`up`などオブザーバビリティ側の責務）。

- Project選択と`ListEnabledServices`の呼び出しは廃止した（Project削除のステージ表示は残す）
- `lifecycle`を宣言していない登録行（kubelet pull資格情報、認証のためだけに登録されたサービス）は依存関係を持たないのでグラフに出さない
- 当初、IAMから各サービスの`operator_endpoint`へ`DescribeCatalog`を打つ死活表示を入れたが、`DescribeCatalog`はカタログ宣言を返すRPCでヘルスチェック用ではなく、全サービスに統一的な契約を持たせるのも別の関心事のため取り下げた
