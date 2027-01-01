# Build

最終確認: 2026-11-21（main の `216d905a` 時点のコード）

`build-admin`（`services/build` の RPC 層）と `build-controller`（同パッケージの `BuildReconciler`）の連携を図にします。
共通の認証・認可・記録は [00-common-flows.md](./00-common-flows.md) を参照します。

## 先に押さえる構造

Build も DB を持たない。Environment の Namespace 内の Build CRD が正本です（ADR-0082）。
**RPC を受ける `build-admin` は CRD を書くだけ**で、Pod の作成・push 資格情報の発行・状態の反映・後始末はすべて `build-controller` が行います。2 つは gRPC で互いを呼ばず、CRD を介して連携します。

| 役割 | 担当 | 呼ぶ相手 |
|---|---|---|
| Build CRD の作成・取消要求・参照、ログ取得 | build-admin | Project Service（ログ配信先クラスタの解決）、Storage Platform（アーカイブ済みログの読み出し）、IAM Authz（共有イメージの読み取り確認） |
| Build Pod の起動と状態反映、push 資格情報の発行、ログのアーカイブ、タグ削除、TTL 削除 | build-controller | Registry（push トークン、タグ削除）、Storage Platform（ログ保管）、Application Platform（GitHub App トークン）、通知の記録 |

Environment の所属確認は Project Service ではなく、Environment CRD の `spec.projectID` を読んで行います。

Environment を持つ RPC は、最初の kube 呼び出しの前に project-admin へクラスタを問い合わせます（[共通 E](./00-common-flows.md#共通-e-ワークロードクラスタの振り分け)）。以降の表の「他サービス呼び出し」は、この問い合わせを除いた呼び出しを指します。

## RPC 一覧

| RPC | 認可 | 他サービス呼び出し | 図 |
|---|---|---|---|
| TriggerBuild | `CheckPermission`（builds write） | 共有イメージのとき IAM Authz | [あり](#triggerbuild) |
| CancelBuild | `CheckPermission`（builds write） | なし（CRD にアノテーションを書く） | [あり](#cancelbuild) |
| GetBuildLogs | `CheckPermission`（builds read） | Storage（アーカイブの読み出し） | 表のみ（[ログ](#ログの取得とアーカイブ)） |
| FollowBuildLogs（server stream） | `CheckPermission`（builds read） | ワークロードクラスタの Pod ログ | 表のみ（[ログ](#ログの取得とアーカイブ)） |
| GetBuild、ListBuilds | `CheckPermission`（builds read） | なし | 表のみ |
| （内部）Build の実行 | CRD イベント | Registry、Application Platform、通知 | [あり](#build-の実行) |
| （内部）ログのアーカイブ | CRD イベント | Storage | [あり](#ログの取得とアーカイブ) |
| （内部）Build の後始末 | CRD の削除イベント | Registry、Storage | [あり](#build-の後始末) |

- Inline ソース（`source.type=inline`）は `TriggerBuild` では拒否する。受け付けるのは `DeployFunction` だけ（ADR-0114）。
- Webhook 起点の Build は `application-webhook` が `Service.TriggerBuild` を直接呼ぶ（RPC を通らない）。その後の自動 Release は [application-release.md](./application-release.md#webhook-起点の自動-release) を参照。

## TriggerBuild

入力検証と所属確認、キュー上限の確認を済ませて Build CRD を 1 つ書くだけです。Pod はここでは作りません。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant BA as build-admin
    participant IA as iam-authz
    participant K as Kubernetes API<br/>(ワークロードクラスタ)
    participant BC as build-controller

    C->>BA: TriggerBuild(project_id, environment_id, source, builder, ...)<br/>(共通 A・共通 B: builds write)
    BA->>BA: source を変換。inline は拒否
    opt existing_image が他 Project のイメージ (プラットフォームレジストリ上)
        BA->>IA: CheckPermission(project_id=所有側, principal=PROJECT_AGENT(呼び出し側 Project),<br/>registry.repositories.read)
        alt 共有されていない
            BA-->>C: FailedPrecondition (puller を付与してもらう)
        end
    end
    BA->>K: GitCredential から URL を補完 (credential_ref が GitHub App で URL が空のとき)
    BA->>BA: 検証 (URL・ref・パス・タイムアウト、レジストリの許可リスト、<br/>自 Project のイメージスコープ)
    BA->>K: Environment CRD を取得し Project の所有を確認
    alt Namespace が未準備
        BA-->>C: Unavailable (NamespaceNotReady、再試行可)
    end
    BA->>K: GitCredential の存在確認 (credential_ref があるとき)
    BA->>K: 未完了の Build 数を数える
    alt 上限 (既定 20) 以上
        BA-->>C: ResourceExhausted (ErrBuildQueueFull)
    end
    opt application_id あり
        BA->>K: Application を取得し、Build の owner に設定
    end
    BA->>K: Build CRD を作成 (label: project / environment / build-active)
    BA-)BA: 監査ログ build.builds.create (共通 D)
    BA-->>C: Build (phase 未設定)
    K-)BC: Build の作成イベント
    Note over BC: 以降は「Build の実行」
```

押さえておく点:

- **自 Project 以外の環境を教えない**: 認可は常にリクエストの `project_id` で行い、その後で Environment の所属を確認する。別 Project の環境は「無い」と同じ応答にする（`GetBuild` も同様に `ErrBuildNotFound`）。
- **共有イメージの確認は早期失敗のためだけ**: Release が動くときの `ImagePullBackOff` を避ける目的で、最終判断は pull 時にレジストリが行う。IAM の確認が失敗したら `Unavailable`。
- **キュー上限は目安**: 数えてから作るまでが不可分ではないため、同時に呼ぶと上限を少し超えうる。
- 作成直後の Build は `status.phase` が空。`build-controller` が最初に拾って `Pending` にする。

## CancelBuild

`build-admin` は取消の「要求」だけを書き、実際の停止は `build-controller` が行います。Build の spec は不変なので、要求はアノテーションで表します。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant BA as build-admin
    participant K as Kubernetes API
    participant BC as build-controller

    C->>BA: CancelBuild(project_id, environment_id, build_id)<br/>(共通 A・共通 B: builds write)
    BA->>K: Build を取得 (所有確認込み)
    alt 既に Cancelled / 取消要求済み
        BA-->>C: Build (変更なしで成功)
    else Succeeded / Failed
        BA-->>C: FailedPrecondition (ErrBuildFinished)
    end
    BA->>K: merge patch: annotation cancel-requested=true
    BA-)BA: 監査ログ build.builds.cancel (共通 D)
    BA-->>C: Build
    K-)BC: Build の更新イベント
    BC->>K: Build Pod を削除 (無くても成功。キュー待ちでもよい)
    BC->>K: status を Cancelled に更新
    Note over BC: 取消は利用者自身の操作なので通知は送らない
```

- 応答の時点では **まだ Cancelled ではない**。`phase` が変わるのは `build-controller` が処理した後なので、クライアントは `GetBuild` で確認する。
- 取消が既に終端（成功・失敗）の Build には効かない。

## Build の実行

`build-controller` が Build CRD を Pod に変換し、結果を `status` に戻します。1 つの Build Pod が **clone → build → push** の順に動き、tenant のコードを実行するのは build 段だけです。

```mermaid
sequenceDiagram
    autonumber
    participant K as Kubernetes API<br/>(ワークロードクラスタ)
    participant BC as build-controller
    participant AP as application-admin<br/>(ApplicationPlatformService)
    participant RA as registry-admin<br/>(Docker token endpoint)
    participant NW as notification-worker
    participant P as Build Pod<br/>(gVisor)

    K-)BC: Build の作成・更新イベント
    BC->>K: active ラベルを同期、cleanup finalizer を付与
    alt source = existing_image
        BC->>BC: ダイジェストを解決 (許可リスト・自 Project スコープを再確認)
        BC->>K: status を Succeeded / Failed に更新
        BC-)NW: build.succeeded / build.failed (共通 D)
    else source = git / inline
        opt credential_ref あり
            BC->>K: GitCredential と Secret を読む (ホストが URL と一致するか確認)
        end
        BC->>BC: 同時実行枠を確認 (環境ごと既定 2、全体既定 10。古い順)
        alt 枠が無い、または Namespace の ResourceQuota 超過
            BC->>K: status を Pending にして 1 分後に再確認
        end
        opt GitHub App の credential
            BC->>AP: MintGitHubInstallationToken(project_id, environment_id, git_credential_id)
            AP-->>BC: 1 時間有効のトークン
            Note over BC: 枠を取ってから発行する (待っている間に失効させない)
        end
        BC->>K: 前回の push Secret を削除、git 資格情報の Secret を複製
        BC->>K: Build Pod を作成 (owner = Build)
        K->>P: clone → (run image 取り込み) → build を順に実行
        Note over P: build 段にはレジストリ資格情報を渡さない
        K-)BC: Pod の状態変化
        BC->>K: status を Running に更新
        opt 全 init コンテナが exit 0 (clone と build が終わった)
            BC->>RA: GET token (Basic: build-controller,<br/>scope=repository:<project>/<repo>:pull,push)
            RA-->>BC: JWT
            BC->>BC: push の許可が入っているか確認 (署名は検証しない)
            alt push が許可されていない
                BC->>K: Pod を削除し Failed (PushNotGranted)
            end
            BC->>K: <build>-push Secret を作成 (docker config.json)
            K->>P: push コンテナが Secret を見つけて<br/>build-<name> タグで push
        end
        P-->>K: 終了。push コンテナの終了メッセージに <repo>@sha256:...
        K-)BC: Pod が Succeeded / Failed
        BC->>BC: メッセージがこの Build の repo のダイジェストか検証
        BC->>K: status を Succeeded (imageRef) / Failed (reason) に更新
        BC-)NW: build.succeeded / build.failed (共通 D)
    end
```

押さえておく点:

- **push 資格情報は build 段が終わるまで存在しない**: tenant のコードが動いている間は、レジストリのトークンはクラスタのどこにも無い。Pod は push コンテナにだけ、この Secret を optional で mount して待たせる。Pod が作り直された場合は、期限切れのトークンを使わないよう古い Secret を先に消す。
- **レジストリを呼ぶ経路は 2 つある**: push トークンは registry-admin の Docker token endpoint に Basic 認証（`build-controller` の資格情報）で取り、タグ削除は registry-admin の gRPC に Hydra の Client Credentials トークンで呼ぶ（後述）。
- **`pull` も同時に要求する**: zot が push の最初の HEAD を読み取りとして扱うため。
- **`PushNotGranted` は再試行しない**: `registry.repositories.publisher` のバインドが無いと、レジストリは push を含まないトークンを返す。待っても直らないので Pod を止めて失敗にする。
- **成功の判定は終了メッセージ**: `<registry>/<project>/<repo>@sha256:<64 桁>` に完全一致したものだけを `imageRef` にする。合わなければ `PushDigestMissing`。
- **完了したら一度だけ通知する**: status を書いた後でしか送らないので、衝突で再試行しても二重にならない。取消は送らない。通知の記録は共通 D と同じ（`pkg/platformevents`、失敗しても Build の結果は変わらない）。
- **同時実行枠は API を直接読んで判定する**: キャッシュが古いと 2 つの reconcile が最後の 1 枠を取り合うため。待機中の Build は古い順に並べ、環境ごとの上限に達した環境は飛ばして他の環境を止めない。Pod が終了・削除されると、待機中の Build がまとめて起こされる。

### 失敗の理由

| reason | きっかけ |
|---|---|
| `SourceUnsupported` / `PodInvalid` | Pod に変換できない Build（他の経路で書かれたものなど） |
| `BuildStepFailed` / `Timeout` | いずれかの段が非 0 で終了、または deadline 超過 |
| `PushNotGranted` | レジストリが push を許可しなかった |
| `PushDigestMissing` | push 段がこの Build の repo のダイジェストを返さなかった |
| `ImageNotFound` / `ImageRegistryNotAllowed` / `SharedImageNotPinned` / `InvalidImage` | existing_image の解決に失敗（再試行しても直らないもの） |
| GitHub App 系（`GitHubInstallationUnavailable` ほか） | installation の停止・撤去、リポジトリの除外など |

一時的な失敗（API の一時エラー、GitHub トークン発行の一時失敗など）は reason を付けず、エラーとして再キューする。

## ログの取得とアーカイブ

Build Pod は TTL で Build と一緒に消えるため、終端になった Build のログを Storage のシステムバケットへ複写します。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant BA as build-admin
    participant K as Kubernetes API
    participant BC as build-controller
    participant SP as storage-admin<br/>(StoragePlatformAdminService)
    participant S3 as システムバケット (S3)

    Note over BC,S3: アーカイブ (build-controller、Build が終端になったとき)
    K-)BC: Build が Succeeded / Failed / Cancelled
    BC->>K: Pod の全コンテナのログを読む
    BC->>SP: EnsureSystemBucket (初回のみ)・GetSystemBucketCredentials (書き込み用、呼び出しごと)
    BC->>S3: <namespace>/<build>-<uid>.log を PUT
    alt 失敗
        BC->>K: LogsArchived=False を記録 (結果は変えない)。30 秒後に再試行
    end
    BC->>K: status.logsRef と LogsArchived=True を記録

    Note over C,S3: 取得 (build-admin)
    C->>BA: GetBuildLogs(project_id, environment_id, build_id)<br/>(共通 A・共通 B: builds read)
    BA->>K: Build を取得 (所有確認込み)
    alt logsRef が空
        BA-->>C: FailedPrecondition (まだアーカイブされていない)
    end
    BA->>SP: GetSystemBucketCredentials (読み取り用)
    BA->>S3: GET (8 秒で打ち切り)
    BA-->>C: ログ本文
```

- `FollowBuildLogs`（server stream）は、実行中は Pod のログを **ワークロードクラスタから直接** 追い、Pod が無く `logsRef` があればアーカイブを 1 回で返す。Pod がまだ無いキュー待ちの Build は最大 2 分待つ。接続数は Project ごとに制限する（ADR-0138）。
- ログの置き場所を決める鍵は Build 名と UID から作る。同名で作り直された Build が前のログを上書き・削除しないため。
- アーカイブの失敗は Build の結果を変えない。Pod は TTL 待ちの間は残るので、再試行は時間以外のコストが無い。
- ストレージが届かないときの `GetBuildLogs` は `Unavailable`。原因（バケットのエンドポイント）は応答に含めず、サーバー側のログにだけ残す。

## Build の後始末

Build CRD が削除されると、finalizer が push したタグとアーカイブしたログを消します。

```mermaid
sequenceDiagram
    autonumber
    participant K as Kubernetes API
    participant BC as build-controller
    participant RA as registry-admin<br/>(RegistryService)
    participant S3 as システムバケット (S3)

    Note over BC: 削除のきっかけは 2 つ。完了から TTL 経過 (どの Release / Job /<br/>FunctionVersion からも参照されていないとき)、または Environment の削除
    K-)BC: Build に deletionTimestamp
    BC->>RA: DeleteTag(project_id, repository, "build-<name>")<br/>(Hydra Client Credentials。tagCleaner ロール)
    BC->>S3: ログを DELETE (無ければ成功)
    alt どちらかが失敗
        BC-->>BC: エラーで再キュー (両方試してから、まとめて返す)
        Note over BC: 削除から 5 分過ぎたら finalizer を外して<br/>リークを数える (paas_build_cleanup_leaked_total)
    end
    BC->>K: finalizer を外す
```

- **孤児タグより Namespace の停止を避ける**: 後始末が終わらないと Environment の Namespace が Terminating のまま残るため、5 分で諦めてメトリクスに残す（ADR-0083）。
- 削除するのは `build-<name>` タグだけ。existing_image の Build は自分のタグを持たないので、finalizer も付けない。
- 参照のチェックは API を直接読む。古いキャッシュのせいで、Release が使っている Build を消さないため。参照されている間は 1 時間ごとに見直す。
- **TTL 削除は、タグを消せる構成のときだけ有効**。`BUILD_CONTROLLER_UNREFERENCED_TTL` を指定しなければ、registry-admin のアドレス（`BUILD_CONTROLLER_REGISTRY_ADMIN_ADDR`）が設定されているときに限り既定の 7 日（ADR-0083）で動く。未設定なら削除しない。タグを消せないまま Build を消すと、タグが漏れるため（`cmd/build-controller/config.go`）。

## 内部サービス間の呼び出し経路

| 呼び出し | 方式 | 認証 |
|---|---|---|
| build-admin → Project Service | 直接 gRPC（固定アドレス） | Hydra Client Credentials（audience `minerva-gateway`） |
| build-admin → IAM Authz | Node Agent の UDS、不達なら直接 gRPC | pkg/authz（ADR-0012） |
| build-admin → Storage Platform | 直接 gRPC（固定アドレス） | Hydra Client Credentials |
| build-controller → registry-admin（push トークン） | HTTP（Docker token endpoint） | Basic（build-controller 専用クライアント） |
| build-controller → registry-admin（DeleteTag） | 直接 gRPC | Hydra Client Credentials |
| build-controller → Storage Platform | 直接 gRPC | Hydra Client Credentials |
| build-controller → Application Platform | 直接 gRPC | Hydra Client Credentials |

## 根拠

- RPC 層: `services/build/connect_server.go`（各 RPC の認可・監査・エラー写像）、`services/build/build_service.go`（`TriggerBuild`・`CancelBuild`・`GetBuildLogs`・`ListBuilds`）、`services/build/shared_image.go`（共有イメージの確認）、`services/build/build_follow_logs.go`
- 実行: `services/build/build_reconciler.go`（`reconcile`・`startPod`・`syncFromPod`・`finish`・`finishExistingImage`）、`services/build/build_concurrency.go`（`admitted`・`WaitingBuildsOnPodRelease`）、`services/build/build_pod.go`・`build_containers.go`・`build_git.go`（Pod の構成）
- push 資格情報: `services/build/push_credentials.go`、`services/build/registry_token_client.go`
- Git 資格情報: `services/build/git_credentials.go`、`services/build/github_token_client.go`
- 通知: `services/build/build_notify.go`
- ログ: `services/build/build_logs.go`
- 後始末: `services/build/build_finalizer.go`、`services/build/build_ttl.go`
- 配線: `cmd/build-admin/main.go`、`cmd/build-controller/main.go`・`config.go`・`tag_deleter.go`・`log_archive.go`
