# ADR-0157: 作業単位（Task）はProject Serviceのリソースにし、期限で自分が作ったものを片付ける

**Date**: 2026-12-13
**Status**: accepted
**Deciders**: リポジトリ所有者

## Context

エージェントが作ったリソースには期限が無く、片付けはクライアントが削除系ツールを呼べるかに依存している。人のいない実行では削除の確認が取り消され、作ったものがすべて残った（2026-12-13のPhase 0）。期限、親子関係、人の承認、停止は、所有の目印だけでは持てない（[ADR-0155](0155-agents-are-primary-users-of-tenant-services.md)、[設計書](../design/agent-platform-design.md) 8章）。

## Decision

**TaskはProject Serviceのリソースにする。** Project Serviceは、ProjectとEnvironmentのライフサイクル、Postgres、サービス横断の削除の駆動ループ（[ADR-0074](0074-project-lifecycle-soft-delete-and-async-cascade.md)）をすでに持つ。常駐するプロセスは増えない。

| 項目 | 内容 |
|---|---|
| 識別 | `task_id`、`project_id`、`parent_task_id`（任意） |
| 内容 | 目的の短い説明、作成した主体と`client_id` |
| 期限 | `expire_time`。必須。上限を持ち、子は親を超えられない。延長は権限のある主体が行う |
| 状態 | `ACTIVE` → `CLOSING`（片付け中） → `CLOSED`。共通の`ResourceStatus`を持ち、`wait_for_resource`で待てる |

**片付けは2段階で作る。**

1. **Task所有のEnvironment。** Environmentを作るときにTaskを指定すると、期限か`CloseTask`で、そのEnvironmentを削除する。中のApplication、Function、Job、Build、Release、Config、Database、KVは、既存のEnvironment削除（[ADR-0068](0068-environment-deletion-via-hook-with-grace-period-bucket-purge.md)の`OnEnvironmentDeleted`とNamespaceの削除）で消える。各サービスの変更は要らない
2. **Projectに属するリソース**（Bucket、Secret、Topic、CustomDomain、ServiceAccount、RoleBindingなど）。作成時の所有の目印と、各サービスの`OnTaskClosed`を足す。1の利用状況を見て着手する

**所有は作成時にだけ付き、後から変えられない。** 既存のリソースをTaskに取り込む操作は作らない。他人のリソースをTaskの片付けに巻き込めないようにするためである。

**親子関係は片付けと停止を引き継ぐ。** 親を閉じると、子も閉じる。依存関係の実行順は持たない（設計書 8.1）。

## 権限を広げる点（ADR-0155の決定5）

- **何が開くか。** 人の確認なしの削除が、期限で実行される。
- **安全に使える条件。** 対象はTaskの所有として作ったEnvironment（2段階目では所有の目印があるもの）だけ。Task所有のEnvironmentを作るには、作成の権限に加えて`DeleteEnvironment`の権限を要求する。削除保護のあるDatabaseがあれば、削除全体が拒否され、Taskは`CLOSING`のまま理由を示す。実行は監査に残る
- **最も安全な代替。** 期限では通知だけして、削除は人が行う。人のいない実行の片付けは解決しない

> **2026-12-23 補足**: `OnTaskClosed` に `cluster_id`（ProjectのワークロードクラスタID、[ADR-0097](0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)）を足した。applicationはTaskが持つVolumeを、そのクラスタだけで探して削除する。全クラスタの走査はやめた。関係の無いクラスタの停止でTaskの終了が止まらないようにするためである。所属クラスタに届かないときは失敗し、間隔を空けて再試行する。

## Alternatives Considered

### Alternative 1: 所有の目印（labels）だけにする
- **Pros**: 新しいリソースが要らない
- **Cons**: 期限と承認を持てない。`labels`の無いBuild・Release・Configは扱えない
- **Why not**: 2026-12-13にリソースにすると決定した

### Alternative 2: 新しいサービスにする
- **Pros**: 役割が分かれる
- **Cons**: 常駐するプロセスとDBが増える。Project Serviceの削除の駆動を二重に持つ
- **Why not**: 省リソースの方針に合わない

### Alternative 3: Environmentに期限を足すだけにする
- **Pros**: 最も小さく、1段階目と同じ片付けができる
- **Cons**: Projectに属するリソース、親子関係、承認、停止の置き場所が無い
- **Why not**: 2段階目とADR-0155の決定7・8で、結局Taskが要る

## Consequences

### Positive
- エージェントは、削除系ツールを呼ばずに後片付けできる

### Negative
- Environmentに`task_id`が増え、Project Serviceの削除の駆動が、Projectの削除に加えてTaskの終了も扱う
- 1段階目は、既存のEnvironmentに直接作ったリソースを片付けない

### Risks
- 期限の設定を誤ると、必要なデータが消える。期限の上限、期限前の通知、延長で緩和する

## 決定の追記（2026-12-13、実装時）

| 項目 | 決定 |
|---|---|
| 期限 | 既定24時間、作成から最長7日（リポジトリ所有者の決定）。下限は5分。子は親を超えない（指定が無ければ親の期限に合わせる） |
| 期限で消すもの | DatabaseとKVも消す（同上）。削除保護のあるDatabaseがあればそのEnvironmentは消えず、Taskは`DELETING`／`DeletionBlocked`のまま理由を示し、間隔を1分から最長1時間へ延ばしながら再試行する。`CloseTask`を呼び直すとすぐ再試行する |
| 期限前の通知 | 期限の1時間前に、作成者だけへ`task.expiring`を1回送る。期限を決めた時点で残りが1時間以下なら送らない。子Taskにも送り、`ExtendTask`の後は新しい期限の前にもう一度送る（2026-12-17決定）。ServiceAccountが作ったTaskは、そのSAにだけ届く |
| `CloseTask` | 削除系（確認が要る）にする（同上）。`project.task.delete`と`project.environment.delete`の両方が要る。人のいない実行では期限の到来で片付ける |
| 期限の変更 | `ExtendTask`は後ろにしか動かさない。短くできると、確認の要る`CloseTask`を避けて即時に削除できるため |
| 片付けの実行 | project-adminが15秒ごとに、Postgresのadvisory lockで1レプリカだけが動かす。削除は`DeleteEnvironment`と同じ経路（同じフックと保護）。削除中のProjectのTaskは扱わない（Projectの削除が片付ける） |

## 決定の追記（2026-12-14、閉じたTaskの保存期間）

閉じたTaskの行は、それまでProjectの削除まで残っていた。次のとおりにする（リポジトリ所有者の決定）。

| 項目 | 決定 |
|---|---|
| 保存期間 | 閉じて90日（監査の保存期間の既定と同じ）で行を削除する。片付けの実行（project-admin）が消す。子の行が残るTaskは次の回に回す（`parent_task_id`の`CASCADE`で、期限の来ていない行を消さないため） |
| 中身の記録 | 削除した中身は監査に送らない。説明は90日で消える。作成や終了の操作の記録（主体とTaskのID）は、監査の保存期間のあいだ残る |
| 秘密 | Taskの説明に秘密を書かないことを、MCPの引数の説明とCLIのヘルプに書く。伏せ字の処理は足さない |

- **失われるもの。** 監査の保存期間を365日にしたProjectでは、監査にTaskのIDが残っていても、91日目以降は何のための作業だったかを引けない。
- 消えたTaskは`GetTask`が`NotFound`を返す。一覧の`page_token`が消えたTaskを指す場合は、`INVALID_ARGUMENT`で最初から読み直すよう示す。

## 決めていないこと

- Taskごとの資格情報、即時停止、人の承認の状態（別のADR。停止は「新しい作成を拒否し、子を止める」までをTaskが持つ）

## 決定の追記（2026-12-14、2段階目）

| 項目 | 決定 |
|---|---|
| 対象 | Bucket、Secret、Topic、Subscription、CustomDomain。作成の要求の`task_id`で指定し、後から変えられない（リポジトリ所有者の決定） |
| 対象外 | ServiceAccount、RoleBinding、WorkloadIdentityBinding（同上。下の理由）。ビルドが自動で作るRegistryのリポジトリ（利用者が指定して作るものではなく、他のビルドもpushできる） |
| 権限 | `task_id`を指定する作成には、その種類の削除の権限も要る |
| 開いているTaskの確認 | 各サービスが`ProjectPlatformAdminService.CheckTaskOpen`を、作成の**前と後**に呼ぶ。後の確認が失敗したら作ったものを消して要求を拒否する。作成の間にTaskが閉じて、片付けの後にリソースが残るのを防ぐ。確認の宛先が未設定のサービスは、`task_id`を付けた作成を拒否する |
| 片付け | 掃除役が`ServiceOperatorService.OnTaskClosed`を呼ぶ。CustomDomainはEnvironmentを消す前（経路の削除にNamespaceが要る）、残りは消した後。全部が`DONE`になるまでTaskは`CLOSED`にしない |
| 消し方 | 各サービスの通常の削除と同じ。BucketとSecretは猶予期間の間は復元できる。Topicは保持しているメッセージごと消える |
| 他人のものを巻き込まない | Taskが所有しないSubscriptionが付いたTopicは消さず、Taskは`DeletionBlocked`で理由を示す |

- **何が開くか。** `task_id`を指定して作ったものが、期限で人の確認なしに消える。`close_task`できる人（`project.task.delete`と`project.environment.delete`）は、自分に削除の権限が無いSecretやTopicも消せる。
- **安全に使える条件。** 対象は作成した主体が削除の権限を持って所有を指定したものだけ。
- **最も安全な代替。** Projectに属するリソースは片付けの対象にせず、人が削除する。
- **IAMを含めない理由。** ServiceAccountの削除はOAuthクライアントとWorkloadIdentityBindingも消し、同じものを作り直せない。RoleBindingは`(Project, 主体, ロール)`が一意なので、Task付きで付けたロールを後で別の人が恒久的に付けようとすると`AlreadyExists`になり、期限で消える。権限を利用者の確認なしで消す経路が増え、エージェントにRoleBindingの削除の権限を渡すことにもなる。代わりに、エージェントが作ったServiceAccountと権限は残る。
- **残る隙間。** Environmentを削除してもCustomDomainの登録は残る（2段階目の前からの挙動）。
