# ADR-0074: Projectは論理削除（猶予期間付き）とし、後始末は依存順・非同期・状態管理付きのカスケードで各サービスへ委譲する

**Date**: 2026-09-29
**Status**: accepted
**Deciders**: lon9, Claude
**Amends**: [ADR-0072](0072-bucket-as-independent-project-scoped-crd-decoupled-from-environment.md) Decision 4（`OnProjectDeleted`の発火時点と契約）、[ADR-0073](0073-container-registry-as-independent-project-scoped-service-with-token-auth.md) Decision 7（同）、[ADR-0068](0068-environment-deletion-via-hook-with-grace-period-bucket-purge.md) Decision 1のうち`DeleteProject`のカスケード部分

## Context

`DeleteProject`は現状、同期的にProject行を消し（Environmentは`ON DELETE CASCADE`）、他サービスへの後始末は未設計か、ADR-0072/0073で「`OnProjectDeleted(project_id)`を同期通知する」とされているだけである。次の問題がある。

- **後始末の対象が広い**: Bucket（パージ）、Registry（blob GC）、Application（Namespace削除）、IAM（RoleBinding/CustomRoleの孤立、[project-service-design.md](../design/project-service-design.md) 3章の未確定事項）。サービスごとに所要時間が大きく異なり、同期呼び出しでは最も遅いサービスが`DeleteProject`全体を止める
- **通知が失われると残り続ける**: 同期の1回きりの通知で、失敗の検知も再駆動もない（ADR-0072 Risks）
- **順序制約がある**: Buildが使うRegistryを先に消すと`ImagePullBackOff`になるなど、サービス間に依存がある
- **誤操作からの復旧が、Bucketの猶予期間（ADR-0072）にしかない**。Google Cloudのように、Project単位で復元できる方が一貫する
- Project Serviceは「K8sに一切触れない」不変条件（ADR-0059）を持つ

## Decision

### 1. Projectにライフサイクル状態を持たせ、削除は2段階にする

`projects.state`を追加する。

| 状態 | 意味 |
|---|---|
| `ACTIVE` | 通常 |
| `DELETE_REQUESTED` | `DeleteProject`が呼ばれ、猶予期間中。`UndeleteProject`で`ACTIVE`に戻せる |
| `DELETING` | 猶予期間の満了後、カスケード実行中。復元不可 |
| `DELETED` | カスケード完了後のトゥームストーン。Project IDの再利用防止と、各サービスのスイープ照会に使う |

- `DeleteProject`は`DELETE_REQUESTED`にして`delete_requested_at`を記録し、**即時に返す**。後始末のフックは、この時点では発火しない
- 猶予期間の既定は30日（コード上の定数。運用で調整可能にする）。満了は、Project Service内の定期処理が検知して`DELETING`へ進める
- ADR-0072のBucketの7日猶予は、個別の`DeleteBucket`用として残す。Project削除のカスケードでは、猶予期間を既に経ているため、Bucketは即時パージする

### 2. カスケードは、状態テーブルを持つ非同期処理にする

`project_deletion_tasks(project_id, service_name, state, attempts, last_error, updated_at)`を追加する。`state`は`PENDING / IN_PROGRESS / DONE / FAILED`。

- `DELETING`への遷移時に、宛先を**その時点のサービスレジストリから確定して**行を作る（`OnProjectDeleted`を持つと申告しているサービスのみ）
- Project Service内の駆動ループ（Postgresのadvisory lockで単一実行）が、`PENDING`と`IN_PROGRESS`のタスクに対して、対象サービスの`ServiceOperatorService.OnProjectDeleted(project_id)`を繰り返し呼ぶ
- `OnProjectDeleted`は**冪等**で、`DONE / IN_PROGRESS / FAILED(reason)`を返す。同じRPCの再呼び出しがポーリングを兼ねるため、コールバック用の経路やメッセージキューは持たない
- 失敗は`attempts`を増やして指数バックオフで再試行する。上限超過は`FAILED`にして運用者へ通知する（Notification Serviceの既存イベントを利用）
- 全タスクが`DONE`になったら、Project状態を`DELETED`にする

これはオーケストレーション型のサーガ（永続的なプロセスマネージャ）だが、**補償トランザクションを持たない前進型**である。`DELETING`に入った後は巻き戻さず、再試行または運用者の介入で完了させる。復旧手段は補償ではなく、Decision 1の猶予期間（`DELETE_REQUESTED`の間は何も消さないため`UndeleteProject`で戻せる）が担う。`CreateProject`の補償削除（失敗時のロールバック）とは、向きが逆の手続きである。

### 3. 実行順序は依存の逆順とする

サービスがレジストリへ申告する`depends_on`（別ADRで契約を追加する）から、依存元を先、依存先を後にする順序を導く。例: Application/Build/Release → Registry/Storage。同じ段のサービスは並列でよい。

依存の申告契約が確定するまでは、順序はレジストリに登録した`deletion_order`（整数）で暫定的に表す。

### 4. IAMの後始末は最後の段とする

IAMは、`IamPlatformAdminService`に`RequireTrustedSystemService`でガードした`DeleteProjectAuthorizationData(project_id)`を設け、RoleBinding・CustomRole等を削除する。IAMは他の全サービスの後（最後の段）として扱う。他サービスの後始末が終わるまで、Projectの認可情報を保持する。

### 5. 監査ログは削除しない

Project削除のカスケードの対象に含めない。通常の保持期間（[audit-log-design.md](../design/audit-log-design.md)）に従って消える。Project削除の要求・満了・完了は、それぞれ監査イベントとして記録する。テナントのアーカイブ先バケットはBucketとして削除される（Storage側の後始末に含まれる）。

### 6. 通知が失われる問題への対応

上記の状態テーブルにより、「通知の欠落」は「タスクが`DONE`でないまま残る」という、検知可能で再駆動できる状態になる。これで欠落と一時的な失敗は解消するため、**各サービスからの定期的な照会（スイープ）はv1では実装しない**（YAGNI）。

後から足せるように、次の2点だけを残す。

- `DELETED`のトゥームストーン（Project IDを消さない）
- `GetProjectState(project_id)`相当の最小の読み取りRPC（`DELETED`か否かのみを返す）。認可は、ADR-0055と同じ理由で、任意projectの情報を返さない最小のものに限定する

スイープでしか拾えない残余の穴は、Risksに記す。実際に孤立データが見つかった場合は、運用者向けの一度きりのスイープコマンドで対処し、定期実行は必要になってから追加する。

### 7. 【追記 2026-09-29】IAM・監査ログ・通知の扱い、タスク状態の追加

IAM・監査ログ・通知の設計を照合して見つかった抜けを、次の通り補う。

**(a) IAMは依存グラフ上の末端ノードとする（Decision 4の置き換え）**: 全サービスがIAMに`HARD`依存する（ADR-0075 Decision 5）ため、IAMは自然に最後の段になる。Project Serviceが`DeleteProjectAuthorizationData`を直接呼ぶ経路は廃止し、IAMは他のサービスと同じ`OnProjectDeleted`を実装する。その中で、RoleBinding・CustomRole等を削除し、**Node AgentのL1/L2キャッシュ（`project_id`を含むキー）を無効化する**。キャッシュを無効化しないと、RoleBindingの削除後も古い許可判定が残る。

**(b) 監査ログは`handles_project_deletion=true`とする（Decision 5の修正）**: イベント本体は削除せず保持期間に従う点は変えない。`OnProjectDeleted`では、Projectごとの設定（`archive_enabled`等）に基づくアーカイブを停止し（`archive_enabled=false`、実行中のアーカイブジョブの打ち切り）、存在しなくなるBucketへの書き込みが失敗し続けることを防ぐ。監査ログ → Storageの`SOFT`辺により、Storageより先に実行される。

**(c) 通知の発行時点を、状態遷移に合わせる**: 通知の受信者は、Projectの RoleBinding・グループから解決される（ADR-0055）。IAMの後始末の後では、受信者を解決できない。このため次のようにする。
- `project.delete_requested`: `DELETE_REQUESTED`への遷移時（現行の`recordProjectDeletedEvent`が出している`project.deleted`を、これに置き換える）
- `project.undeleted`: 復元時
- `project.deleting`: `DELETING`への遷移時。カスケードの開始前に発行する（IAMの段より前）
- 最終の`project.deleted`は、通知としては発行しない（監査イベントには記録する）

Notification Serviceも`handles_project_deletion=true`とし、`OnProjectDeleted`で当該ProjectのPROJECTスコープの通知を削除する。通知はIAMに`HARD`依存するため、IAMより先に実行される。

**(d) タスク状態に`SKIPPED`を加える**: Decision 2の`state`に`SKIPPED`を加える。`FAILED`が続くサービスを、運用者が理由を付けて明示的にスキップしたときの状態で、依存順序の判定では`DONE`と同様に扱う。ただし、可視化では区別して表示する（ADR-0077）。

**(e)** 運用者向けの可視化（依存グラフ、削除状況、再試行・スキップの操作）は、[ADR-0077](0077-operator-console-service-graph-and-project-deletion-status.md)。

### 8. 【追記 2026-10-07】Application・ServiceAccountの後始末

削除系RPCを洗い出して見つかった、`OnProjectDeleted`・個別削除で消えていなかったものを補う（[実装TODO](../todo/resource-deletion-cascade-implementation-todo.md)）。

- **Application**: `handles_project_deletion=true`とし、当該ProjectのEnvironment CRDを所属クラスタで削除する（下の補足）。Namespaceが消えるまで`IN_PROGRESS`を返す。ApplicationはRegistry・Storageに`SOFT`依存し、それらより先に実行される（Namespaceと一緒に消えるBuildのfinalizerがレジストリのタグを消すため）。`SOFT`は順序にだけ効き、自動有効化や無効化のブロックには効かない。
- **Environment単独削除**: `OnEnvironmentDeleted`は、CRD削除の前にEnvironment内の全Applicationのwebhook Secret（Namespaceの外にある）を削除し、失敗したらCRDを残して再試行させる。CRDが消えるとApplicationを列挙できず、孤立が確定するため。クォータ（ADR-0097）の返却も同じ列挙を使う。Project削除経路も同じ`EnvironmentDeleter`を通る。
- **ServiceAccount削除**: JWT Bearer grant（ADR-0067）の失効→Hydra client削除→`role_bindings`・`group_members`と行の原子的削除→L2キャッシュ無効化の順で行う。Project削除はSAを1件ずつこの経路で消す。
- **対応不要と判断したもの**: Application削除後に残るWorkloadIdentityBinding（subjectにランダムなApplication IDが入り再利用されないため無害で、寿命はSAに従う）、Release・ConfigのCRD（Namespaceと共に消える）。

> **2026-12-23 補足**: `OnProjectDeleted` に `cluster_id`（ProjectのワークロードクラスタID、[ADR-0097](0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)）を足した。クラスタに状態を持つサービス（application、database、kv、workspace）は、全クラスタを走査せず、そのクラスタだけを参照する。関係の無いクラスタの停止で削除が止まらないようにするためである。所属クラスタに届かないとき、またはサービスのクラスタ一覧に無いとき（kubeconfigを外したクラスタなど）は `FAILED` になり、`DONE` にしない。以前は一覧から外したクラスタのProjectが「残り0件」で完了しうるが、資源が残りうるので、Operatorの再試行かskipで扱う。

## Alternatives Considered

### Alternative 1: 同期の`OnProjectDeleted`フックのみ（ADR-0072/0073の現状）
- **Pros**: 追加の状態管理が不要で単純
- **Cons**: 最も遅いサービスが`DeleteProject`を止める。失敗・欠落の検知と再駆動の手段がない。順序制御ができない
- **Why not**: 後始末の対象と所要時間が広がる以上、耐えられない

### Alternative 2: Transactional Outboxで配信保証する
- **Pros**: at-least-onceの配信が、新しい基盤なしで得られる
- **Cons**: 配信保証はできるが、「後始末が完了したか」の状態と順序制御は別に必要になる。結局、タスクの状態テーブルが要る
- **Why not**: 本ADRのタスクテーブルが、outboxの役割（未完了の再送）を兼ねる。二重に持たない

### Alternative 3: メッセージキュー（NATS等）を導入し、各サービスが購読する
- **Pros**: Project Serviceが宛先を知らなくて済む。疎結合
- **Cons**: 新規基盤の運用が増える（省リソース方針に反する）。完了確認と依存順の制御は、結局別に必要
- **Why not**: 規模（サービス10前後）に対して過剰

### Alternative 4: 専用のカタログ／プロジェクトライフサイクルサービスを新設する
- **Pros**: 責務が分離され、Project Serviceが肥大しない
- **Cons**: 現状の規模では、サービスが1つ増える運用コストに見合わない
- **Why not**: 既存のIAMレジストリ（サービス申告）とProject Serviceの状態テーブルで足りる。駆動ループと状態テーブルを、後から切り出しやすい境界（専用パッケージ）にしておく

### Alternative 5: コレオグラフィ（中央の調整役を置かず、各サービスがProject状態を見て自分で後始末する）
- **Pros**: Project Serviceが軽く、調整の知識を持たない
- **Cons**: 依存順を、各サービスが他サービスの完了を見て判断する必要がある。全体の進捗が分散して追いにくい。サービス間に暗黙の依存が増える
- **Why not**: 依存順の保証が要る以上、中央で制御する方が単純。ただし各サービスの定期照会は、コレオグラフィ的な要素として、任意の安全網に残す（Decision 6）

## Consequences

### Positive
- 誤操作からの復旧が、Project単位で一貫する（猶予期間中は`UndeleteProject`）
- 後始末の失敗・遅延が状態として見え、再駆動できる
- 依存順のカスケードで、`ImagePullBackOff`のような中途半端な状態を避けられる
- メッセージキューを追加せず、既存のgRPCフックの契約を拡張するだけで済む
- IAMの孤立データ問題（project-service-design.md 3章）が解決する

### Negative
- Project Serviceに、状態機械・定期処理・タスクテーブルが増える
- 各サービスの`OnProjectDeleted`は、冪等かつ状態を返す契約を満たす必要がある
- `DELETE_REQUESTED`中のProjectを、どこまで機能停止させるかの設計が別途要る

### Risks
- **【2026-09-29 解消: [ADR-0090](0090-nats-jetstream-for-platform-state-events-and-project-state-authz.md)】** IAMの`CheckPermission`がProject状態を織り込む方式に決定した。状態はNATS JetStream経由でIAMへ届ける。以下は決定前の記述。
- 猶予期間中のProjectで、書き込み系RPCを止める範囲が曖昧だと、削除予定のProjectに新しいデータが作られ続ける。**未決事項**: Project Service経由の`ACTIVE`確認を各サービスに義務づけるか、IAMの`CheckPermission`でProject状態を見るか（後者はホットパスの負荷が増える）。実装前に決める
- タスクが永久に`FAILED`のサービスがあると、Projectが`DELETING`のまま残る。運用者による手動での再駆動・スキップの手段が要る
- 各サービスの定期照会を持たないため、次の残余の穴はv1では塞がらない。いずれも頻度は低く、被害は削除済みProjectのデータが残ること（リソースの浪費）である。(a) `DONE`の直後に、処理中だったリクエストがデータを書き込む競合、(b) `DELETING`への遷移後に新しく登録されたサービス（宛先の確定はその時点のスナップショットのため）、(c) サービスが誤って`DONE`を返す実装バグ、(d) Project Serviceの状態が失われた場合（DBの巻き戻しなど）。実測で問題になった時点で、定期照会を追加する
- 猶予期間中もリソースは課金・占有され続ける。猶予期間を短縮する運用手段の要否は、実装時に検討する

## Related

- [ADR-0030](0030-project-service-enablement.md): `ServiceOperatorService`とサービス名→エンドポイント解決の踏襲元
- [ADR-0029](0029-permission-tier-and-pull-based-catalog-registration.md): サービスが自己申告するpull型カタログ登録。`depends_on`などの申告拡張は別ADRで扱う
- [ADR-0055](0055-notification-fanout-role-binding-instead-of-platform-admin-bypass.md): 任意projectの読み取りを、信頼済みSAへ無条件に許さない理由
- [ADR-0059](0059-environment-crd-for-namespace-bootstrap.md): Project Serviceの「K8sに触れない」不変条件
- [ADR-0068](0068-environment-deletion-via-hook-with-grace-period-bucket-purge.md): `OnEnvironmentDeleted`。`DeleteEnvironment`単体の削除には引き続き有効
- [ADR-0072](0072-bucket-as-independent-project-scoped-crd-decoupled-from-environment.md)・[ADR-0073](0073-container-registry-as-independent-project-scoped-service-with-token-auth.md): 本ADRが発火時点と契約を置き換える`OnProjectDeleted`
