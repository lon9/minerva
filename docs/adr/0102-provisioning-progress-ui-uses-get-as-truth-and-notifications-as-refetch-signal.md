# ADR-0102: プロビジョニング進捗のUI反映は、リソースの`Get`を正本とし、通知は再取得の合図にとどめる

**Date**: 2026-10-10
**Status**: accepted
**Deciders**: lon9, Claude

## Context

Environment・Build・Releaseなど、CRDを正とするリソース（[ADR-0003](0003-crd-based-state-management.md)）の作成〜Ready化の進捗を、Web Consoleにリアルタイムに反映したい。候補として、Notification Serviceを進捗の運び手にする案が出た。

現状の事実:

- Notification Serviceは、`event_type`を表示用の自由文字列として扱い、意味の検証も中央カタログも持たない（[notification-service-design.md](../design/notification-service-design.md) 3.3節）。`release.rollout_succeeded/failed`・`build.succeeded/failed`は、すでに終端イベントとしてPROJECTスコープで送られている
- 配送はat-least-onceで、送信元の有界キューは溢れたらドロップする。NOTIFYはfire-and-forgetで、順序保証もない（同3.2節・6章）。通知は「知らせ」であり、状態の正本ではない
- PROJECTスコープのfan-outはイベントごとに`ListRoleBindings`・グループ展開・`CheckPermissions`を行い、`notification_events`へ永続化して未読カウントに乗る（[ADR-0054](0054-notification-scope-and-permission-gated-fanout.md)）。状態遷移のたびに送ると、IAM Adminへの負荷（ADR-0054のRisksで未検証）と通知センターの汚染が問題になる
- 進捗の正本はCRDの`status`（例: `Release.status.phase`はFlaggerのCanary statusの写像、[application-execution-design.md](../design/application-execution-design.md) 244行）
- Web Consoleは全サービスのクライアントを1つのtransport・1つのbaseUrlから作る。ブラウザはHTTP/2で同一originを1本のTCP接続に多重化するため、streaming RPCを増やしても接続数は増えないが、`WatchNotifications`のストリームは`NotificationService`専用で他用途に流用できない
- 通知センターのベル（`web/console/src/features/notifications/notification-bell.tsx`）は、`WatchNotifications`を受信するたびに`invalidateAll()`するだけで、通知の中身は使わない。ストリームが切れても再接続せず、次回マウントまでライブ更新が止まる

UIで進捗（非終端状態）を表示する箇所は複数あり、通知の有無も揃っていない（2026-10-10時点、`web/console/src/features`・各サービスの`notification.go`で確認）。

| リソース | 完了/失敗を示す状態 | 完了/失敗の通知 |
|---|---|---|
| Build | `phase`（Pending→Running→Succeeded/Failed） | あり（`build.succeeded`/`build.failed`） |
| Release | `phase`（Pending→RollingOut→Active/Failed） | あり（`release.rollout_succeeded`/`release.rollout_failed`） |
| Bucket | `Ready` condition（storage-controller） | なし（削除予約・復元のみ。作成は監査ログのみ） |
| Environment | `NamespaceReady` condition（CRDは遅延生成のため、作成直後は存在しない） | なし（`status` はAPIで返す、3.1） |
| Application | `Ready`/`Degraded`/`Suspended` condition | なし（通知はReleaseのロールアウトのみ） |
| Job | `Ready` condition | なし |

また、現状の一覧画面（`builds`・`releases`・`storage`・`applications`）は、状態を表示するが自動更新しない。

Google Cloud（`google.longrunning.Operation`のポーリング）・AWS（リソースステータスのポーリング、EventBridgeは連携用）・Azure（`provisioningState`と非同期操作のポーリング）はいずれも、進捗は状態/オペレーションのGetで取り、通知・イベント基盤は終端の知らせと外部連携に使っている。

## Decision

### 1. 進捗の正本は、所有サービスの`Get`/`List`とする

通知サービスは進捗を運ばない。UIは対象リソースの`GetX`で状態を取得する。新しい`Operation`リソースは導入しない（CRDの`status`が`provisioningState`相当を担う）。

### 2. 通知は、再取得の合図としてのみ使う。通知サービスと通知センターは進捗の知識を持たない

- 送信元（reconciler等）は、終端・マイルストーンのイベントを既存どおり`pkg/platformevents`でPROJECTスコープに送る。`payload`に、再取得に必要な識別子（`application_id`・`release_id`・`build_id`・`environment_id`等）を含める
- `notification-worker`・`notification-admin`は`event_type`・`payload`を解釈しない（既存方針、設計3.3節）
- UI側が、受信した通知の`payload`の識別子から、該当リソースのクエリをinvalidateする。通知センターのコンポーネントは汎用の`invalidateAll()`にとどめ、リソースごとの画面が自分で必要な再取得を購読する

### 3. 通知を取りこぼしても収束するよう、再取得の契機を複数持つ

次のいずれでも、対象リソースを`Get`する。

| 契機 | 目的 |
|---|---|
| 画面を開いた時 | `WatchNotifications`は開始後のイベントしか流さないため、初期状態を取る |
| 該当リソースの通知を受けた時 | 本ADRの主経路 |
| ストリームの再接続時・タブがフォーカスを取り戻した時 | 切断中の取りこぼしの補正 |
| 対象が非終端状態の間、短い間隔から始めてバックオフ（例: 1〜2秒から開始し、上限30〜60秒） | 作成直後の速い完了を拾い、ドロップ・欠落へのフォールバックにもする。通知を足さない（足せない）リソースもこれで自動更新される |

終端状態（`Succeeded`/`Failed`/`Ready`等）では、定期取得を止める。

### 3.1 対象リソースは、UIが非終端状態を表示するリソースとする

Build・Release・Bucket・Applicationは、Context表のとおり、このDecision 1〜3の方式（`Get`が正本、通知は合図、再取得の契機はDecision 3）でUIを自動更新する。新しいリソースの画面を足す場合も同じ方式に従う。

- **新しい通知は、既存の通知で合図にならず、かつ人の注意が要る遷移にだけ足す。** 2026-10-12の実装時の確認で、次のとおり絞った。
  - **Application**: `Ready`は`Release`がActiveになった時、`Degraded`は`Release`がFailedになった時に、同じ観測から同じ処理で決まる。既存の`release.rollout_succeeded`/`release.rollout_failed`が同じ瞬間に`application_id`付きで送られ、Application一覧の再取得の合図になる。`application.ready`/`application.degraded`は重複になるため足さない
  - **Job**: UIに画面がなく、足さない。画面を足す時点で、完了が数秒以内なら通知なし（ポーリングのみ）、そうでなければ別途検討する
  - **Bucket**: `bucket.ready`は足さない。作成のたびに`notification_events`へ永続化され、未読カウントに乗って通知センターを汚す一方、作成は短時間で、Decision 3のポーリングで拾える。`bucket.failed`（`BackendFailure`への遷移）は、人の対応が要るため足す。送信は遷移の1回で、再試行のたびには送らない。`<service>.notifications.receive`は既存の`storage.notifications.receive`を使う
  - **Environment**: 下記のとおりUIの進捗表示の対象外とし、通知も足さない
- **送信は遷移のたびに1回とし、reconcileのたびには送らない。** reconcilerがcondition（`status`）の変化を検出した時にのみ送り（Releaseの`rolloutObservation`と同じ形）、コントローラの再起動で再送しない
- **Environmentは、`status`（共通のResourceStatus、ADR-0136）をAPIで返す（2026-11-18に見直し、DES-17・IMP-44）。** 当初は「Project Serviceがk8sクライアントを持たず、CRDも遅延生成のため、進捗表示の対象外」としたが、IMP-13の `IsolationMissing` などで、利用者が失敗の原因に届かない場面が増えた。Project Serviceへk8s依存は足さず、Application ServiceのPlatform RPC `ApplicationPlatformService.GetEnvironmentStatus`（trusted system service限定、Project Serviceだけが呼べる）に、CRDの `NamespaceReady` 条件を共通の形へ写させる。`GetEnvironment`はその1件、`ListEnvironments`は各Environmentについて並行に呼ぶ（上限8、1件3秒）。呼び出し元が `cluster_id`（Environmentの行が持つ値）を渡し、Environmentの実在も呼び出し元が保証する。Application Service自身のクラスタ解決は、Applicationが有効なProjectでしか通らないため使わない。クラスタに届かない場合は、そのEnvironmentの `status` を空（不明）にして、一覧は失敗させない。
  - CRDが無いEnvironment（まだワークロードを作っていない）は `IN_PROGRESS/AwaitingProvisioning`。CRDは最初のワークロードの作成時に遅延生成される設計は変えない。
  - ただしProjectにワークロードを作るサービス（application・function・database・config。いずれも作成時に `envensure.Ensure` を呼ぶ）が1つも有効でなければ、待っても進まないので、Project Serviceが `IN_PROGRESS/NoWorkloadServiceEnabled` に置き換え、有効にするサービスを文言で示す（2026-11-23）。有効化の一覧はProjectごとに1回だけ読み、読めなければ置き換えない（不明を「無い」と報告しない）。
  - `NamespaceReady=True` は `AVAILABLE`。`False` の理由が `IsolationMissing`・`NamespaceConflict`・`ApplyFailed` は `FAILED`、それ以外は `IN_PROGRESS`。条件が無ければ `IN_PROGRESS/Pending`。`deletionTimestamp` があれば `DELETING`（finalizerはNamespaceの消滅を待たずに外すため、この状態は短い。INV-06）。
  - 通知は足さない。Consoleの一覧の再取得はDecision 3の方式に従う。
- 通知の`payload`の識別子名は、`build_id`/`release_id`/`application_id`/`environment_id`/`bucket_name`とする

### 4. 通知の宛先はPROJECTスコープ1本とし、個人宛て（PRINCIPAL）との二重送信はしない

CRDは作成者を保持しておらず、リコンサイラが非同期にstatusを更新する時点で宛先の個人を特定できない。また、サービスアカウントが起動した場合の分岐、PROJECT宛てとの重複排除も要る。「自分が起動したものだけ通知したい」ニーズが実際に出た時点で、別ADRで検討する。

### 5. `notification-bell`のストリームに再接続を入れる

`WatchNotifications`が切れた場合に、バックオフつきで再接続する。再接続時には、本ADR Decision 3の再取得を行う。

### 6. Watch RPC（streaming）の追加は、必要が確認できた箇所に限る

ステータスのポーリング＋通知で体験が足りない箇所だけ、streaming RPCを足す。最初の候補は、ビルドログ（現状`GetBuildLogs`はunary）の追従表示。リソース状態そのもののWatchは、数秒のポーリングで体験が不足すると確認できるまで追加しない。

### 7. 揮発イベントは本ADRの対象外とし、後回しにする

通知センターの履歴に残さず、`notification_events`にも書かずにPostgres NOTIFYだけで流す「揮発イベント」を足す案がある（NOTIFYはテーブルと無関係に使えるが、現状のNOTIFYペイロードは`recipient_id`のみで、読み出し先のテーブルを前提にしているため、イベント内容をペイロード（上限約8000バイト）に載せる設計変更が要る）。宛先をどう絞るか（受信者解決、または購読宣言＋接続時の権限確認）も未決である。必要になった時点で別ADRとする。

## Alternatives Considered

### Alternative 1: 進捗を通知イベントとして細かく送り、通知サービスで運ぶ
- **Pros**: 追加の仕組みが要らず、既存のストリームをそのまま使える
- **Cons**: ドロップ・順序なしのため、進捗表示に取りこぼしと逆順が出る。イベントごとにfan-out（IAM呼び出し）とPostgres書き込みが走る。進捗が未読カウント・履歴に残る
- **Why not**: 通知は「知らせ」で、状態の正本にならない。コストと通知センターの汚染も許容しにくい

### Alternative 2: 個人宛て（PRINCIPAL）で送る
- **Pros**: 受信者解決とカタログ登録が不要で、fan-outのコストがない
- **Cons**: CRDに作成者の記録が要る。SA起動時の扱い、チームメンバーに届かない点、Project宛てとの二重送信の重複排除
- **Why not**: 前提の変更が大きく、得られる効果に見合わない（Decision 4）

### Alternative 3: 通知なしのポーリングのみ
- **Pros**: 最もシンプルで、取りこぼしの問題がない
- **Cons**: 完了の反映が遅い。短周期にするとサーバ負荷が上がる
- **Why not**: すでにある終端通知を再取得の合図に使うだけで、遅延を小さくできる

### Alternative 4: リソースごとにWatch RPC（server streaming）を追加する
- **Pros**: 状態の変化をほぼ即時に反映できる
- **Cons**: 長寿命接続とCRD watch（informer）の負荷、接続中の認可の鮮度（途中で権限が剥奪された場合）、ゲートウェイのタイムアウトや再接続の運用、MCPアダプタのstreaming非対応
- **Why not**: 必要が確認できていない段階では過剰。必要な箇所に限って後から足せる（Decision 6）

### Alternative 5: 汎用の「リソース変更」ストリームを1本新設する
- **Pros**: 接続が1本で済む
- **Cons**: 購読対象の指定・認可・型の汎用化が複雑で、Kubernetesのwatchを作り直す規模になる
- **Why not**: 現時点では過剰

### Alternative 6: サービス間の状態イベント基盤（NATS JetStream、[ADR-0090](0090-nats-jetstream-for-platform-state-events-and-project-state-authz.md)）をUI向けにも使う
- **Pros**: 基盤が1つに揃う
- **Cons**: ブラウザへの配送はできず、結局Notification/Watch経由が要る。ADR-0090の見直し条件（購読者が増えない場合はNATSを手放す）に逆行する
- **Why not**: 目的に合わない

## Consequences

### Positive
- 通知サービス・通知センターは、進捗の知識を持たず「届けるだけ」の責務を保てる
- 新しい基盤・RPC・CRD変更なしで始められ、取りこぼしても最終的に収束する
- 通知の既存の送信元（`release.rollout_*`・`build.*`）をそのまま使える
- UIが進捗を表示するすべてのリソースで、同じ仕組みで自動更新される。個別のポーリング実装が画面ごとに増えない

### Negative
- 進捗の途中経過（マイルストーン以外）の反映は、低頻度のポーリング間隔で遅れる
- UI側に、通知と再取得契機の対応付け（`payload`のスキーマの暗黙の取り決め）が生まれる。`payload`の識別子名は、送信元とUIの間の取り決めになる
- 非終端状態の間のポーリングが残る（バックオフにより、サーバ負荷は小さいが、ゼロではない）
- Bucketの失敗通知の送信元（storage-controller）に通知の配線が要る。再試行での氾濫を、遷移検出で抑える

### Risks
- 通知の`payload`の識別子名が送信元ごとにばらつくと、UIの対応付けが煩雑になる。`application_id`/`release_id`/`build_id`/`environment_id`のキー名を、既存の送信元に合わせて固定する
- 「画面を開いている間だけ」の前提が崩れる（バックグラウンドタブでストリームが止まる等）と、フォーカス復帰時の再取得に依存する。Decision 3のフォーカス復帰の契機で補う
- 数秒のポーリングで体験が足りないと分かった場合は、Decision 6・7に従って、Watch RPCまたは揮発イベントを別ADRで検討する

## Related

- [ADR-0003](0003-crd-based-state-management.md): CRDの`status`が正本
- [ADR-0014](0014-connect-rpc-for-browser-api-access.md): Connect-RPC（streamingは`WatchNotifications`が前例）
- [ADR-0053](0053-notification-ingest-without-broker.md)・[ADR-0054](0054-notification-scope-and-permission-gated-fanout.md): 通知の配送保証・scope・LISTEN/NOTIFY
- [ADR-0090](0090-nats-jetstream-for-platform-state-events-and-project-state-authz.md): サービス間の状態イベント基盤（本ADRでは使わない）
- [notification-service-design.md](../design/notification-service-design.md) 3.3・6章
- [application-execution-design.md](../design/application-execution-design.md) 8章
