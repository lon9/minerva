# Storage と Registry

最終確認: 2026-11-21（main の `216d905a` 時点のコード）

Storage（`storage-admin`・`storage-controller`）と Registry（`registry-admin`・`registry-credential-provider`・`registry-s3-credentials`）の連携を図にします。
共通の認証・認可・記録は [00-common-flows.md](./00-common-flows.md) を参照します。
この 2 つは **資格情報を発行する側** として、他のサービスから最も多く呼ばれます。呼び出し元の側は [build.md](./build.md) にも出てきます。

## 先に押さえる構造

どちらも DB を持ちません。

| サービス | 正本 | 備考 |
|---|---|---|
| Storage | Bucket CRD（Project ごとの Namespace `proj-<project_id>-storage`） | 実体は SeaweedFS。物理名は `bkt-<Bucket の UID>` |
| Registry | zot（OCI レジストリ）自身 | `registry-admin` は zot の前段の認証サーバーと管理 API |

| 役割 | 担当 | 呼ぶ相手 |
|---|---|---|
| Bucket の作成・削除要求・復元、データ用の資格情報の発行 | storage-admin | IAM Authz、SeaweedFS（STS） |
| システムバケットの作成と資格情報の発行（他サービス向け） | storage-admin（`StoragePlatformAdminService`） | SeaweedFS（S3、STS） |
| Bucket の実体の作成・削除、使用量の計測 | storage-controller | SeaweedFS（S3） |
| イメージ pull / push の Bearer トークン発行 | registry-admin（`/token`、HTTP） | Hydra、IAM Authz、IAM Platform Admin |
| リポジトリ / タグの参照・削除 | registry-admin（`RegistryService`） | IAM Authz、zot、Application Platform |
| zot の S3 資格情報の更新 | registry-s3-credentials（zot の Pod のサイドカー） | Storage Platform |
| kubelet へのイメージ pull 資格情報の受け渡し | registry-credential-provider（ノード上のバイナリ） | なし |

## RPC 一覧

### Storage（`StorageService`）

| RPC | 認可 | 他サービス呼び出し | 図 |
|---|---|---|---|
| CreateBucket | `CheckPermission`（buckets write） | なし（CRD を書く） | [あり](#bucket-の作成から実体の用意まで) |
| DeleteBucket | `CheckPermission`（buckets delete） | なし（CRD に削除要求を書く） | [あり](#bucket-の削除と復元) |
| RestoreBucket | `CheckPermission`（buckets write） | なし | [あり](#bucket-の削除と復元) |
| GetStorageCredentials | `CheckPermission`（アクセス種別ごとに data read / write / delete） | SeaweedFS STS | [あり](#データ用の資格情報の発行) |
| PutObject、GetObject、ListObjects | `CheckPermission`（objects と data の read / write の両方） | SeaweedFS STS と S3（256KiB まで、監査ログ `storage.objects.write` / `get`） | [あり](#小さいオブジェクトの読み書き) |
| GetBucket、ListBuckets、GetLimits | `CheckPermission`（buckets read） | なし | 表のみ |
| （内部）Bucket の実体の収束 | CRD イベント | SeaweedFS S3、通知の記録 | [あり](#bucket-の作成から実体の用意まで) |
| （内部）Project 削除の後始末 | 信頼済みサービス | なし | [表](#project-削除時の後始末) |

### Storage Platform（`StoragePlatformAdminService`、内部用）

| RPC | 呼び出し元の制限 | 図 |
|---|---|---|
| EnsureSystemBucket | 信頼済みサービスなら誰でも | [あり](#システムバケットの作成と資格情報) |
| GetSystemBucketCredentials | 同上 | [あり](#システムバケットの作成と資格情報) |
| ExpireSystemBucketPrefix | 同上 | 表のみ（接頭辞に有効期限のライフサイクルを設定する） |
| GetBucketReadCredentials | `platform-automation` グループだけ | 表のみ（他 Project のテナント Bucket を読み取り専用で読む。呼び出しはログに残る） |

### Registry

| 入口 | 認可 | 他サービス呼び出し | 図 |
|---|---|---|---|
| `GET /token`（Bearer トークンの発行） | リポジトリごとに `CheckPermission`（repositories read / write） | Hydra、IAM Authz、IAM Platform Admin | [あり](#トークンの発行) |
| DeleteTag、DeleteRepository | `CheckPermission`（repositories delete） | Application Platform（使用中の確認）、zot | [あり](#タグとリポジトリの削除) |
| ListRepositories、ListTags | `CheckPermission`（repositories read） | zot | 表のみ |
| （内部）Project 削除の後始末 | 信頼済みサービス | zot | [表](#project-削除時の後始末) |
| （内部）サービス有効化 | 信頼済みサービス | IAM Platform Admin | [表](#project-削除時の後始末) |

## Bucket の作成から実体の用意まで

`storage-admin` は CRD を書くだけです。SeaweedFS のバケットを作るのは `storage-controller` で、2 つは gRPC で互いを呼ばず、Bucket CRD を介して連携します。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant SA as storage-admin
    participant K as Kubernetes API
    participant SC as storage-controller
    participant S3 as SeaweedFS (S3)

    C->>SA: CreateBucket(project_id, name, environment_ref)<br/>(共通 A・共通 B: buckets write)
    SA->>SA: 名前・環境参照を検証
    SA->>K: Namespace と ResourceQuota (count/buckets、既定 50) を作成 (既にあれば無視)
    SA->>K: Bucket CRD を作成 (finalizer 付き)
    alt 同名が既にある
        SA-->>C: AlreadyExists
    else 数の上限を超えた
        SA-->>C: ResourceExhausted (QUOTA_EXCEEDED)
    end
    SA-)SA: 監査ログ storage.buckets.create (共通 D)
    SA-->>C: Bucket (status 未設定)
    K-)SC: Bucket の作成イベント
    SC->>S3: EnsureBucket(bkt-<uid>)
    SC->>S3: EnableVersioning(bkt-<uid>)
    alt どちらかが失敗
        SC->>K: BucketReady=False (BackendFailure) を記録
        SC-)SC: 通知 bucket.failed (失敗が続く間は最初の 1 回だけ)
        Note over SC: エラーで再キュー
    end
    SC->>K: status.physicalName と BucketReady=True を記録
```

- **作成の応答時点では使えない**: 物理名は `storage-controller` が埋めるので、それまでの `GetStorageCredentials` は `FailedPrecondition`（`ErrBucketNotReady`）になる。
- **数の上限は Kubernetes の ResourceQuota が強制する**: アプリケーション側で数えず、CRD の作成が拒否されたときの文言から使用数を取り出してエラーにする。
- 自分の Namespace 以外にある Bucket CRD は `InvalidProject` として無視する（物理バケットを作らない、削除もしない）。

## Bucket の削除と復元

削除は 2 段階です。`DeleteBucket` は **削除要求の時刻を書くだけ** で、猶予期間（既定 7 日）が過ぎると `storage-controller` が CRD を消し、finalizer が物理バケットを消します。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant SA as storage-admin
    participant K as Kubernetes API
    participant SC as storage-controller
    participant S3 as SeaweedFS (S3)

    C->>SA: DeleteBucket(project_id, name)<br/>(共通 A・共通 B: buckets delete)
    SA->>K: spec.deletionRequestedAt を設定
    SA-)SA: 監査ログ storage.buckets.delete (共通 D)
    SA-)SA: 通知 bucket.delete_requested (共通 D、警告)
    SA-->>C: Bucket
    Note over C,SC: 猶予期間中。資格情報の発行は NotFound になる

    opt 猶予内に復元
        C->>SA: RestoreBucket(project_id, name)
        SA->>K: spec.deletionRequestedAt を消す
        SA-)SA: 監査ログ storage.buckets.restore、通知 bucket.restored
    end

    K-)SC: 次の収束 (RequeueAfter = 残り時間)
    alt 猶予が過ぎている
        SC->>K: Bucket を削除 (deletionTimestamp)
        K-)SC: finalizer の処理
        SC->>S3: DeleteBucket(bkt-<uid>)
        alt 失敗
            SC-->>SC: エラーで再キュー (finalizer は残る)
        end
        SC->>K: finalizer を外す
    end
```

- 削除要求済みの Bucket は、CRD が実際に削除される（`deletionTimestamp` が付く）まで `ListBuckets` に出る。ただし **データ用の資格情報は発行しない**。
- 要求の取り消しは何度呼んでも同じ結果になる（既に要求済みなら `DeleteBucket` は何もしない、未要求なら `RestoreBucket` は何もしない）。

## データ用の資格情報の発行

アプリケーションや CLI が S3 互換 API でデータを読み書きするための、**1 時間の一時資格情報** を発行します。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant SA as storage-admin
    participant IA as iam-authz
    participant K as Kubernetes API
    participant STS as SeaweedFS (STS)

    C->>SA: GetStorageCredentials(project_id, bucket_name, accesses[read/write/delete])<br/>(共通 A)
    SA->>SA: accesses を検証 (空・未知・重複を整理)
    loop アクセス種別ごと
        SA->>IA: CheckPermission(storage.data.read / write / delete)
        alt 1 つでも拒否
            SA-->>C: PermissionDenied
        end
    end
    SA->>K: Bucket を取得 (所有確認、削除要求済みは NotFound、physicalName 無しは FailedPrecondition)
    SA->>SA: セッションポリシーを組み立て (その物理バケットだけ、要求した種別の操作だけ)
    SA->>STS: AssumeRole(RoleArn, Policy, 1 時間)
    alt STS が失敗
        SA-->>C: Unavailable (原因は応答に含めず、サーバー側のログにだけ残す)
    end
    SA-)SA: 監査ログ storage.credentials.issue (共通 D)
    SA-->>C: access_key / secret / session_token / expiration / 物理バケット名 / S3 エンドポイント
```

- **権限は「アクセス種別ごと」に確認する**: `read` と `write` を要求したら、`storage.data.read` と `storage.data.write` の両方が要る。
- 権限の範囲はセッションポリシーで STS 側にも持たせる。発行した資格情報で他の Bucket に触れない。
- 資格情報は発行するたびに新しく作る。Storage 側ではキャッシュしない。

## 小さいオブジェクトの読み書き

S3 クライアントを持たない利用者（MCP だけのエージェント）向けに、256KiB までのオブジェクトは `storage-admin` が中継します（[ADR-0167](../../adr/0167-small-objects-are-read-and-written-through-the-storage-service-for-agents.md)）。

1. `storage.objects.read`/`write` と `storage.data.read`/`write` の両方を `CheckPermission` で確認する
2. Bucket を確認し、そのバケットと操作だけの STS 資格情報（15 分）を作る
3. その資格情報で S3 を呼ぶ（`storage-admin` の管理用の鍵は使わない）
4. 監査ログ `storage.objects.write` / `storage.objects.read` にキーと大きさを残す（中身と一覧は残さない）

## システムバケットの作成と資格情報

Project に属さない、**プラットフォームのサービス自身が使うバケット**（`sys-<サービス名>-<用途>`、ADR-0092）です。
Project の Bucket と違い、CRD を介さず `storage-admin` が SeaweedFS を直接呼びます。呼び出したサービス自身の名前でバケット名が決まるので、他サービスのバケットは作れません。

```mermaid
sequenceDiagram
    autonumber
    participant S as 呼び出し元サービス<br/>(build-controller、registry-admin、<br/>registry-s3-credentials、database-backup-credentials)
    participant SA as storage-admin<br/>(StoragePlatformAdminService)
    participant S3 as SeaweedFS (S3)
    participant STS as SeaweedFS (STS)

    S->>SA: EnsureSystemBucket(purpose, versioning_enabled)<br/>(Hydra Client Credentials、信頼済みサービス)
    SA->>SA: 呼び出し元の service_group (無ければ service_name) から<br/>sys-<service>-<purpose> を決める
    SA->>S3: EnsureBucket、(versioning のとき) EnableVersioning
    SA-->>S: bucket_name

    S->>SA: GetSystemBucketCredentials(purpose, prefix?, accesses)
    SA->>SA: セッションポリシーを組み立て (prefix があればその配下だけ)
    SA->>STS: AssumeRole(Policy, 1 時間)
    SA-->>S: 一時資格情報 (物理バケット名つき)
    S->>S3: 取得した資格情報で直接読み書き
```

- **呼び出し元の絞り込みは名前の導出で行う**: リクエストにサービス名を含めない。`purpose` は小文字と数字だけで、ハイフンは禁止（`sys-<service>-<purpose>` の末尾を一意に切り出すため）。
- `EnsureSystemBucket` と `GetSystemBucketCredentials` は信頼済みサービスなら誰でも呼べる（`caller.AnyService`）。`GetBucketReadCredentials` だけは `platform-automation` グループに限る。
- 資格情報の発行に失敗しても Storage がダウンしているだけなので、呼び出し側は **期限切れまで古い資格情報を使い続けられる**ように作ってある（例: registry の S3 資格情報、下記）。

## トークンの発行

Registry の認証は、zot が Bearer 認証を `registry-admin` の `/token` に委譲する形です（Docker の token authentication）。
**`registry-admin` はイメージの中身には触れず**、スコープごとに IAM へ権限を問い合わせて、署名付き JWT を返します。

```mermaid
sequenceDiagram
    autonumber
    participant D as docker / BuildKit / kubelet
    participant Z as zot
    participant RA as registry-admin (/token)
    participant H as Hydra
    participant IA as iam-authz
    participant IP as iam-admin<br/>(IamPlatformAdminService)

    D->>Z: イメージの pull / push
    Z-->>D: 401 (token endpoint の realm を返す)
    D->>RA: GET /token?service=...&scope=repository:<project_id>/<repo>:pull,push<br/>(Basic 認証)
    alt ユーザー名が "project-agent-token" (kubelet の Pod トークン)
        RA->>IP: ResolveProjectAgent(Pod の ServiceAccount トークン)
        alt 拒否
            RA-->>D: 401
        end
        RA->>IA: CheckPermission(PROJECT_AGENT(Pod の Project), registry.repositories.read)<br/>(pull のスコープだけ)
    else ユーザー名が "minerva-token"
        RA->>RA: パスワードをそのまま Hydra の access token として検証 (JWKS)
        RA->>IA: CheckPermission(呼び出し元の Principal, read / write)
    else それ以外 (client_id / client_secret)
        RA->>H: Client Credentials を交換して access token を得る
        RA->>RA: access token を検証 (JWKS)
        RA->>IA: CheckPermission(呼び出し元の Principal, read / write)
    end
    alt IAM が不達
        RA-->>D: 503 (Retry-After: 5)
    end
    RA->>RA: 許可されたアクションだけの access claim で JWT に署名 (既定 5 分)
    RA-)RA: 監査ログ registry.tokens.issue (共通 D、スコープごと)
    RA-->>D: token / expires_in
    D->>Z: Bearer トークンつきで再実行
    Z->>Z: 署名と access claim を検証 (IAM は呼ばない)
```

押さえておく点:

- **拒否もトークンは返す**: 許可されなかったアクションは access claim から外れるだけで、`/token` 自体は成功する。拒否は zot 側で 403 になる。監査ログには `denied` が残る。
- **拒否の監査は重複を間引く**: 同じ `(主体, Project, リポジトリ, アクション)` は 60 秒間に 1 件だけ（最大 1 万件、`registry_audit_denied_suppressed` に間引いた数を出す）。リポジトリ名が呼び出し元の自由入力なので、不正な繰り返しで監査ログが溢れないようにするため。
- **認可の場所**: Project 内の判断は IAM（`registry.repositories.*`）。リポジトリ名の先頭が Project ID で、それ以外の形は不正なスコープとして捨てる（テナント境界をスコープの文字列で表現している）。
- **kubelet は pull しかできない**: Pod の ServiceAccount トークンは `PROJECT_AGENT` として pull の権限だけ確認し、push のスコープは常に空になる。pull 権限は `OnProjectServiceEnabled` のときに `registry.repositories.puller` を Project の agent に付けて用意する。
- 他 Project のイメージを pull させたいときは、その Project 側で `puller` を付与してもらう（[build.md](./build.md#triggerbuild) の共有イメージ確認と同じ仕組み）。
- 認証バックエンド（Hydra・IAM）が不達のときは 503 を返す。クライアントの資格情報が間違っているとき（401）と区別している。

### kubelet への受け渡し

`registry-credential-provider` は kubelet がノード上で実行するバイナリで、**ネットワークを使いません**。kubelet が渡す Pod の ServiceAccount トークンを、ユーザー名 `project-agent-token` のパスワードとして返すだけです（Kubernetes 1.34 以降の `tokenAttributes` が必要）。結果は 5 分キャッシュされます。トークンの検証は上の図の最初の分岐で `registry-admin` が行います。

## タグとリポジトリの削除

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント<br/>(ユーザー / build-controller)
    participant RA as registry-admin<br/>(RegistryService)
    participant IA as iam-authz
    participant AP as application-admin<br/>(ApplicationPlatformService)
    participant Z as zot

    C->>RA: DeleteTag(project_id, repository, tag)<br/>(共通 A)
    RA->>IA: CheckPermission(registry.repositories.delete)
    alt 拒否
        RA-)RA: 監査ログ registry.tags.delete (denied)
        RA-->>C: PermissionDenied
    end
    RA->>Z: タグのダイジェストを取得
    RA->>AP: FindWorkloadsUsingImage(project_id, repository, digest)
    alt 実行中の Release / Job / Function が使っている
        RA-)RA: 監査ログ (denied、reason=image_in_use)
        RA-->>C: FailedPrecondition (使っているワークロードの例を含める)
    else 確認できなかった
        RA-->>C: Unavailable (安全側に倒して削除しない)
    end
    RA->>Z: タグを削除
    RA-)RA: 監査ログ registry.tags.delete (共通 D)
    RA-->>C: 完了
```

- `DeleteRepository` も同じ流れで、確認の対象がリポジトリ全体（ダイジェストなし）になる。
- **使用中の確認は「確認できない = 削除しない」**: Application Platform が不達のときは `Unavailable`。
- Application Platform の接続を設定していないと、使用中の確認自体を飛ばす（開発環境用。起動時にログに出す）。
- 拒否も監査ログに残す。ただし Project ID が UUID の形をしていないときは、他 Project の監査ログを汚さないために記録しない。
- build-controller は `registry.repositories.tagCleaner` ロール（delete だけ）で呼ぶ。後始末の全体は [build.md](./build.md#build-の後始末) を参照。

## zot の S3 資格情報の更新

zot の S3 ドライバーは静的キーしか扱えず、期限切れで更新できません。そこで zot の Pod に **サイドカー `registry-s3-credentials`** を置き、zot はループバックのエンドポイントから資格情報を取り直します（ADR-0093）。

```mermaid
sequenceDiagram
    autonumber
    participant Z as zot
    participant RC as registry-s3-credentials<br/>(サイドカー)
    participant SA as storage-admin<br/>(StoragePlatformAdminService)
    participant S3 as SeaweedFS (S3)

    Z->>RC: GET /credentials<br/>(AWS_CONTAINER_CREDENTIALS_FULL_URI)
    alt 保持している資格情報の残りが 10 分以内
        RC->>SA: GetSystemBucketCredentials(purpose=blobs, read/write/delete)<br/>(Hydra Client Credentials)
        alt 失敗
            Note over RC: まだ期限内なら保持している資格情報を返す
        end
    end
    RC-->>Z: AccessKeyId / SecretAccessKey / Token / Expiration
    Z->>S3: 取得した資格情報でブロブを読み書き
```

- 期限切れで取得にも失敗したときだけ 503 を返す。Storage の一時的な停止ではイメージの pull / push は止まらない。
- `registry-s3-credentials probe` は起動プローブで、サイドカーが資格情報を配れる状態になったら 0 で終わる。
- バケット `sys-registry-blobs` は、`registry-admin` が起動時に `EnsureSystemBucket(blobs)` で作る。Storage が落ちていても起動は止めず、成功するまで 10 秒おきに再試行する。
- 資格情報を取りに行くのは `registry-s3-credentials` だが、バケット名は `registry-admin` と同じ `sys-registry-blobs` になる（`registry-admin` の信頼済みサービスとして呼ぶため）。

## Project 削除時の後始末

Project の削除は、Project Service が各サービスの `ServiceOperatorService.OnProjectDeleted` を呼んで進めます（全体は [project.md](./project.md) を参照）。Storage と Registry の側は、どちらも **何度呼んでも同じ結果になる** 形です。

| サービス | 後始末 | 戻り値の意味 |
|---|---|---|
| Storage | Project の Bucket を全部削除し（猶予なし）、残りが無ければ Namespace を削除する。物理バケットは finalizer が消す | 残っている CRD または Namespace があれば `IN_PROGRESS`、無ければ `DONE`、失敗は `FAILED` |
| Registry | zot のリポジトリを全部削除し、タグが残っているリポジトリの数を数える | 残りがあれば `IN_PROGRESS`、無ければ `DONE`、失敗は `FAILED` |

- Project の削除猶予（Bucket の 7 日）は **通常の `DeleteBucket` にだけ** 効く。Project ごと消すときは猶予を待たない。
- `OnProjectServiceEnabled` は Storage では何もしない。Registry は agent の pull 権限（`puller` ロール）を IAM に付けてもらう。IAM が未設定のときは有効化を明示的に失敗させる。
- どちらの `ServiceOperatorService` も **信頼済みサービスだけ** が呼べる（Project Service）。Traefik の公開側の入口には載せない。

## 使用量の計測

| サービス | 計測 | 公開 |
|---|---|---|
| storage-controller | 15 分ごとに全 Bucket を SeaweedFS で数え、Project ごとに集計（Bucket 数・オブジェクト数・バイト数） | `UsageSourceService`（Metering が読む）と OTel のゲージ |
| registry-admin | 15 分ごとに zot の全リポジトリのサイズを集計 | 同上 |

計測に失敗しても **直前の値を保持する**（空で上書きしない）。計測元が消えた Bucket は数えない。Metering が読み取る側の流れは [metering.md](./metering.md) にある。

## 内部サービス間の呼び出し経路

| 呼び出し | 方式 | 認証 |
|---|---|---|
| storage-admin → IAM Authz | Node Agent の UDS、不達なら直接 gRPC | pkg/authz（ADR-0012） |
| storage-admin / storage-controller → SeaweedFS | S3 API、STS API | 固定の管理用キー |
| build-controller・registry-admin・registry-s3-credentials・database-backup-credentials → Storage Platform | 直接 gRPC（固定アドレス）、公開側の入口には載せない | Hydra Client Credentials（audience `minerva-gateway`） |
| registry-admin → IAM Authz | Node Agent の UDS、不達なら直接 gRPC | pkg/authz |
| registry-admin → IAM Platform Admin | 直接 gRPC（固定アドレス） | Hydra Client Credentials |
| registry-admin → Application Platform | 直接 gRPC（固定アドレス） | Hydra Client Credentials |
| registry-admin → Hydra | HTTP（`/oauth2/token`） | Client Credentials（呼び出し元の資格情報をそのまま使う） |
| registry-admin → zot | HTTP | registry-admin が署名した Bearer トークン（スコープは呼び出しごと） |
| zot → registry-admin | HTTP（`/token`） | Basic（Docker token authentication） |

## 根拠

- Storage の RPC 層: `services/storage/connect_server.go`（各 RPC の認可・監査・エラー写像）、`services/storage/storage_service.go`（Bucket の作成・削除要求・復元・数の上限）、`services/storage/credentials.go`・`session_policy.go`（資格情報の発行とポリシー）
- Storage の収束: `services/storage/bucket_reconciler.go`、`services/storage/project_deletion.go`
- システムバケット: `services/storage/platform_server.go`・`system_bucket_service.go`・`system_bucket.go`・`platform_binding.go`、`services/storage/seaweedfs/sts_issuer.go`
- Storage の計測・通知・監査: `services/storage/usage.go`・`notification.go`・`audit.go`、`services/storage/service_operator_server.go`
- Registry のトークン: `services/registry/token_handler.go`・`token_issuer.go`・`authenticator.go`・`hydra_exchanger.go`・`authorizer.go`・`scope.go`・`project_agent.go`・`denied_dedupe.go`
- Registry の管理 API: `services/registry/repository_server.go`・`image_usage.go`・`zot_client.go`・`project_deletion.go`・`service_operator_server.go`・`usage.go`・`permissions.go`
- zot の S3 資格情報: `services/registry/s3_credentials.go`・`system_bucket.go`、`cmd/registry-s3-credentials/main.go`
- kubelet の受け渡し: `cmd/registry-credential-provider/provider.go`
- 配線: `cmd/storage-admin/main.go`、`cmd/storage-controller/main.go`、`cmd/registry-admin/main.go`
