# Application / Release / Orchestrator

最終確認: 2026-11-21（main の `216d905a` 時点のコード）

`application-admin`（`services/application`）、`release-admin`（`services/release`）、`orchestrator`（`services/orchestrator`）の連携を図にします。
共通の認証・認可・記録は [00-common-flows.md](./00-common-flows.md) を参照します。

## 先に押さえる構造

この 3 サービスは **互いを gRPC で呼ばない**。DB も持たず、Environment の Namespace 内にある CRD（Application / Release / Build）が正本です（ADR-0082）。
連携はすべて「CRD を書く → Orchestrator が watch して収束させる」で成り立ちます。

| 役割 | 担当 | 他サービスへの gRPC |
|---|---|---|
| Application の作成・更新・停止・削除 | application-admin | Project Service（環境の存在確認、クォータ予約） |
| Release の作成、Promote / Rollback | release-admin | Project Service（クラスタの解決だけ）。ほかは Kubernetes API のみ |
| Release の自動作成（webhook 起点の Build 成功後） | build-controller 内の `AutoReleaseReconciler` | なし |
| Deployment / Service / IngressRoute / Canary の生成と進捗反映 | orchestrator | 通知の記録のみ |

application-admin と release-admin は、どちらもリクエストごとに project-admin へ「この Environment はどのクラスタにあるか」を聞き（結果はプロセス内でキャッシュ）、その向き先の Kubernetes API を使います。手順は [共通 E](./00-common-flows.md#共通-e-ワークロードクラスタの振り分け)のとおりです。以降の表の「他サービス呼び出し」は、この問い合わせを除いた呼び出しを指します。

## RPC 一覧

| RPC | サービス | 認可 | 他サービス呼び出し | 図 |
|---|---|---|---|---|
| CreateApplication | application-admin | `CheckPermission`（applications write） | Project Service | [あり](#createapplication) |
| DeleteApplication | application-admin | `CheckPermission`（applications delete） | Project Service（クォータ返却） | 表のみ |
| UpdateApplication、RotateWebhookSecret、SetAutoActivate | application-admin | `CheckPermission`（applications write） | なし（Update は CRD 書き込みのみ） | 表のみ |
| SuspendApplication / ResumeApplication | application-admin | `CheckPermission`（applications write） | なし（`spec.suspended` を書く。停止は Orchestrator） | 表のみ |
| Get / List 系 | 両方 | `CheckPermission`（read） | List は環境の存在確認に Project Service | 表のみ |
| CreateRelease | release-admin | `CheckPermission`（releases write） | なし | [あり](#createrelease) |
| PromoteRelease / RollbackRelease | release-admin | `CheckPermission`（releases write） | なし | [あり](#promoterelease--rollbackrelease) |
| CreateJob | application-admin | `CheckPermission`（jobs write） | Project Service（環境の存在確認） | 表のみ（[CreateGitCredential](#creategitcredential) と同じ書き込み順） |
| UpdateJob / DeleteJob | application-admin | `CheckPermission`（jobs write / delete） | なし | 表のみ |
| RunJob | application-admin | `CheckPermission`（jobs write） | なし | [あり](#job-の手動実行-runjob) |
| ListJobRuns | application-admin | `CheckPermission`（jobs read） | なし | 表のみ（batch/v1 Job を一覧するだけ） |
| CreateVolume | application-admin | `CheckPermission`（volumes write。`task_id` 付きなら volumes delete も） | Project Platform（件数クォータの予約）、`task_id` 付きなら project-admin の `CheckTaskOpen` | [あり](./task.md#task-が-volume-を持つ)（Task が持つ場合）。それ以外は下の補足 |
| UpdateVolume | application-admin | `CheckPermission`（volumes write） | なし（CRD を書く。`etag` が一致しないと拒否） | 表のみ |
| DeleteVolume | application-admin | `CheckPermission`（volumes delete） | Project Platform（クォータ返却） | 表のみ（下の補足） |
| GetVolume / ListVolumes | application-admin | `CheckPermission`（volumes read） | List は環境の存在確認に Project Service | 表のみ |
| Application / Job に Volume をマウントする（CreateApplication、UpdateApplication、CreateJob、UpdateJob の `volumes`） | application-admin | 上の write に加えて `CheckPermission`（volumes mount） | なし | 表のみ |
| CreateGitCredential | application-admin | `CheckPermission`（git credentials write） | Project Service、github-app 型は GitHub | [あり](#creategitcredential) |
| DeleteGitCredential | application-admin | `CheckPermission`（git credentials write） | なし | 表のみ（使用中なら拒否。Secret は GC で消える） |
| GetGitHubInstallUrl / CompleteGitHubInstallation | application-admin | `CheckPermission`（git credentials write） | GitHub | [あり](#github-app-の-installation-の紐付け) |
| ListGitHubRepositories | application-admin | `CheckPermission`（git credentials read） | GitHub | 表のみ |
| DeleteGitHubInstallation | application-admin | `CheckPermission`（git credentials write） | なし | 表のみ（使用中の credential があれば拒否） |
| MintGitHubInstallationToken | application-admin（Platform） | 信頼済みサービス + クラスタ照合 | GitHub | [あり](#github-app-のトークン発行と-push-起点の-build) |
| （内部）Release の自動作成 | build-controller | CRD イベント | なし | [あり](#webhook-起点の自動-release) |
| （内部）rollout の収束 | orchestrator | CRD イベント | 通知の記録 | [あり](#orchestrator-の-rollout-収束) |

Get / List 系は省略している。

### Volume の補足

`VolumeService` も application-admin に同居し、DB を持たず Volume CRD が正本です。PVC は Orchestrator の `VolumeReconciler` が作り、Volume が owner なので Volume と一緒に消えます。application-admin と Orchestrator は gRPC で互いを呼びません。

- CreateVolume は、入力と Environment の確認のあと、名前の重複、Environment 全体の容量（50GB）、Project の件数（20）を確かめ、名前を予約し、クォータを予約してから CRD を書きます。書き込みに失敗したらクォータと名前の予約を戻します（`createVolume`）。サイズは 1 つ 10GB まで。
- `READ_WRITE_MANY` は、プラットフォームが RWX の StorageClass を有効にしているときだけ作れます（`resolveAccessMode`）。そうでなければ拒否します。
- 削除保護は既定でオンです。DeleteVolume は、削除保護がオンのとき、またはどれかの Application か Job がマウントしているときに拒否します（`DeleteVolume`）。
- `task_id` 付きで作った Volume は、Task が閉じるときに自動で消えます。そのため作成には volumes delete も要ります（`CreateVolume`）。流れは [task.md](./task.md) を参照します。
- Workspace へのマウントは、workspace-admin 側の `CreateWorkspace` です（[workspace.md](./workspace.md)）。

## CreateApplication

Environment の CRD を（なければ）作り、名前とホスト名とクォータを確保してから Application CRD を書きます。
複数の確保を順に行うため、後段で失敗したら前段を戻します。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant AA as application-admin
    participant PS as project-admin<br/>(ProjectService / ProjectPlatformAdminService)
    participant K as Kubernetes API<br/>(ワークロードクラスタ)
    participant OR as orchestrator

    C->>AA: CreateApplication(project_id, environment_id, name, ...)<br/>(共通 A・共通 B: applications write)
    AA->>AA: 入力検証 (名前・種別・scaling・request_id 長)
    AA->>PS: GetEnvironment(project_id, environment_id)<br/>環境がその Project に存在するか
    PS-->>AA: 環境情報 (cluster_id を含む)
    AA->>K: Environment CRD を取得。なければ作成
    alt Namespace がまだ用意されていない
        Note over OR,K: Orchestrator の EnvironmentReconciler が<br/>env-<id> Namespace を作り NamespaceReady を立てる
        AA-->>C: Unavailable (NamespaceNotReady、再試行可)
    end
    opt request_id あり
        AA->>K: 同じ request_id で作成済みの Application を検索
        K-->>AA: あればそれを返して終了 (再試行の冪等化)
    end
    AA->>K: 名前の予約 (namereserve)<br/>Application と Function で名前空間を共有
    alt 名前が使用済み
        AA-->>C: AlreadyExists
    end
    AA->>K: 全体で空いている既定ホスト名のラベルを探す (web のみ)<br/>見つけたラベルは Application CRD の作成時に一緒に書く
    AA->>PS: ReserveQuota(project_id, "application", +1)
    alt 上限超過 / Project が ACTIVE でない
        AA->>K: 名前の予約を解放 (補償)
        AA-->>C: ResourceExhausted / FailedPrecondition
    end
    AA->>K: Application CRD を作成
    alt 作成に失敗
        AA->>PS: ReserveQuota(project_id, "application", -1) (補償、失敗は警告のみ)
        AA->>K: 名前の予約を解放
        AA-->>C: エラー
    end
    AA->>K: 予約を Application に紐付け (owner)
    alt 紐付けに失敗
        AA->>K: Application を削除
        AA->>PS: ReserveQuota(project_id, "application", -1) (補償、失敗は警告のみ)
        AA->>K: 名前の予約を解放
        AA-->>C: エラー
    end
    AA-)AA: 監査ログ application.create (共通 D)
    AA-->>C: Application
    K-)OR: Application の作成イベント
    OR->>K: ServiceAccount を作成。activeReleaseRef が空なので<br/>NoActiveRelease で待機
```

押さえておく点:

- **Project Service への依存は 2 つ**: 環境の存在確認（`GetEnvironment`）と、クォータ予約（`ReserveQuota`）。クォータが未配線の構成では予約を行わない（`WithQuota` を渡したときだけ）。
- **クォータ返却の失敗は握りつぶす**: Application が既に確定しているため、警告ログのみ。返却されない 1 単位は Project 削除まで残る（`services/application/quota.go`）。
- **作成直後は何も動かない**: Release が無いので Deployment は作られない。Application は `NoActiveRelease` のまま、最初の Release を人手で作る。
- **名前の一意性**は CRD ではなく予約（namereserve）が保証する。事前の存在確認はベストエフォート。

### 根拠

| 内容 | 場所 |
|---|---|
| ハンドラ | `services/application/connect_server.go` |
| 手順と補償 | `services/application/application_service.go`（`CreateApplication`）、`createReserved` |
| 環境の確認と CRD 作成 | `pkg/envensure/envensure.go`（`Ensure`） |
| クォータ予約 | `services/application/quota.go` |
| 配線（Project への dial） | `cmd/application-admin/main.go` |

## CreateRelease

成功した Build から Release CRD を作ります。Release は不変で、Application が owner です。
ここでは **ロールアウトは始まりません**（Promote で `activeReleaseRef` を切り替えて初めて動く）。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant RA as release-admin
    participant K as Kubernetes API<br/>(ワークロードクラスタ)

    C->>RA: CreateRelease(project_id, environment_id,<br/>application_id, build_id, container, ...)<br/>(共通 A・共通 B: releases write)
    RA->>RA: 入力検証
    RA->>K: Environment CRD を取得
    RA->>RA: Project の一致と NamespaceReady を確認
    RA->>K: Application を取得
    RA->>RA: コンテナ設定が種別 (web / worker) に合うか検証
    RA->>K: Build を取得
    alt Build が無い / 別 Application の Build / 未成功
        RA-->>C: NotFound / InvalidArgument / FailedPrecondition
    end
    RA->>K: Release CRD を作成 (owner = Application)
    RA->>K: Build がまだ存在するか再確認
    opt 作成直後に Build が消えていた
        RA->>K: Release を Failed (BuildNotFound) にする
        RA-->>C: エラー
    end
    RA-)RA: 監査ログ release.create (共通 D)
    RA-->>C: Release
```

- **Build の TTL 削除との競合対策**: build-controller が参照確認の直後に Build を消す可能性があるため、作成後にもう一度 Build を確認する。消えていた Release は Orchestrator に拾わせず Failed にする（`services/release/release_service.go`）。
- release-admin は **Release の業務処理では Project Service を呼ばない**（クラスタの解決だけは、すべての RPC の前に呼ぶ）。所属確認は Environment CRD の `spec.projectID` との比較だけで行う。

### 根拠

| 内容 | 場所 |
|---|---|
| ハンドラ | `services/release/connect_server.go` |
| 手順 | `services/release/release_service.go`（`CreateRelease`） |
| Build 再確認 | `services/release/release_service.go`（`confirmBuildStillExists`） |

## PromoteRelease / RollbackRelease

どちらも Application の `spec.activeReleaseRef` を書き換えるだけです。実際の切り替えは Orchestrator が行います。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant RA as release-admin
    participant K as Kubernetes API
    participant OR as orchestrator

    C->>RA: PromoteRelease / RollbackRelease(release_id)<br/>(共通 A・共通 B: releases write)
    RA->>K: Release と Application を取得
    alt Promote
        RA->>RA: すでに active なら何もせず成功<br/>Pending 以外 (実行済み) なら拒否
    else Rollback
        RA->>RA: Superseded (過去に active だった) 以外は拒否
        RA->>K: 同じ Application の Release を一覧<br/>RollingOut があれば拒否 (RolloutInProgress)
    end
    RA->>K: Application に merge patch<br/>spec.activeReleaseRef = release_id
    RA-)RA: 監査ログ release.promote / release.rollback (共通 D)
    RA-->>C: Release
    K-)OR: Application の更新イベント
    Note over OR: 次の図 (rollout 収束) へ
```

- merge patch を使うため、同時に行われた Application の他フィールドの更新を上書きしない。
- Rollback は対象が `Superseded` であることで Orchestrator が識別し、Canary 分析を飛ばす（`services/release/release_service.go`）。

### 根拠

`services/release/release_service.go`（`PromoteRelease`）、`RollbackRelease`、`activate`

## Orchestrator の rollout 収束

`activeReleaseRef` が変わると、Orchestrator が Deployment 等を作り、進捗を Release と Application の status に戻し、通知します。
Application を起点に収束させ、Release / Build / Deployment / Pod などの変化は Application に写像されます。

```mermaid
sequenceDiagram
    autonumber
    participant K as Kubernetes API
    participant OR as orchestrator<br/>(ApplicationReconciler)
    participant FL as Flagger<br/>(Canary のみ)
    participant NW as 通知経路<br/>(platformevents)

    K-)OR: Application / Release / Build / Deployment / Pod の変化
    OR->>K: Environment が停止中か確認 (停止なら suspended 扱い)
    OR->>K: ServiceAccount を保証
    OR->>OR: ホスト名の競合を判定 (古い Application が優先)
    alt activeReleaseRef が空 / Release なし / Build に image なし
        OR->>K: status を NotReady (理由付き) に更新
    end
    OR->>K: Release を取得し、Build から image を決定
    OR->>OR: 戦略と種別の整合を検証<br/>(worker の Canary、Flagger 無効下の Canary は失敗扱い)
    OR->>K: ConfigRevision を取得 (なければ ConfigNotFound)
    OR->>K: HPA を適用
    opt Canary 戦略
        OR->>K: Canary CR を適用 (Rollback / 再開時は分析を飛ばす)
        K-)FL: Canary の変化
    end
    OR->>K: Deployment を適用<br/>(希望状態のハッシュが同じなら書かない)
    opt web (worker は対象外)
        OR->>K: Service と Traefik IngressRoute / Middleware を適用
    end
    OR->>K: 進捗を観測 (Canary の status か Deployment の status)
    OR->>K: Release の phase、Application の status を更新<br/>(前の Release を Superseded に)
    opt rollout が終端 (Active または Failed)
        OR-)NW: release.rollout_succeeded / release.rollout_failed<br/>(project スコープ)
    end
    OR->>K: 保持数を超えた古い Release を削除
```

押さえておく点:

- **Flagger は Canary のときだけ関わる**。RollingUpdate は Deployment の status だけで判定する。Canary を一度使った Application は RollingUpdate に戻せない（`StrategyChangeUnsupported`）。
- **古い Canary の結果を信用しない猶予**: テンプレートを切り替えた直後は、Flagger が前回の Succeeded / Failed をまだ報告するため、90 秒は終端の観測を保留する。保留しないと、1 つも Pod が入れ替わる前に「デプロイ完了」を通知してしまう（`canaryDetectionGrace`）。
- **Deployment は書き換えを最小にする**: テンプレートが変わると新しい rollout が始まるため、`paas.dev/desired-hash` が同じなら書かない。
- **Pod や Build の変化で再収束する**: image がまだ無くて `ImageUnavailable` で止まった Application は、Build が image を出した時点で起こされる。
- 通知は rollout が終わったときの 1 回だけ。通知の記録は応答待ちをしない（共通 D）。
- Application の停止 (`spec.suspended`) と Environment の停止はここで反映する。Environment の停止はメモリ上のコピーにだけ反映し、Application の `spec.suspended` には書き戻さない（再開時に利用者の設定がそのまま戻る）。

### 根拠

| 内容 | 場所 |
|---|---|
| 収束の入口 | `services/orchestrator/application_reconciler.go`（`Reconcile`）、`reconcileWorkload` |
| 何を watch するか | `services/orchestrator/application_reconciler.go`（`SetupWithManager`） |
| rollout 本体 | `services/orchestrator/application_rollout.go` |
| 進捗の観測 | `services/orchestrator/application_rollout.go`（`observeCanary`）、`observeDeployment` |
| IngressRoute | `services/orchestrator/application_ingress.go` |
| 通知 | `services/orchestrator/application_notify.go` |

## webhook 起点の自動 Release

Application の `autoBuild` が有効な場合、git push の webhook から Build が作られ、成功すると Release が自動で作られます。
Build の実行そのものは [build.md](./build.md) の範囲です。

```mermaid
sequenceDiagram
    autonumber
    participant G as Git ホスト
    participant W as application-webhook
    participant K as Kubernetes API
    participant BC as build-controller<br/>(AutoReleaseReconciler)
    participant OR as orchestrator

    G->>W: POST /webhooks/git/{cluster_id}/{application_id}
    W->>W: 署名を検証 (失敗は一律 401)<br/>ブランチ一致と、同じ commit の Build がないことを確認
    W->>K: Build を作成 (trigger = webhook)<br/>Build の作成はプロセス内のライブラリ呼び出し
    W-->>G: 202 (Build を作った)。ブランチ不一致・同じ commit の Build 済みは 200<br/>429 (Build のキュー満杯)・503 は送信側に再配信を促す
    Note over K: Build が実行され、成功すると<br/>status.phase = Succeeded
    K-)BC: Build の更新イベント
    BC->>K: 対象 Application を取得 (autoBuild 有効か)
    BC->>K: 雛形の Release を選ぶ<br/>(active な Release、なければ最新の失敗でないもの)
    alt 雛形がない
        BC->>BC: 何もしない (最初の Release は人手で作る)
    end
    BC->>K: Release を作成 (名前は Build 名から決定論的に導出)
    opt Environment の autoActivate が有効
        BC->>K: activeReleaseRef を新 Release に切り替え<br/>(rollout 中は拒否。active の方が新しい Build なら切り替えない)
    end
    BC->>K: Build に auto-release の注釈を付ける (完了印)
    K-)OR: Application の更新イベント → rollout 収束
```

- **冪等性**: Release 名を Build 名のハッシュで決めるので、再実行や並行実行でも Release は 1 つしかできない。完了印がない限り、各段を何度でもやり直せる。
- **古い Build の遅延完了で巻き戻さない**: active な Release の Build より古い Build が後から成功した場合は、切り替えない。
- rollout 中は切り替えを拒否して再試行する。Namespace が未準備のときは 10 秒後に再試行する。
- 結果は Build の `AutoReleased` 条件に書く（成功は `Released`、失敗は `NamespaceNotReady` / `RolloutInProgress` / `ReleaseFailed`）。書けなくても処理は止めず、ログに残すだけ。
- 同じ処理を release-admin の `CreateRelease` と共有している（`autoRelease` が `CreateRelease` を呼ぶ）ため、Build の成功確認などの検証は手動と同じ。

### 根拠

| 内容 | 場所 |
|---|---|
| webhook 受信 | `services/application/webhook/handler.go`（`receive`）、`trigger` |
| 自動 Release | `services/release/auto_release.go`（`ReleaseFromBuild`）、`autoRelease` |
| 配線 | `cmd/build-controller/main.go` |

## Job の手動実行 (RunJob)

Job も他の CRD と同じく、application-admin は Job CRD に書くだけで、batch/v1 の Job や CronJob は Orchestrator が作る（ADR-0085）。
そのため `RunJob` は「実行の依頼」を Job の注釈に書き、Orchestrator がそれを拾って batch/v1 Job を起動する。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant AA as application-admin
    participant K as Kubernetes API
    participant OR as orchestrator<br/>(JobReconciler)

    C->>AA: RunJob
    Note over AA: 共通 A〜B（認証・認可: jobs write）
    AA->>K: Job を取得 (環境が別 Project のものなら「無い」扱い)
    AA->>K: Build を取得 (成功済みで image があるか)
    AA->>K: この Job の batch/v1 Job を一覧<br/>(依頼待ち + 実行中が上限 10 以上なら拒否)
    AA->>K: Job に run 依頼の注釈を merge patch<br/>(名前は実行 ID ごとに一意なので並行呼び出しは衝突しない)
    AA-->>C: 実行名 (Job ID と実行 ID から決定論的)
    K-)OR: Job の更新イベント
    OR->>K: 期限切れの依頼を削除 (TTL 超過、時刻が読めないもの)
    OR->>K: Build の image と ConfigRevision を取得
    alt image が無い / ConfigRevision が無い
        OR->>K: status を NotReady (ImageUnavailable / ConfigNotFound) にして終了<br/>(依頼は TTL まで残る。Build が image を出すと Job が起こされる)
    end
    alt Environment が停止中
        OR->>OR: 起動を保留 (依頼は TTL まで残り、期限切れで捨てる)
    else
        OR->>K: batch/v1 Job を作成 (既にあれば成功扱い)
        OR->>K: 依頼の注釈を削除
    end
    OR->>K: status を更新 (Ready、最終スケジュール時刻)
```

- **作成してから注釈を消す**: 途中で落ちても、次の reconcile で batch/v1 Job が既にあることを見て注釈だけ消す。
- **上限**: 依頼待ちは 10、実行中と合わせても 10。ResourceQuota は Pod 数しか縛らず、RunJob の連打で Job が溜まるのを防ぐため。
- 定期実行は同じ reconcile が `schedule` から CronJob を作る（空なら削除）。停止中の Environment では CronJob を suspend にする。
- `ListJobRuns` は batch/v1 Job に残っている分だけを返す。Running のまま Pod が起動できないものは、Pod を見て理由（root イメージ、pull 失敗）を付ける。

### 根拠

| 内容 | 場所 |
|---|---|
| RunJob と上限 | `services/application/job_service.go`（`RunJob`、`checkRunCapacity`） |
| run 依頼の起動と期限切れ | `services/orchestrator/job_reconciler.go`（`Reconcile`、`dropExpiredRunRequests`、`startRequestedRuns`） |
| 認可 | `services/application/job_connect_server.go`（`authorizeJobs`） |

## CreateGitCredential

Git credential は「CRD にメタデータ、同名の Secret に値」で持つ（ADR-0121）。値は書き込み専用で、どの RPC も返さない。
種類は 2 つある。トークン / SSH 鍵は Secret に値を保存する。**github-app 型は値を保存せず**、Build の開始時にトークンを発行する。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant AA as application-admin
    participant GH as GitHub
    participant PA as project-admin
    participant K as Kubernetes API

    C->>AA: CreateGitCredential
    Note over AA: 共通 A〜B（認証・認可: git credentials write）
    opt github-app 型
        AA->>K: Project に紐付いた installation を取得 (Active か)
        AA->>GH: installation が読めるリポジトリを一覧
        AA->>AA: repository_id が含まれることを確認し、完全名を得る
    end
    AA->>PA: GetEnvironment (環境の存在・Project の一致)
    AA->>K: Environment CRD を確認 (無ければ作る。Namespace が未準備なら再試行可能なエラー)
    AA->>K: Environment 内の credential 数を確認 (上限)
    AA->>K: GitCredential CRD を作成
    alt トークン / SSH 鍵
        AA->>K: Secret を作成 (CRD を owner にする)
        opt Secret の作成に失敗
            AA->>K: CRD を削除 (値のない credential を残さない)
        end
    else github-app 型
        Note over AA: Secret は作らない
    end
    AA-->>C: メタデータのみ (値は返さない)
```

- **CRD を先に書く**: Secret の owner にするため。Secret が書けなければ CRD を消し、値のない credential を残さない。後始末はキャンセルされた ctx でも動くよう `WithoutCancel` を使う。
- **削除**: Application の autoBuild か、残っている Build が参照している間は拒否する（次の clone が失敗するため）。Secret は owner 参照で GC され、application-admin は Secret の delete 権限を持たない。

### 根拠

| 内容 | 場所 |
|---|---|
| 作成と後始末 | `services/application/git_credential_service.go`（`CreateGitCredential`、`resolveGitHub`、`discard`） |
| 削除の使用中判定 | 同（`DeleteGitCredential`、`inUse`） |
| 環境の確認 | `pkg/envensure/envensure.go`（`Ensure`） |

## GitHub App の installation の紐付け

GitHub App の installation を Project に紐付ける。紐付けは Project ごとで、GitHubInstallation CRD は **テナントの Namespace の外にある 1 つのプラットフォーム Namespace** に置く（Secret は持たない）。
コールバックの内容は信用せず、state の署名と、ユーザー自身の OAuth で installation に触れることを確かめてから紐付ける。

```mermaid
sequenceDiagram
    autonumber
    participant U as ユーザー
    participant AA as application-admin
    participant GH as GitHub
    participant K as Kubernetes API<br/>(プラットフォーム Namespace)

    U->>AA: GetGitHubInstallUrl
    Note over AA: 共通 A〜B（認証・認可: git credentials write）
    AA->>AA: state に署名 (Project と呼び出し元 principal を束ねる)
    AA-->>U: GitHub の installation URL
    U->>GH: App をインストール
    GH-->>U: installation_id、code、state を付けてリダイレクト
    U->>AA: CompleteGitHubInstallation
    Note over AA: 共通 A〜B（認証・認可）
    AA->>AA: state を検証 (自分が署名・期限内・同じ principal・同じ Project)
    AA->>GH: OAuth code をユーザートークンに交換
    AA->>GH: そのユーザーが installation にアクセスできるか
    Note over AA: ユーザートークンは使い捨てで保存しない
    AA->>GH: installation を取得 (アカウント、リポジトリ選択、停止中か)
    AA->>K: GitHubInstallation を作成 (status.state も同時に書く)
    alt 既に存在する
        AA->>K: 取得し、同じ Project なら成功 (冪等)、別 Project なら拒否
    end
    AA-->>U: 紐付けた installation
```

- **state が必要な理由**: 別の Project や別の人のコールバックで紐付けられないようにするため。state が違うと一律 `ErrGitHubStateInvalid`。
- **GitHub の障害**: installation の消失・停止・リポジトリ不可は FAILED_PRECONDITION 側、それ以外（5xx、レート制限）は再試行可能。App の鍵が拒否された場合はログに出すが、呼び出し元の責任にはしない。
- **解除**: `DeleteGitHubInstallation` は credential が使っていれば拒否する。Project 削除時は `UnlinkProject` が、Environment（と credential）が消えた後に、使用中の確認なしでまとめて外す。
- **Project 削除**: `OnProjectDeleted` は Environment が残っている間は IN_PROGRESS を返し、0 になってから紐付けを外す。

### 根拠

| 内容 | 場所 |
|---|---|
| 紐付けとコールバックの検証 | `services/application/github_app_service.go`（`InstallURL`、`CompleteInstallation`、`DeleteInstallation`） |
| Project 削除の後始末 | 同（`UnlinkProject`）、`services/application/service_operator_server.go` |
| 配線 | `cmd/application-admin/main.go` |

## GitHub App のトークン発行と push 起点の Build

github-app 型の credential は値を持たない。Build を始めるとき build-controller がトークンを要求し、application-admin が GitHub に 1 リポジトリ・読み取り専用のトークンを発行させる。
push を受ける側（application-webhook）は、GitHub App の 1 つの webhook エンドポイントで全 installation の push を受ける。

```mermaid
sequenceDiagram
    autonumber
    participant G as GitHub
    participant W as application-webhook
    participant K as Kubernetes API<br/>(各 workload cluster)
    participant BC as build-controller
    participant AA as application-admin<br/>(Platform)
    participant GH as GitHub API

    G->>W: POST /webhooks/github-app (push)
    W->>W: App の署名を検証 (本文を読む前。失敗は一律 401)
    W->>K: installation と repository に合う github-app credential を<br/>全クラスタから検索
    loop credential ごと
        W->>K: installation を確認 (同じ Project の Active か)
        W->>K: その credential を使う Application を取得
        W->>W: autoBuild 有効・ブランチ一致・URL が credential のリポジトリと一致するものだけ残す
        W->>K: 同じ commit の Build があれば飛ばし、無ければ Build を作成
    end
    W-->>G: 作成あり 202 / 対象なし 200 / 失敗は 429→503→500 の順で再配送を促す
    Note over K: Build が作られる
    K-)BC: Build の作成イベント
    BC->>BC: credential が github-app 型 (保存された値がない)
    BC->>AA: MintGitHubInstallationToken (project_id、environment_id、credential_id)
    Note over AA: 信頼済みサービスであること。さらに、build-controller の<br/>workload cluster 用アカウントは Project の cluster と一致するときだけ<br/>(プラットフォーム側の build-controller はどの cluster でも可。不一致は NotFound)
    AA->>K: GitCredential を取得 (環境と Project の一致)
    AA->>K: installation を確認 (同じ Project の Active か)
    AA->>GH: 1 リポジトリ・読み取り専用のトークンを発行
    AA-->>BC: トークンと期限
    BC->>BC: 得たトークンを Build の clone 用の値に使う
```

- **二重の確認**: credential を作るときの確認に加え、push 時と発行時にも「installation は同じ Project のもので Active か」を見る。webhook の `installation` イベント（suspend / unsuspend / deleted）は状態の鏡写しにすぎず、アクセスの根拠にはしない。発行は常に GitHub に対して行うので、GitHub 側で拒否されればそこで止まる。
- **エラーの扱い**: 見つからない・installation が使えない場合は Build を失敗させる（NOT_FOUND / FAILED_PRECONDITION）。GitHub の一時障害は UNAVAILABLE で build-controller が再試行する。
- **監査**: 発行の成功・拒否・失敗はすべて監査に記録する（`recordMint`）。
- **クラスタの照合**: workload cluster のアカウントは、自分のクラスタにある Project の分しか発行できない（DES-02）。照合に落ちた場合は、他のクラスタの Project を探れないよう NotFound を返す（`pkg/caller/cluster.go`）。
- application-webhook が複数クラスタを検索するため、同じ repository の credential が複数の Project にあれば、それぞれに Build が作られる。

### 根拠

| 内容 | 場所 |
|---|---|
| webhook の受信と対象選び | `services/application/webhook/github_app.go`（`receiveGitHubApp`、`buildPushTargets`、`pushTargets`） |
| installation の状態の鏡写し | 同（`githubAppInstallation`） |
| トークン発行 RPC | `services/application/platform_server.go`（`MintGitHubInstallationToken`、`mintError`） |
| 発行の実体 | `services/application/github_app_service.go`（`MintToken`） |
| build-controller 側 | `services/build/git_credentials.go`（`mintGitHubToken`）、`services/build/github_token_client.go` |

## Project 削除時の後始末

Project の削除では、Project Service が application-admin の `OnProjectDeleted` を呼びます（全体は [project.md](./project.md#project-削除の後始末)）。Application はこの呼び出しで、Project の **すべての Environment CRD を、すべてのワークロードクラスタで** 削除します。CRD が消えると、Orchestrator が Namespace を消し、Application、Release、Build、Function、Job、Secret はまとめて消えます。

| 状況 | 応答 |
|---|---|
| どれかのクラスタで削除に失敗した | `FAILED`（理由つき。RPC のエラーにはしない）。Project Service が理由を記録して再試行する |
| Environment がまだ残っている（Namespace を消している途中を含む） | `IN_PROGRESS` |
| 残りが 0 | GitHub App の紐付け（`UnlinkProject`）を外して `DONE` |

- クラスタごとの削除は並行して行い、1 つのクラスタが失敗しても他のクラスタは試す。失敗は全クラスタ分をまとめて返し、一部だけ終わった状態を `DONE` と報告しない。
- 何度呼んでも同じ結果になり、呼び直しが進捗の確認を兼ねる。
- 呼べるのは信頼済みサービスだけ。Function は Application を CLEANUP 依存として宣言しているので、Application を有効にしていない Project でもこの呼び出しは行われる（[function.md](./function.md#function-の削除と-project-削除)）。

`services/application/service_operator_server.go`（`OnProjectDeleted`）、`services/application/project_deleter.go`（`DeleteProjectEnvironments`）
