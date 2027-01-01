# PubSub

最終確認: 2026-11-21（main の `216d905a` 時点のコード）

PubSub Service（`pubsub-admin`）と、実際にメッセージを運ぶ Tenant NATS クラスタの連携を図にします。
共通の認証・認可・記録は [00-common-flows.md](./00-common-flows.md) を参照します。

## 先に押さえる構造

`pubsub-admin` は **Postgres を正本** にします。Topic と Subscription は「こうしたい」という行で、Tenant NATS クラスタの Stream と Consumer は、`pubsub-admin` 内の収束ループ（`Converger`）が後から作ります（`services/pubsub/converger.go`）。

| 概念 | Postgres の行 | NATS 側の実体 |
|---|---|---|
| Project | Account（`pubsub_accounts`） | Project ごとの NATS Account（JWT をクラスタの resolver に登録） |
| Topic | `pubsub_topics` | その Account の JetStream Stream |
| Subscription | `pubsub_subscriptions` | その Stream の durable pull Consumer |

重要な点が 5 つあります。

- RPC は **行を書くだけ** で、NATS には触りません。例外は `PublishMessage`、`PeekMessages`、`GetUsage` で、これらは NATS を直接呼びます。
- 収束ループは `pubsub-admin` と同じプロセスの goroutine です（`cmd/pubsub-admin/main.go` の `go converger.Run`）。別バイナリではありません。複数レプリカでも、行を `SKIP LOCKED` で借りるので二重に処理しません。
- NATS への管理操作は、Project の Account の署名鍵で **短命の管理ユーザー JWT** を作って接続して行います。Account JWT の登録・削除だけは system account のユーザーで行います。
- クライアントが実際にメッセージを送受信するときは、`pubsub-admin` を通りません。`IssueCredentials` で受け取った JWT で **NATS に直接つなぎます**。
- Project クォータ（Topic / Subscription の上限）は **Project Platform を呼ばず**、設定値（`StaticQuota`）で決めます。Account の上限も設定値（`StaticLimits`）です。

## RPC 一覧

### `PubSubService`（テナント向け）

| RPC | 認可（permission_key） | 他サービス呼び出し | 図 |
|---|---|---|---|
| CreateTopic | `pubsub.topics.create` | なし（Account が無ければ作る） | [あり](#topic-と-subscription-の作成と収束) |
| CreateSubscription | `pubsub.subscriptions.create` | なし | [あり](#topic-と-subscription-の作成と収束) |
| DeleteTopic / DeleteSubscription | `pubsub.topics.delete` / `pubsub.subscriptions.delete` | なし（DELETING にするだけ） | [あり](#削除と-project-削除時の後始末) |
| IssueCredentials | `pubsub.credentials.issuePublisher` または `pubsub.credentials.issueSubscriber`（`role` で決まる） | なし（Kubernetes Secret の鍵で署名） | [あり](#資格情報の発行と失効) |
| RevokeCredentials | `pubsub.credentials.revoke` | なし | [あり](#資格情報の発行と失効) |
| PublishMessage / PeekMessages | `pubsub.messages.publish` / `pubsub.messages.peek` | Tenant NATS | [あり](#コンソール向けのメッセージ発行と覗き見) |
| UpdateTopic / UpdateSubscription | `pubsub.topics.update` / `pubsub.subscriptions.update` | なし | 表のみ（制約は下記） |
| GetTopic / ListTopics / GetSubscription / ListSubscriptions | `pubsub.topics.read` など | なし | 表のみ |
| GetUsage | `pubsub.usage.read` | Tenant NATS（接続数・ストレージ） | 表のみ |
| GetLimits | `pubsub.usage.read` | なし（上限と現在数の比較） | 表のみ |

UpdateTopic / UpdateSubscription の制約（`services/pubsub/service.go`）:

- 変えられるのは上限値だけ（Topic は `retention_seconds` / `max_bytes` / `max_msg_bytes`、Subscription は `ack_wait_seconds` / `max_deliver`）。`name`、`topic_id`、`start_from` は変えられない。
- 古い `etag` は拒否する（`updated_at` 比較）。
- 変更は行に書くだけで、収束ループが Stream / Consumer に反映する。溜まったメッセージは保持される。

### `PubSubPlatformAdminService`（内部）

| RPC | 呼び出し元の制限 | 備考 |
|---|---|---|
| ListAllAccounts | Operator または信頼済みサービス | Project 横断の一覧。読み取り専用なので Operator も呼べる |
| SuspendAccount / ResumeAccount | 信頼済みサービスのみ。さらに呼び出し元サービスを `PlatformAutomation` に限る（`services/pubsub/platform_binding.go`） | [あり](#account-の強制停止と再開) |

### `ServiceOperatorService`（内部）

| RPC | 呼び出し元の制限 | 備考 |
|---|---|---|
| DescribeCatalog | 信頼済みサービスまたは Operator | 権限キー、定義済みロール（`pubsub.publisher` / `pubsub.subscriber`）、ライフサイクル（opt-in、削除時の後始末あり）を返す |
| OnProjectServiceEnabled | 信頼済みサービス | 何も準備しない（Account は最初の Topic で作る） |
| OnProjectDeleted | 信頼済みサービス | [あり](#削除と-project-削除時の後始末) |

## Topic と Subscription の作成と収束

`CreateTopic` は行を 1 つ書いて返します。Stream はその後で作られるため、返ってきた時点の Topic は `PENDING` です。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant PS as pubsub-admin<br/>(RPC)
    participant DB as Postgres
    participant CV as pubsub-admin<br/>(Converger)
    participant K as Kubernetes API<br/>(署名鍵 Secret)
    participant N as Tenant NATS

    C->>PS: CreateTopic(project_id, name, 上限値)<br/>(共通 A・共通 B: pubsub.topics.create)
    PS->>PS: 上限値と名前を検証 (0 は既定値)
    PS->>DB: Project の Topic 数を数え、クォータと比較
    alt 上限に達している
        PS-->>C: ResourceExhausted (QUOTA_EXCEEDED)
    end
    alt Account がまだ無い (最初の Topic)
        PS->>K: Account の NKey を作り、署名鍵を Secret に保存
        PS->>DB: Account を作成 (PENDING、競合したら勝者の行を採用)
        Note over PS,K: 競合に負けたら、作った署名鍵を削除する
    end
    PS->>DB: Topic を作成 (PENDING)
    PS-)PS: 監査ログ pubsub.topics.create (共通 D)
    PS-->>C: Topic (state=PENDING)

    loop 2 秒ごと、または仕事があるあいだ
        CV->>DB: 期限の来た Account を借りる (SKIP LOCKED)
        CV->>K: 署名鍵を読み、Account JWT を署名
        CV->>N: system account へ Account JWT を登録 ($SYS.REQ.CLAIMS.UPDATE)
        CV->>DB: Account を ACTIVE に (jwt_version が同じなら次回を再同期の時刻へ)
        CV->>DB: 期限の来た Topic を借りる
        CV->>N: Account の管理ユーザーで Stream を作成・更新 (EnsureStream)
        CV->>DB: Topic を ACTIVE に
        CV->>DB: 期限の来た Subscription を借りる
        CV->>N: Consumer を作成・更新 (EnsureConsumer)
        CV->>DB: Subscription を ACTIVE に
    end
```

押さえておく点:

- 1 回の収束は **Account → Topic → Subscription の順** です。Account が `ACTIVE` になる前に Topic を試すと「Account が ACTIVE になるのを待っている」という失敗を行に記録し、バックオフして再試行します（`activeAccount`）。
- `CreateSubscription` は、行を書くトランザクション内で Topic が存在し削除中でないことを確認します。Topic の Stream がまだ無い（`PENDING`）場合は、Consumer の収束が失敗して再試行されます。
- 収束した行も `Resync`（既定 5 分）ごとに再度 Ensure します。NATS 側が手で変えられたり消えたりしていると、その Ensure が **ドリフトとして直し**、メトリクスに出します（`Metrics.Drift`）。
- `signed_by`（Operator 鍵の公開鍵）を Account の行に記録するので、Operator 鍵のローテーション時に再署名が必要な Account の数を数えられます。
- 失敗は行に理由（最大 500 文字）と回数を記録し、バックオフします。シャットダウンが原因の失敗は記録しません。

## 資格情報の発行と失効

クライアント（アプリケーション）は `pubsub-admin` でメッセージを運ばず、NATS に直接つなぎます。`IssueCredentials` はそのための **短命のユーザー JWT** を署名して返します。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant PS as pubsub-admin
    participant IA as iam-authz
    participant DB as Postgres
    participant K as Kubernetes API<br/>(署名鍵 Secret)
    participant N as Tenant NATS
    participant CV as pubsub-admin<br/>(Converger)

    C->>PS: IssueCredentials(project_id, role, topic_id / subscription_id,<br/>user_public_key, ttl)
    PS->>PS: role に応じた権限キーを決める
    PS->>IA: CheckPermission(issuePublisher / issueSubscriber)  (共通 B)
    PS->>PS: role と対象の組み合わせを検証 (PUBLISHER は topic_id だけ、SUBSCRIBER は subscription_id だけ)
    PS->>DB: Topic (または Subscription と Topic) を取得して ACTIVE を確認
    PS->>DB: Account を取得、停止中なら拒否 (PermissionDenied)
    PS->>K: Account の署名鍵でユーザー JWT を署名<br/>(NKey は呼び出し側が持つ公開鍵に束縛、その Topic / Subscription だけに限定)
    PS-)PS: 監査ログ pubsub.credentials.issue (共通 D)
    PS-->>C: JWT、NATS の公開 URL、期限
    C->>N: JWT と自分の秘密鍵で接続し、publish / pull

    Note over C,CV: 失効
    C->>PS: RevokeCredentials(project_id, user_public_key)<br/>(共通 B: pubsub.credentials.revoke)
    PS->>DB: 失効を記録 (Revocation)
    PS->>DB: Account の jwt_version を進め、次回の収束を今にする
    PS-)PS: 監査ログ pubsub.credentials.revoke (共通 D)
    PS-->>C: OK
    CV->>DB: Account を借りる
    CV->>N: 失効リスト入りの Account JWT を登録
    N->>N: その鍵の既存接続を切り、新しい接続を拒否
```

押さえておく点:

- 秘密鍵は **呼び出し側が持ち**、`pubsub-admin` は公開鍵だけを受け取ります。発行した JWT は、その公開鍵に対応する秘密鍵がないと使えません。
- 発行の判定は **認可 → 形式 → 対象の存在** の順です。形式が不正なリクエストは、id が存在するかどうかを漏らさないように、先に検証で弾きます。
- 失効は NATS に直接届きません。`jwt_version` を進めて、収束ループが **失効リストを含む Account JWT を再登録** して初めて効きます。RPC が返った直後は、まだ切れていない接続があり得ます。
- Account が停止中（[強制停止](#account-の強制停止と再開)）なら、JWT は発行せず `PermissionDenied` を返します。

## コンソール向けのメッセージ発行と覗き見

`PublishMessage` と `PeekMessages` は、Console などが動作確認に使う RPC です。クライアントが NATS 資格情報を持たなくても使えます。通常のアプリの送受信には使いません。

| 手順 | 内容 |
|---|---|
| 認可 | 共通 B（`pubsub.messages.publish` / `pubsub.messages.peek`） |
| 検証 | データは空不可、ヘッダーは 16 個まで、`Nats-` で始まる名前は予約済みで拒否。データは Topic の `max_msg_bytes` 以下 |
| 状態 | Topic が `ACTIVE` で、Account が停止中でないこと |
| 実行 | Project の Account の管理ユーザーで NATS に接続し、publish する。Peek は **ordered consumer（一時的で ack しない）** で読むので、Subscription の配信状態を変えない |
| Peek（Subscription 指定あり） | Subscription が同じ Topic のもので `ACTIVE` であること。開始位置が未指定なら、Consumer の ack 済みの次から読む |
| 記録 | Publish は監査ログ `pubsub.messages.publish` を記録する（Peek は記録しない） |

## 削除と Project 削除時の後始末

`DeleteTopic` は **Stream を直接消しません**。Topic と、その Topic の Subscription を `DELETING` にするだけです。実体の削除は収束ループが行います。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant PS as pubsub-admin<br/>(RPC)
    participant DB as Postgres
    participant CV as pubsub-admin<br/>(Converger)
    participant N as Tenant NATS

    C->>PS: DeleteTopic(project_id, topic_id)<br/>(共通 B: pubsub.topics.delete)
    PS->>DB: Topic と、その PENDING / ACTIVE の Subscription を同じトランザクションで DELETING に
    PS-)PS: 監査ログ pubsub.topics.delete (共通 D)
    PS-->>C: Topic (state=DELETING)
    CV->>DB: 期限の来た Topic / Subscription を借りる
    CV->>N: Consumer を削除 (Stream や Account が無ければ済み扱い)
    CV->>N: Stream を削除
    CV->>DB: Topic を DELETED に (以降は一覧にも取得にも出ない)
```

Project 削除では、Project Service の後始末の仕組み（全体は [project.md](./project.md)）が `OnProjectDeleted` を呼びます。**何度呼んでも同じ結果になり、呼ぶたびに少し進む** 形です。

```mermaid
sequenceDiagram
    autonumber
    participant P as project-admin<br/>(後始末の駆動)
    participant PS as pubsub-admin<br/>(ServiceOperatorService)
    participant DB as Postgres
    participant CV as pubsub-admin<br/>(Converger)
    participant K as Kubernetes API<br/>(署名鍵 Secret)
    participant N as Tenant NATS

    P->>PS: OnProjectDeleted(project_id)  (共通 C: 信頼済みサービス)
    PS->>DB: Project の全 Topic を DELETING に (Subscription も連れて)
    PS->>DB: 残っている Topic と Subscription を数える
    alt 1 つでも残っている
        PS-->>P: IN_PROGRESS
        CV->>N: Consumer と Stream を削除
        CV->>DB: 行を DELETED に
        P->>PS: OnProjectDeleted (再度)
    end
    PS->>DB: Account を DELETING に (Converger が JWT を再登録しなくなる)
    PS->>N: Account を resolver から削除 ($SYS.REQ.CLAIMS.DELETE)
    PS->>K: 署名鍵の Secret を削除
    PS->>DB: Account を DELETED に
    PS-->>P: DONE
```

押さえておく点:

- **Account の削除は、Topic と Subscription が全部消えてから** です。先に消すと Stream が孤児になります。
- Account の削除は、`DELETING` に置く → NATS から消す → 署名鍵を消す → `DELETED`、の順です。途中で失敗しても、署名鍵などがそのまま残るので **やり直せます**。
- `PurgeProject` の失敗は RPC エラーにせず `FAILED`（理由つき）で返します。Project Service 側が理由を記録して再試行します。
- Stream を消すと、中のメッセージも消えます。猶予期間（tombstone）はありません。

## Account の強制停止と再開

Operator 向けの自動化が、`PubSubPlatformAdminService` で Project の Account を止めます。

```mermaid
sequenceDiagram
    autonumber
    participant A as プラットフォーム自動化<br/>(信頼済みサービス)
    participant PS as pubsub-admin<br/>(PlatformServer)
    participant DB as Postgres
    participant CV as pubsub-admin<br/>(Converger)
    participant N as Tenant NATS
    participant NW as notification-worker

    A->>PS: SuspendAccount(project_id, reason)  (共通 C)
    PS->>PS: 呼び出し元が信頼済みサービス、かつ PlatformAutomation か確認
    PS->>PS: reason が空でなく、project_id が UUID か確認
    PS->>DB: suspended_at と reason を記録、jwt_version を進める
    PS-)PS: 監査ログ pubsub.accounts.suspend (共通 D)
    PS-)NW: 通知 account.suspended (Project スコープ、警告) (共通 D)
    PS-->>A: PubSubAccount (suspended=true)
    CV->>DB: Account を借りる
    CV->>N: 制限付き (suspended) の Account JWT を登録
    N->>N: 新しい接続を拒否、既存の接続を切る
```

押さえておく点:

- 停止は **意図を行に記録するだけ** で、実際に効くのは収束ループが制限付き Account JWT を登録した時点です。
- 停止中は `IssueCredentials`、`PublishMessage`、`PeekMessages` が `PermissionDenied`（`ErrSuspended`）になります。
- `ResumeAccount` は同じ流れで、通知は `account.resumed`（情報）です。
- 既に停止中の Account への停止、停止していない Account への再開は、行を変えずに **現在の行をそのまま返します**（冪等。`setSuspended`）。ただし監査ログと通知は、行が変わらなくても記録・送信されます。Account が存在しなければ `NotFound` です。

## 根拠

| 内容 | 場所 |
|---|---|
| Topic / Subscription の作成・更新・削除、Account の確保 | `services/pubsub/service.go` |
| 収束ループ（Account → Topic → Subscription、リース、再同期） | `services/pubsub/converger.go` |
| 行の状態遷移（PENDING → ACTIVE、DELETING → DELETED、リース） | `db/pubsubrepo/repo.go`、`topic_repository.go`、`account_repository.go` |
| Tenant NATS への操作（Account JWT の登録・削除、Stream、Consumer、管理ユーザー接続） | `services/pubsub/nats_backend.go` |
| 資格情報の発行・失効、使用量、上限 | `services/pubsub/credentials.go` |
| メッセージの発行・覗き見 | `services/pubsub/messages_service.go`、`services/pubsub/nats_messages.go` |
| Project 削除時の後始末 | `services/pubsub/purge.go`、`services/pubsub/service_operator_server.go` |
| Account の停止・再開、横断一覧 | `services/pubsub/platform_service.go`、`services/pubsub/platform_server.go` |
| 呼び出し元サービスの制限 | `services/pubsub/platform_binding.go` |
| 認可と監査の呼び出し位置 | `services/pubsub/connect_server.go`、`services/pubsub/audit.go` |
| 通知 | `services/pubsub/notification.go` |
| 権限キーと定義済みロール | `services/pubsub/permissions.go` |
| 既定値と上限値、クォータ | `services/pubsub/limits.go` |
| 呼び先の配線 | `cmd/pubsub-admin/main.go` |

本書では確認していない点: Traefik での `pubsub-admin` の経路、Tenant NATS クラスタの構成（resolver、allow_delete の設定、レプリカ数）、`pubsub-admin` を呼ぶ側のクライアント（CLI / SDK / Console）、Operator 鍵のローテーション時の再署名の運用手順。
