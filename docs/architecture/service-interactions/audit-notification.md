# 監査ログと通知

最終確認: 2026-11-21（main の `216d905a` 時点のコード）

監査ログ（`audit-writer`・`audit-admin`）と通知（`notification-worker`・`notification-admin`）の連携を図にします。
共通の認証・認可は [00-common-flows.md](./00-common-flows.md) を参照します。
各サービスが「記録を送る側」から見た流れは、共通 D に 1 枚だけあります。本書は **受ける側の内部** と、**照会・保持・配信** の流れを扱います。

## 先に押さえる構造

どちらも「書く側」と「読む側」が別プロセスです。

| サービス | 役割 | 正本 | 呼ぶ相手 |
|---|---|---|---|
| audit-writer | 監査イベントの取り込み（gRPC `RecordEvents`） | ClickHouse（ホット層） | Postgres（保持ポリシーの参照） |
| audit-admin（常駐） | 照会、保持ポリシーの更新、Operator 向け照会 | ClickHouse、Postgres（保持ポリシーとアーカイブ実行履歴） | IAM Authz、IAM Platform Admin、Storage |
| audit-admin（`archive` Job） | 署名付きアーカイブの書き出し | Project の Bucket（Storage 経由） | IAM Platform Admin、Storage |
| audit-admin（`prune` Job） | 期限切れパーティションの削除 | ClickHouse | なし |
| notification-worker | 通知イベントの取り込み（gRPC `PublishEvents`）、宛先の解決、外部 Webhook への配信 | Postgres | IAM Admin、IAM Authz、IAM Platform Admin、Slack / Discord |
| notification-admin | 通知の照会、既読、リアルタイム配信、Webhook 宛先の管理、Operator の送信 | Postgres | IAM Authz、notification-worker、audit-writer |

- 通知は、書き込みが `notification-worker`、`LISTEN` と配信が `notification-admin` と分かれる。2 つをつなぐのは Postgres の `NOTIFY` だけで、直接は呼び合わない。
- 取り込み口（`RecordEvents`、`PublishEvents`）は Traefik を通らない。どちらも呼び出し側の Bearer を自分で JWKS 検証する。検証用の audience は ingest 専用に分かれている。
- 照会の口（`audit-admin`、`notification-admin`）は Traefik の ForwardAuth を通る。Operator 向けは内部の entryPoint だけに出ている。

## RPC 一覧

### 監査ログ

| RPC | サービス | 認可 | 他サービス呼び出し | 図 |
|---|---|---|---|---|
| RecordEvents | audit-writer | 信頼済みサービスの Bearer（`source_service` の完全一致） | Postgres（保持ポリシー） | [あり](#監査イベントの取り込み) |
| UpdateRetentionPolicy | audit-admin | `CheckPermission`（`audit.retentionpolicies.update`） | Storage、IAM Platform Admin | [あり](#保持ポリシーの更新とアーカイブ先の確認) |
| GetRetentionPolicy | audit-admin | `CheckPermission`（`audit.retentionpolicies.read`） | なし | 表のみ |
| ListAuditEvents、GetAuditEvent、GetArchiveSigningKeys | audit-admin | `CheckPermission`（`audit.events.read`） | なし | 表のみ（Project で絞った ClickHouse 読み取り） |
| ListPlatformAuditEvents、GetPlatformAuditEvent | audit-admin（Platform） | Operator または信頼済みサービス（claim） | なし | 表のみ（内部 Project に固定） |
| ListArchiveBuckets | audit-admin（Platform） | 同上 | なし | 表のみ（バケット名だけを返す。資格情報は返さない） |
| （Job）archive | audit-admin | なし（Job の資格情報） | IAM Platform Admin、Storage | [あり](#アーカイブの書き出し) |
| （Job）prune | audit-admin | なし（専用の ClickHouse ユーザー） | なし | [あり](#期限切れパーティションの削除) |
| OnProjectDeleted | audit-admin | 信頼済みサービス | なし | [表](#project-削除時の後始末) |

### 通知

| RPC | サービス | 認可 | 他サービス呼び出し | 図 |
|---|---|---|---|---|
| PublishEvents | notification-worker | 信頼済みサービスの Bearer | なし（Postgres に書くだけ） | [あり](#通知イベントの取り込みと宛先の解決) |
| （内部）fan-out | notification-worker | なし（Postgres のキュー） | IAM Admin、IAM Authz、IAM Platform Admin | [あり](#通知イベントの取り込みと宛先の解決) |
| （内部）外部宛先への配信 | notification-worker | なし（Postgres のキュー） | Slack / Discord の Webhook | [あり](#slack--discord-への配信) |
| WatchNotifications | notification-admin | 本人のみ（ForwardAuth のヘッダ） | なし | [あり](#watchnotifications) |
| ListNotifications、GetUnreadCount、MarkAsRead、MarkAllAsRead | notification-admin | 本人のみ | なし | 表のみ（受信者は常に呼び出した本人） |
| Create / Update / Delete / TestDestination | notification-admin | `CheckPermission`（`notification.destinations.create` / `update` / `delete`。Testは`update`） | audit-writer、Slack / Discord | 表のみ（成功した書き込みを監査ログへ記録） |
| List / GetDestination | notification-admin | `CheckPermission`（`notification.destinations.read`） | なし | 表のみ |
| SendNotification | notification-admin（Platform） | Operator または信頼済みサービス | notification-worker | [あり](#operator-による通知の送信) |
| ListNotifications、WatchNotifications、MarkAsRead | notification-admin（Platform） | 同上 | なし | 表のみ（本人宛のみ。実装は tenant 版を再利用） |
| OnProjectDeleted | notification-worker | 信頼済みサービス | なし | [表](#project-削除時の後始末) |
| OnProjectServiceEnabled | notification-worker | 信頼済みサービス | IAM Platform Admin | [表](#project-削除時の後始末) |

## 監査イベントの取り込み

送り手は共通 D の `pkg/auditlog` クライアントです。ここでは `audit-writer` が 1 回の `RecordEvents` をどう処理するかを示します。

```mermaid
sequenceDiagram
    autonumber
    participant AC as pkg/auditlog Client<br/>(送り手のバックグラウンド)
    participant I as audit-writer<br/>(auth interceptor)
    participant H as audit-writer<br/>(RecordEvents)
    participant R as 保持クラス解決<br/>(RetentionResolver)
    participant PG as Postgres
    participant B as Batcher<br/>(group commit)
    participant CH as ClickHouse

    AC->>I: RecordEvents (Bearer)
    I->>I: JWT をローカル検証 (ingest 専用 audience)
    I->>I: 信頼済みサービスか、全イベントの source_service が認証名と一致か
    alt 不一致
        I-->>AC: PermissionDenied (バッチ全体を拒否)
    end
    I->>H: ハンドラへ
    H->>H: イベントごとに検証
    Note over H: 不正なイベントは REJECTED_VALIDATION を返す。再送されない
    H->>H: source_service ごとのレート制限
    alt 上限超過
        H-->>AC: ResourceExhausted (バッチ全体。送り手は待って再送)
    end
    H->>R: Project ごとに retention_class を解決 (バッチ内で 1 回)
    alt キャッシュなし、かつ Postgres が使える
        R->>PG: 保持ポリシーを参照
        PG-->>R: retention_class
    else 参照に失敗
        R-->>H: 既定クラスへフォールバック (記録は止めない)
    end
    H->>B: Submit (ブロックしてコミットを待つ)
    B->>B: 複数リクエストを 1 回の insert にまとめる
    B->>CH: BatchInsert (イベント ID 集合から作った dedup token)
    alt 一時的な失敗
        B->>CH: 同じバッチ、同じ token で再試行 (指数バックオフ)
    end
    CH-->>B: 成功
    B-->>H: nil
    H-->>AC: 全イベント ACCEPTED
```

押さえておく点:

- **認証名は信頼済みの claim とセットで見る。** テナントは自分のサービスアカウントに好きな名前を付けられるため、名前だけでは信用しない。per-cluster のサービスアカウントはサービス名を持たず、サービスグループ名で代用する。
- **応答はコミット後。** `Submit` はバッチが ClickHouse に入るか、諦めるまで返らない。ACCEPTED を受け取った送り手は、そのイベントを再送しない。
- **再送しても重複しない。** バッチは、イベント ID の集合から作る dedup token を付けて入れる。応答が届かなかったがコミット済み、という場合の再試行も 1 回分になる。
- **失敗の写像:**

  | 原因 | 返す status | 送り手の動き |
  |---|---|---|
  | レート制限、キュー満杯 | `ResourceExhausted` | バックオフして再送 |
  | シャットダウン中、コミット失敗（再試行を使い切った） | `Unavailable` | 再送（別の replica へ） |
  | ストアが永続的に拒否（`ErrInvalidEvent` など） | `Internal` | バッチを分割して不正なイベントを切り分ける |

- **1 回の呼び出しの件数に上限がある。** 超えたら `InvalidArgument`（バッチ全体）。検証でイベントが 1 件も残らなければ、ClickHouse には書かず、各イベントの結果だけを返す。
- **保持クラスは書き込み時に決まる。** パーティションキーの一部なので、後でポリシーを変えても既存の行は動かない。内部用 Project は 365d に固定され、ポリシーを更新しても効かない。
- **保持ポリシーの参照が落ちても記録は止まらない。** 既定クラスで書く。監査ログが Postgres の可用性に依存しないための選択。

## 保持ポリシーの更新とアーカイブ先の確認

`UpdateRetentionPolicy` は、アーカイブを **オンにする瞬間だけ** Storage に問い合わせます。

```mermaid
sequenceDiagram
    autonumber
    actor U as ユーザー / CLI
    participant AA as audit-admin
    participant AZ as IAM Authz
    participant PG as Postgres
    participant IP as IAM Platform Admin
    participant ST as storage-admin
    participant AW as audit-writer

    U->>AA: UpdateRetentionPolicy
    AA->>AZ: CheckPermission (audit.retentionpolicies.update)
    AZ-->>AA: allowed
    AA->>PG: 現在のポリシーを取得
    AA->>AA: update_mask を解決し、変更後の値を組み立てる
    opt アーカイブを無効にする
        AA->>AA: confirm_archive_disable が project_id と一致しなければ拒否
    end
    opt アーカイブが無効から有効に変わる
        AA->>IP: GrantRoleToServiceGroup (storage.buckets.reader)
        IP-->>AA: OK (AlreadyExists も成功扱い)
        AA->>ST: GetBucket (Audit 自身の資格情報)
        ST-->>AA: バケットの状態
        Note over AA: 無い、削除待ち、Storage 未有効化は FailedPrecondition<br/>バージョニングが無効なら警告を付けて続行
    end
    AA->>PG: Upsert (バケットの固定とアーカイブ有効の整合は DB 側でも検査)
    AA-)AW: 変更を監査イベントとして記録 (対象 Project の履歴に残る)
    AA-->>U: 更新後のポリシー (警告を含む)
```

押さえておく点:

- **アーカイブ有効中はバケットを変えられない**（`FailedPrecondition`）。変えるには、いったん無効にする。
- **無効化には確認が要る。** 無効にすると、書き出していないイベントは保持期限が来たときに消える。そのため `confirm_archive_disable` に project_id を入れさせる。
- **Storage への問い合わせは「オンにする瞬間」だけ。** 有効なポリシーの他の項目を編集するときは Storage を呼ばない。Storage の障害で無関係な編集が止まらない。
- **Audit は Storage を自分の資格情報で呼ぶ。** 確認の結果は、依頼したユーザーの権限ではなく、アーカイブ Job が実際に届く範囲を表す。
- 拒否も記録対象。権限ガードの拒否は共通のガードが記録し、このRPCは自分で、より具体的な action で記録する（二重に記録しない）。

## アーカイブの書き出し

`audit-admin archive` は CronJob から起動される短命のプロセスです。署名鍵と Storage の資格情報を持つのはこの Job だけです。

```mermaid
sequenceDiagram
    autonumber
    participant J as audit-admin archive<br/>(Job)
    participant PG as Postgres
    participant CH as ClickHouse
    participant IP as IAM Platform Admin
    participant ST as storage-admin
    participant S3 as SeaweedFS (S3)

    J->>PG: アーカイブ有効な Project を列挙
    loop Project ごと (1 つ失敗しても他は続ける)
        J->>PG: Project 単位のロックを取得
        alt 別の Job が保持中
            J->>J: スキップ (重なった実行では普通のこと)
        end
        J->>PG: ロックの下でポリシーを再読込
        alt アーカイブが無効
            J->>J: スキップ
        end
        J->>PG: 前回成功した run の watermark を取得
        alt 前回の watermark から、マージン (10 分) 分も時間が進んでいない
            J->>J: スキップ
        end
        J->>PG: run を開始 (watermark = 現在 - マージン 10 分)
        loop 前回の watermark から今回の watermark までをページ送り
            J->>CH: ListForExport (after, through]
            opt 最初の書き込みの前 (Project ごと)
                J->>IP: GrantRoleToServiceGroup (storage.data.writer。AlreadyExists は成功扱い)
                J->>ST: GetStorageCredentials (WRITE)
                ST-->>J: 一時的な書き込み専用の資格情報 (期限まで再利用)
            end
            J->>S3: NDJSON のデータオブジェクトを書く (1 つ最大 5 万件)
        end
        opt 初回 / 新しいバケット / 署名鍵のローテーション直後
            J->>S3: 署名鍵の公開鍵を audit/keys/ に書く (最初のマニフェストの直前)
        end
        J->>S3: 署名付きマニフェストとその署名を書く
        J->>PG: run を成功にして watermark を進める
        Note over J: どこかで失敗したら run を失敗にして終了 (watermark は動かさない)
    end
```

押さえておく点:

- **マニフェストは最後に書く。** 書いていないオブジェクトを保証するマニフェストが、バケットに存在しないようにするため。
- **失敗した run は watermark を動かさない。** 次の run が同じ範囲を書き直す。失敗した run のオブジェクトはバケットに残るが（資格情報は削除できない）、どのマニフェストにも載らない。
- **マニフェストは前回のハッシュを持つ。** 鎖状につながり、欠落を検出できる。バケットが変わったときは、前のバケットの名前とハッシュを記録する。
- **イベントが無くても run は成功する。** 静かな Project でも watermark を進めないと、prune がパーティションを消せない。
- **Audit は書き込み専用。** 自分が書いたアーカイブを読み戻す権限を持たない。読み取りは Operator 側の複製 Job が、`ListArchiveBuckets` で得たバケット名と、Storage から別に得る読み取り資格情報で行う。
- Storage 側の資格情報の発行は [storage-registry.md](./storage-registry.md) の「データ用の資格情報の発行」を参照。

## 期限切れパーティションの削除

`audit-admin prune` は **アーカイブが追いついているときだけ** 消します。専用の ClickHouse ユーザー（パーティションの列挙と DROP ができ、イベントは読めない）で動きます。

```mermaid
sequenceDiagram
    autonumber
    participant J as audit-admin prune<br/>(Job)
    participant CH as ClickHouse
    participant PG as Postgres

    J->>CH: パーティションを列挙 (専用ユーザー)
    loop パーティションごと
        J->>J: 期限 = 月末 + 保持クラスの日数
        alt 期限前
            J->>J: 何もしない
        else 未知の保持クラス
            J->>J: 保留 (消さない。結果に理由を残す)
        end
        J->>CH: そのパーティションに行を持つ Project と最新の recorded_at
        loop Project ごと
            J->>PG: 保持ポリシーを参照
            alt アーカイブ有効
                J->>PG: 最後に成功した run の watermark
                Note over J: run が無い、または watermark が最新行より先でなければ保留
            end
        end
        alt 保留理由なし
            J->>CH: DROP PARTITION
        else 1 つでも保留理由あり
            J->>J: 保留 (警告ログに Project と遅れを残す)
        end
    end
```

押さえておく点:

- **保留はデータを失わない。** 容量を使い続けるだけ。アーカイブが止まると watermark の遅れが伸びるので、この警告ログが止まったことを知る手がかりになる。
- **アーカイブ無効の Project は待たずに消す。** エクスポート済みかどうかに関係なく、保持期限で消える。
- **判断できないときは消さない。** ポリシー、run、最新行のどれかが読めなければ、そのパーティションは保留かエラーとして扱う。1 つの失敗は他のパーティションを止めない。

## 通知イベントの取り込みと宛先の解決

通知の宛先は 4 つの scope で決まり方が違います。**取り込みの RPC は IAM を呼びません。** Project の受信者を解決するのには数秒かかり得るためで、解決は後続のワーカーが行います。

| scope | 宛先 | 解決の方法 |
|---|---|---|
| PRINCIPAL | 指定した 1 人 | 取り込み時点で分かっている。受信者の行は作らない |
| GLOBAL | 全員 | 受信者の行は作らない。照会が直接見る |
| PROJECT | その Project で `<source_service>.notifications.receive` を持つ人 | fan-out ワーカーが IAM で解決する |
| OPERATOR | 全 Operator と、受信を希望する信頼済みサービス | fan-out ワーカーが IAM で解決する |

```mermaid
sequenceDiagram
    autonumber
    participant PC as pkg/platformevents Client<br/>(送り手)
    participant NW as notification-worker<br/>(PublishEvents)
    participant PG as Postgres
    participant FW as notification-worker<br/>(FanOutWorker)
    participant IA as IAM Admin
    participant IZ as IAM Authz
    participant IP as IAM Platform Admin

    PC->>NW: PublishEvents (Bearer)
    NW->>NW: JWT 検証、信頼済みサービスか確認、認証名を source_service にする
    NW->>NW: イベントごとに検証 (不正なものは REJECTED_VALIDATION)
    NW->>PG: CreateBatch (PROJECT / OPERATOR は fan-out 待ちの印を付ける)
    PG-->>NW: 結果 (保存 / 重複 / 削除済み Project のため破棄)
    opt PRINCIPAL / GLOBAL で新規に保存された
        NW-)PG: pg_notify (受信者 ID。失敗してもログのみ)
    end
    NW-->>PC: 全イベント ACCEPTED

    loop 常時 (1 秒間隔、満杯なら続けて)
        FW->>PG: ClaimFanOut (リース 2 分)
        PG-->>FW: 待ちのイベント (最大 50 件)
        par イベントごと (同時 4 件まで)
            alt PROJECT
                FW->>IA: ListRoleBindings (Project)
                loop GROUP の principal ごと
                    FW->>IA: ListGroupMembers (入れ子は再帰、展開済みは飛ばす)
                end
                FW->>IZ: CheckPermissionForPrincipals (候補を 1 回でまとめて確認)
                IZ-->>FW: principal ごとの allowed
            else OPERATOR
                FW->>IP: ListOperators
                FW->>IP: ListTrustedSystemServices (受信を希望するものだけ採用)
            end
            FW->>PG: AddRecipients (冪等)
            FW-)PG: pg_notify を受信者ごとに 1 往復でまとめて発行
            FW->>PG: MarkFanOutDone
        end
    end
```

押さえておく点:

- **重複は成功扱い。** 同じ ID を再送されても ACCEPTED を返し、通知（NOTIFY）もやり直さない。保存の失敗だけが、バッチ全体の `Internal` になる。送り手の再送で、保存済みの分は重複として受理される。
- **削除済み Project のイベントは受理して捨てる。** 再送しても成功しないため、ACCEPTED を返して止める。通知も fan-out もしない。
- **fan-out の失敗はイベントを待ちのまま残す。** リースが切れると別の claim が再試行する。`AddRecipients` が冪等なので、途中まで進んだ分があっても収束する。replica を複数並べられるのは、claim が同じイベントを 1 つのワーカーにだけ渡すから（コード上のコメントは `SKIP LOCKED`）。
- **NOTIFY は取りこぼしてよい。** 正本は Postgres の行で、NOTIFY は「起こす合図」にすぎない。失敗は遅延を生むだけで、再接続や `ListNotifications` が追いつかせる。
- **IAM の呼び出しは fan-out だけ。** 通知を送る側のサービスは、受信者を知らなくてよい。
- **受信者の権限キーは送り手のサービス名から作る**（`<service>.notifications.receive`）。`ListRoleBindings` は IAM Admin のテナント向け RPC で、通常の `CheckPermission` で守られている。これを通すため、Project でこのサービスが有効になったとき、notification-worker のサービスグループへ `iam.security.reviewer` が自己付与される（[project.md](./project.md) の CreateProject を参照）。
- **IAM が落ちても Webhook 宛先への配信は止まらない。** 配信の予約を先に行い、そのあとで受信者の解決を行う（次節）。

## Slack / Discord への配信

Webhook 宛先（Slack、Discord）への配信は、fan-out と同じワーカーが、**受信者の解決より先に** キューへ積みます。配信用の鍵が設定されているときだけ有効です。

```mermaid
sequenceDiagram
    autonumber
    participant FW as notification-worker<br/>(FanOutWorker)
    participant PG as Postgres
    participant DW as notification-worker<br/>(DeliveryWorker)
    participant WH as Slack / Discord<br/>(Webhook)

    FW->>PG: 宛先ごとの配信を予約 (PROJECT / OPERATOR のみ。冪等)
    FW->>FW: 続けて受信者の解決 (前節。IAM が落ちていれば失敗して再試行)

    loop 常時 (1 秒間隔)
        DW->>PG: 無効化された宛先の配信を失敗にする
        DW->>PG: ClaimDue (リース 2 分、宛先ごとに最短 1 秒間隔)
        PG-->>DW: 期限が来た配信 (最大 20 件)
        par 配信ごと (同時 4 件まで)
            DW->>DW: 封印された Webhook URL を鍵で開く
            DW->>WH: 送信 (SSRF 対策付きの HTTP クライアント)
            alt 成功
                DW->>PG: 配信済みにする
            else 永続的な失敗 (4xx。408 と 429 を除く) または 8 回目の失敗
                DW->>PG: 失敗にする。連続 5 回で宛先を無効化
                opt 無効化された
                    DW-)PG: 作成者宛の PRINCIPAL 通知を書き、pg_notify
                end
            else 一時的な失敗
                DW->>PG: 再試行を予約 (30 秒から倍々。429 は Retry-After を 10 分まで尊重)
            end
        end
    end
```

押さえておく点:

- **保証するのは少なくとも 1 回の配信。** 成功の記録に失敗すると、リース切れ後にもう一度送られる。
- **URL は平文で持たない。** 宛先の Webhook URL は暗号化（封印）して保存し、送る直前にだけ開く。復号に失敗しても、理由は固定の文言しか記録しない（エラーに URL が混ざり得るため）。
- **無効化の通知は PRINCIPAL scope の通知を直接書く。** 宛先自身のチャネルは、いま失敗した当のものなので使わない。宛先の作成者の通知ベルに出る。
- fan-out ワーカーが動いていないときも、配信の予約だけはワーカーが行う（IAM の設定が無い環境でも Webhook 宛先は使える）。

## WatchNotifications

リアルタイム配信は、`notification-worker` が `pg_notify` を発行し、`notification-admin` の各 replica が `LISTEN` している、という **Postgres 経由の間接的な連携** です。

```mermaid
sequenceDiagram
    autonumber
    actor U as ユーザー<br/>(Console / CLI)
    participant TR as Traefik
    participant NA as notification-admin<br/>(WatchNotifications)
    participant BR as Broker<br/>(replica 内)
    participant LS as Listener<br/>(replica ごとに 1 本の LISTEN)
    participant PG as Postgres
    participant NW as notification-worker

    LS->>PG: LISTEN notification_events (専用の接続を 1 本保持)
    U->>TR: WatchNotifications (ストリーム)
    TR->>NA: ForwardAuth の後、ヘッダ付きで転送
    NA->>BR: Subscribe (受信者 = 呼び出した本人)
    NA->>PG: 現在の watermark を取得
    NA->>PG: watermark より後を取得して送信 (追いつき)

    NW-)PG: pg_notify (受信者 ID、または全員宛の "*")
    PG-)LS: NOTIFY
    LS->>BR: Publish (受信者 ID)
    BR-->>NA: 起床 (連続した合図は 1 つにまとめる)
    NA->>PG: 前回のカーソルより後を取得
    NA-->>U: 新しい通知を送信
```

押さえておく点:

- **合図にデータは載らない。** 起こされた側が Postgres を読み直す。NOTIFY を取りこぼしても行は残り、次の起床か再接続で追いつく。
- **Subscribe を watermark の取得より先に行う。** 取得の直後にコミットされたイベントを取りこぼさないため。
- **過去の再生はしない。** 接続した時点より後だけを流す。切断中の分は、クライアントが `ListNotifications` で補う。
- **LISTEN は PgBouncer などの外部プーラーを通さない。** 接続を 1 本保持し続けるので、プーラー越しだと NOTIFY が届かない。replica を増やすと、その数だけ Postgres への専用接続が増える。
- **受信者は常に呼び出した本人。** リクエストに受信者のフィールドは無く、他人の通知は覗けない。

## Operator による通知の送信

`SendNotification` は **書き込みの経路を増やさず**、他のサービスと同じ取り込み口を通ります。

```mermaid
sequenceDiagram
    autonumber
    actor OP as Operator
    participant NA as notification-admin<br/>(Platform)
    participant PC as pkg/platformevents Client
    participant HY as Hydra
    participant NW as notification-worker

    OP->>NA: SendNotification (内部 entryPoint)
    NA->>NA: Operator または信頼済みサービスか (claim)
    NA->>NA: scope、message の長さ、project_id / principal_id の必須を検証
    NA->>PC: Record (message を event_type にして記録)
    NA->>PC: Flush (応答を待つ)
    PC->>HY: Client Credentials で ingest 用トークン取得
    PC->>NW: PublishEvents
    NW-->>PC: ACCEPTED
    PC-->>NA: 完了
    NA-->>OP: notification_id
```

押さえておく点:

- **Flush で同期的に成否を返す。** 通常の `Record` は応答を待たないが、Operator には送れたかどうかを返す必要があるため。失敗は `Unavailable`。
- **長さの検証を先に行う。** `Flush` は「worker が応答したか」しか返さず、拒否の理由を返さない。長すぎるメッセージを先に弾かないと、Operator には理由の分からない `Unavailable` が返る。
- 送られた通知は、通常のイベントと同じ経路で fan-out され、ベルに出る。特別な形式は無い。

## Project 削除時の後始末

Project 削除では、Project Service の後始末の仕組みが、各サービスの `OnProjectDeleted` を呼ぶ。呼ぶ順序（依存される側を後）、同じ段の並列呼び出し、再試行の間隔は [project.md の「Project 削除の後始末」](./project.md#project-削除の後始末)にある。このRPCは冪等で、呼び出しが再試行と進捗の確認を兼ねる。

| サービス | やること | 戻り値 |
|---|---|---|
| audit-admin | アーカイブを無効にする。イベントは消さない（保持期限で消える）。進行中の run があれば待つ | run が走っていれば `IN_PROGRESS`、無ければ `DONE`。失敗は `FAILED` と理由 |
| notification-worker | その Project の通知をすべて削除する（既読・未読とも） | `DONE`。失敗は `FAILED` と理由 |

- audit-admin は、アーカイブを **先に無効にしてから** run の有無を確かめる。確かめたあとで新しい run が始まることがないようにするため。始まる Job はロックの下でポリシーを読み直し、無効になっていれば何も書かない。Storage がまもなく消すバケットへ書き続けない。
- 削除後に、まだ送られてくるその Project の通知イベントは、受理して捨てる（[取り込みの節](#通知イベントの取り込みと宛先の解決)）。
- notification-worker の `OnProjectServiceEnabled` は、Project がこのサービスを有効にしたときに、worker のサービスグループへ `iam.security.reviewer` を付与する（自己付与。冪等）。これが fan-out で受信者を解決するための前提になる。

## 根拠

| 内容 | 場所 |
|---|---|
| 監査の取り込み認証 | `services/audit/auth.go` (`NewIngestAuthInterceptor`) |
| 監査の取り込み | `services/audit/server.go` (`RecordEvents`、`admit`、`submitStatus`) |
| 保持クラスの解決 | `services/audit/retention.go` (`RetentionResolver.Resolve`)、`cmd/audit-writer/ingest.go` |
| group commit と再試行 | `services/audit/batcher.go` (`Submit`、`flush`、`insertWithRetry`、`dedupToken`) |
| 保持ポリシー更新 | `services/audit/retention_server.go` (`updateRetentionPolicy`、`checkArchiveBucket`) |
| バケットの確認 | `services/audit/bucket_verifier.go` |
| アーカイブ Job | `services/audit/archiver.go` (`ArchiveProject`)、`cmd/audit-admin/archive.go` (`archiveAll`、`runArchive`) |
| アーカイブの書き込み資格情報 | `services/audit/s3_object_store.go` |
| prune | `services/audit/pruner.go`、`cmd/audit-admin/prune.go` |
| Operator 向け照会 | `services/audit/platform_server.go` |
| Project 削除 | `services/audit/service_operator_server.go`、`services/notification/service_operator_server.go` |
| 通知の取り込み認証 | `services/notification/auth.go` |
| 通知の取り込み | `services/notification/server.go` (`PublishEvents`、`store`、`notifyDirect`) |
| fan-out | `services/notification/fanout_worker.go`、`fanout.go` (`ResolveProject`、`ResolveOperator`) |
| 配信の予約 | `services/notification/delivery_enqueue.go` |
| Webhook 配信 | `services/notification/delivery_worker.go`、`destination_disabled.go` |
| リアルタイム配信 | `services/notification/listener.go`、`broker.go`、`query_server.go` (`WatchNotifications`) |
| Operator の送信 | `services/notification/platform_server.go` (`SendNotification`) |
| ワーカーの配線 | `cmd/notification-worker/main.go`、`cmd/notification-admin/main.go` |
