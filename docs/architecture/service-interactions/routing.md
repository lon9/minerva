# Routing Service

最終確認: 2026-11-21（main の `216d905a` 時点のコード）

Routing Service はテナントの独自ドメイン（Custom Domain）を扱います。構成は 2 つのバイナリです。

| バイナリ | 役割 |
|---|---|
| `routing-admin`（`cmd/routing-admin`、実装は `services/routing`） | 独自ドメインの申請（Postgres が正本）、DNS 検証ワーカー、ワークロードクラスタとの同期ワーカー、gRPC API |
| `routing-controller`（`cmd/routing-controller`） | ワークロードクラスタ内で CustomDomain CRD を実体化する。gRPC は公開しない |

`routing-admin` は 2 つのリスナーを持ちます。テナント向けの `RoutingService` は public、`ServiceOperatorService` と `RoutingPlatformAdminService` は internal 専用のリスナーです。
共通の認証・認可・記録は [00-common-flows.md](./00-common-flows.md) を参照します。

## RPC 一覧

| RPC | 認可 | 他サービス・外部呼び出し | 図 |
|---|---|---|---|
| RoutingService.CreateCustomDomain | 共通 B（`create`） | project-admin、ワークロードクラスタ（読み取り） | [あり](#createcustomdomain) |
| RoutingService.VerifyCustomDomain | 共通 B（`create` と同じ権限） | DNS リゾルバー | [あり](#verifycustomdomain) |
| RoutingService.UpdateCustomDomain | 共通 B（`update`） | なし（`labels`の書き込みだけ） | 表のみ |
| RoutingService.DeleteCustomDomain | 共通 B（`delete`） | ワークロードクラスタ | [あり](#deletecustomdomain-と-forcereleasecustomdomain) |
| RoutingService.GetCustomDomain | 共通 B（`get`） | ワークロードクラスタ（証明書期限の読み取り）、DNS（案内表示用） | 表のみ |
| RoutingService.ListCustomDomains | 共通 B（`list`） | ワークロードクラスタ（証明書期限の読み取り） | 表のみ |
| RoutingService.GetLimits | 共通 B（`list`） | なし | 表のみ |
| RoutingPlatformAdminService.ForceReleaseCustomDomain | 共通 C（Operator か信頼済みサービス） | ワークロードクラスタ、notification-worker | [あり](#deletecustomdomain-と-forcereleasecustomdomain) |
| RoutingPlatformAdminService.BlockHostname / UnblockHostname / ListBlockedHostnames / ListAllCustomDomains | 共通 C | なし（ListAll は証明書期限のためクラスタを読む） | 表のみ |
| ServiceOperatorService.OnProjectServiceEnabled / OnProjectDeleted / DescribeCatalog | 共通 C | iam-admin、ワークロードクラスタ | [あり](#project-の有効化と削除時の後始末) |

権限キーの定義は `services/routing/permissions.go`。

## 状態の持ち方

状態は Postgres の `custom_domains` 行にあります。ワークロードクラスタの CustomDomain CRD は、検証を通った後の **実体化の結果** です。

```mermaid
stateDiagram-v2
    [*] --> PENDING_DNS: CreateCustomDomain
    PENDING_DNS --> PROVISIONING: DNS 検証 OK (Verifier が Provision)
    PENDING_DNS --> EXPIRED: 7 日間 DNS が通らない
    PENDING_DNS --> RELEASED: DeleteCustomDomain
    EXPIRED --> RELEASED: DeleteCustomDomain
    PROVISIONING --> ACTIVE: routing-controller が証明書とルートを Ready にした (Syncer)
    PROVISIONING --> FAILED: 検証後 1 時間たっても Ready にならない (Syncer)
    FAILED --> ACTIVE: 後から Ready になった (Syncer)
    ACTIVE --> DNS_MISCONFIGURED: 定期 DNS 再確認で NG (Verifier)
    DNS_MISCONFIGURED --> ACTIVE: DNS が直った (Verifier)
    PROVISIONING --> DELETING: Delete / ForceRelease / Application 消滅 (Syncer sweep)
    ACTIVE --> DELETING: 同上
    DNS_MISCONFIGURED --> DELETING: 同上
    FAILED --> DELETING: 同上
    DELETING --> RELEASED: CRD が消えた (Syncer)
    RELEASED --> [*]
```

- ホスト名を占有する状態は `PROVISIONING` / `ACTIVE` / `DNS_MISCONFIGURED` / `FAILED` / `DELETING`（`State.HoldsHostname`、DB の部分ユニークインデックスと対応）。`PENDING_DNS` は何も予約しない。
- 遷移ごとに「誰がやるか」が決まっている。API（`routing-admin` の RPC）は `PENDING_DNS` の作成と `DELETING` / `RELEASED` への削除系だけを行い、`PROVISIONING` への昇格は Verifier だけが行う。

## ワーカー（routing-admin 内）

`routing-admin` は gRPC に加えて 2 つのループを同じプロセスで動かします。複数レプリカでも安全に動くよう、各ステップは冪等で、行の取り合いは DB 側で解決します。

| ワーカー | 周期の設定 | やること |
|---|---|---|
| Verifier | `cfg.VerifyInterval` | `LeaseDue` で期限が来た行をリースして DNS 検証し、状態を進める。初回成功時にホスト名の競合解決と CRD 作成を行う |
| Syncer | `cfg.SyncInterval` | `PROVISIONING` / `FAILED` / `DELETING` の行をクラスタの CRD と突き合わせる |
| Syncer（sweep / notice） | `cfg.SweepInterval` | Application の消滅検出、証明書期限の通知、消えた CRD の再作成 |

## CreateCustomDomain

ホスト名を申請します。この時点では DNS の確認も CRD の作成もしません。`PENDING_DNS` の行を作り、利用者に DNS で何を設定すべきかを返すだけです。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant T as Traefik (public)
    participant RA as routing-admin
    participant DB as routing DB (Postgres)
    participant PA as project-admin
    participant K as ワークロードクラスタ<br/>(kube API)

    C->>T: CreateCustomDomain(project_id, environment_id,<br/>application_id | function_id, hostname)
    T->>RA: 共通 A
    RA->>RA: 共通 B (create)
    RA->>RA: id の形式検査<br/>ホスト名を正規化 (予約ドメイン・apps 配下などを拒否)
    RA->>DB: ブロックリストに載っているか
    alt ブロック済み
        RA-->>C: エラー (ErrHostnameBlocked)
    end
    opt Project の cluster_id がプロセス内のキャッシュに無い (初回だけ)
        RA->>PA: GetProject(project_id)
        PA-->>RA: cluster_id
    end
    RA->>K: Environment と Application / Function を Get<br/>(KubeTargetDirectory.Lookup。cluster_id のクラスタへ)
    K-->>RA: 既定ホスト名 (CNAME 先)
    alt 対象がない / 他 Project の Environment / worker
        RA-->>C: NotFound / FailedPrecondition 系
    end
    RA->>DB: Project 全体と対象ごとの件数を数える (CountLive)
    alt 上限超過 (既定: Project 20、対象 10)
        RA-->>C: 上限超過エラー
    end
    RA->>RA: cluster_id を取得 (Lookup で解決済みなので、キャッシュから)
    RA->>DB: 検証トークンを生成して行を作成 (PENDING_DNS)
    RA-)RA: 監査ログ routing.customdomains.create (共通 D)
    RA->>RA: DNS 設定の案内を組み立てる<br/>TXT + (サブドメイン: CNAME / apex: A・AAAA)
    RA-->>C: CustomDomain (state=PENDING_DNS, dns_records)
```

- `cluster_id` は Project に一度割り当てられたら変わらない（ADR-0097）ため、`ProjectClusterResolver` は取得結果をプロセスの寿命の間キャッシュする。失敗した取得と空の値はキャッシュしない。`Lookup` の中でも同じ resolver を使うので、実際の `GetProject` は初回の 1 回だけになる。
- 対象の取得は、Release Service と同様に **クラスタの CRD を直接読む**。Environment が別 Project のものなら「存在しない」と同じに見せ、id が漏れないようにしている。
- apex ドメインでは CNAME が使えないため、案内には `routing-probe.<apps ドメイン>` の A / AAAA を載せる。この名前の解決で DNS リゾルバーを呼ぶ。
- ブロックリストの判定は完全一致のみ。すでに保持中のドメインには効かない（その場合は ForceRelease を使う）。
- ブロックリストの確認が先、上限の確認が後、という順序は `Service.CreateCustomDomain` のとおり。

## VerifyCustomDomain

利用者が「今すぐ DNS を確認してほしい」と押す RPC です。結果は記録しますが、**`PENDING_DNS` から `PROVISIONING` への昇格はしません**。昇格は競合する申請の解決と CRD の作成を伴い、Verifier だけが行います。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant RA as routing-admin
    participant DB as routing DB (Postgres)
    participant D as DNS リゾルバー

    C->>RA: VerifyCustomDomain(project_id, custom_domain_id)<br/>(共通 A → 共通 B)
    RA->>DB: 行を取得
    RA->>RA: PENDING_DNS / ACTIVE / DNS_MISCONFIGURED 以外は FailedPrecondition
    RA->>RA: Project ごとの 1 分あたり回数制限 (既定 10 回、プロセス内)
    alt 超過
        RA-->>C: 回数制限エラー
    end
    RA->>D: TXT (所有確認) と A / AAAA (probe と比較) と CAA
    D-->>RA: 結果
    Note over RA,D: リゾルバーの失敗は判定にせずエラーで返す<br/>(DNS 障害で稼働中のドメインを DNS_MISCONFIGURED にしないため)
    RA->>DB: 判定結果と次回確認時刻を記録 (RecordCheck)
    Note over RA,DB: PENDING_DNS で検証 OK のときは次回確認を即時にして<br/>Verifier にすぐ拾わせる
    RA-->>C: CustomDomain
```

- 回数制限はプロセス内のメモリで数えるため、レプリカが複数あると Project あたりの実効上限はレプリカ数倍になる。

## DNS 検証と実体化（Verifier）

`PENDING_DNS` の行が検証に通ると、Verifier がホスト名を確保し、ワークロードクラスタに CustomDomain CRD を作らせます。
同じホスト名を複数の Project が申請できるため、**TXT が残っている側が勝つ**規則で競合を解決します（ADR-0104）。

```mermaid
sequenceDiagram
    autonumber
    participant V as routing-admin<br/>(Verifier)
    participant DB as routing DB (Postgres)
    participant D as DNS リゾルバー
    participant K as ワークロードクラスタ<br/>(kube API)
    participant RC as routing-controller
    participant AW as audit-writer

    loop VerifyInterval ごと
        V->>DB: LeaseDue (期限が来た行を 2 分リースして最大 50 件)
        loop 行ごと
            V->>D: Check (TXT / 宛先 / CAA)
            alt リゾルバー失敗
                V->>V: ログのみ。状態は変えず、リース切れで再試行
            else PENDING_DNS かつ検証 OK
                V->>DB: FindHolder (現在そのホスト名を保持している行)
                opt 保持者がいる
                    V->>D: 保持者の TXT がまだあるか
                end
                V->>DB: Provision (保持者が TXT を失っていれば取って代わる)
                alt 保持者が TXT を維持
                    V->>DB: PENDING_DNS のまま理由を記録<br/>(誰が保持しているかは明かさない)
                else 保持者が途中で変わった / 状態が動いた
                    V->>V: 今回は見送り、次のリースで再評価
                else 成功
                    V->>DB: PROVISIONING で記録
                    opt 取って代わった場合
                        V-)AW: take_over (奪った側) / taken_over (奪われた側)
                        V->>K: 奪われた側の CustomDomain を削除
                    end
                    V->>K: CustomDomain CRD を作成 (または spec を合わせる)<br/>名前は cd-<custom_domain_id>
                end
            else それ以外 (ACTIVE の定期再確認など)
                V->>DB: AfterCheck で次の状態を記録
                opt ACTIVE → DNS_MISCONFIGURED
                    V-)V: 通知 custom_domain.dns_misconfigured (共通 D)
                end
            end
        end
    end
    K-->>RC: CustomDomain の作成を検知
    Note over RC,K: 次の「CustomDomain の実体化」へ
```

- 状態ごとの確認間隔: `PENDING_DNS` は最初の 30 分は 1 分おき、その後は経過時間に応じて最大 1 時間まで延ばす。稼働中のドメインは 1 日 1 回。`PENDING_DNS` のまま 7 日たつと `EXPIRED`（`state.go`）。
- CRD の作成に失敗しても行は `PROVISIONING` のまま残る。次の Syncer が「CRD がない」を見て作り直す。作成は冪等。
- 取って代わられた側の CRD の削除に失敗した場合は、エラーを返して Verifier のログに残る。奪った側の行はすでに `PROVISIONING` に進んでおり、その場合 `Realize` は実行されない。奪った側の CRD は、次の Syncer が「CRD がない」を見て作る。

## CustomDomain の実体化（routing-controller）

ワークロードクラスタ内で動き、`routing-admin` とは CRD の spec と status だけでやり取りします（gRPC なし）。

```mermaid
sequenceDiagram
    autonumber
    participant K as kube API<br/>(ワークロードクラスタ)
    participant RC as routing-controller<br/>(CustomDomainReconciler)
    participant CM as cert-manager
    participant TR as Traefik

    K-->>RC: CustomDomain / 参照先の Application・Function の変更
    RC->>K: 参照先の status.route を読む
    alt 参照先がない / route がまだない
        RC->>K: IngressRoute を削除 (Function が停止した場合に迂回させない)
        RC->>K: status: RouteReady=False (TargetNotReady)
        RC-->>RC: 30 秒後に再確認
    else route がある
        RC->>K: Certificate を作成 (issuer は HTTP-01 専用の ClusterIssuer)
        K-->>CM: Certificate
        CM->>CM: ACME HTTP-01 で証明書を発行し Secret に格納
        RC->>K: Certificate が Ready か読む
        alt Ready
            RC->>K: IngressRoute を作成<br/>(Host(`hostname`) → Application の公開バックエンド + ミドルウェア)
            RC->>K: status: CertificateReady=True, RouteReady=True
        else 未発行
            Note over RC,K: すでに IngressRoute があれば (更新中) そのまま残す
            RC->>K: status: CertificateReady=False
            RC-->>RC: 1 分後に再確認
        end
    end
    K-->>TR: IngressRoute (entryPoint "apps")
```

- 削除はコントローラー側に処理がない。Certificate と IngressRoute は CustomDomain の子としてガベージコレクションされ、`routing-admin` は **foreground 削除** で CRD を消す。そのため「CRD が見つからない」は「もうルートが公開されていない」を意味し、Syncer はそれを根拠にホスト名を解放する（`KubeRealizer.Unrealize`）。
- TLS Secret は Environment の Namespace に置く。IngressRoute は同じ Namespace の Secret しか参照できないため。
- Traefik と cert-manager のリソースは unstructured のまま扱う（Go 型の依存を避けるため）。

## 状態の同期（Syncer）

Postgres の行と CRD の実際の状態を突き合わせ、行を前に進めます。クラスタの停止で誰かのホスト名を解放しないよう、「存在しない」が確定したときだけ動きます。

```mermaid
sequenceDiagram
    autonumber
    participant S as routing-admin<br/>(Syncer)
    participant DB as routing DB (Postgres)
    participant K as ワークロードクラスタ<br/>(kube API)
    participant NW as notification-worker
    participant AW as audit-writer

    Note over S,AW: SyncOnce (SyncInterval ごと)
    S->>DB: PROVISIONING / FAILED の行を一覧
    loop 行ごと
        S->>K: CRD の状態を読む (Realization)
        alt CRD がない
            S->>K: Realize (作り直す。冪等)
        else Ready (証明書とルートが現世代で True)
            S->>DB: ACTIVE へ遷移 (遷移済みなら何もしない)
            S-)AW: activate (共通 D、システム記録)
        else PROVISIONING のまま 1 時間経過
            S->>DB: FAILED へ遷移 (理由は証明書の失敗メッセージ)
            S-)NW: custom_domain.failed
        end
    end
    S->>DB: DELETING の行を一覧
    loop 行ごと
        S->>K: CRD の状態を読む
        alt CRD が残っている
            S->>K: Unrealize を再実行
        else 消えた
            S->>DB: RELEASED へ遷移 (ホスト名を解放)
        end
    end

    Note over S,AW: SweepOnce / NoticeOnce (SweepInterval ごと)
    loop 稼働中の行 (全クラスタ分)
        S->>K: 対象の Application / Function を Lookup
        alt NotFound が確定
            S->>K: Unrealize (先にルートを消す)
            S->>DB: DELETING へ遷移 (理由: the target was deleted)
        else それ以外のエラー
            S->>S: 何もしない (クラスタ障害で解放しない)
        end
    end
    loop ACTIVE の行
        S->>K: CRD と証明書の期限を読む
        alt CRD が消えていた
            S->>K: Realize (Postgres が正本)
        else 期限まで 14 日未満
            S->>DB: 通知済みを記録 (証明書ごとに 1 回だけ true)
            S-)NW: custom_domain.certificate_expiring
        end
    end
```

- 通知は `platformevents.Recorder` 経由で、応答を待たず、失敗しても処理の結果を変えない（共通 D）。`ROUTING_ADMIN_NOTIFICATION_WORKER_ADDR` が未設定なら何も送らない。
- 14 日前の通知は、cert-manager が約 30 日前から更新を試みるため、「それでも期限が近い」は更新の失敗を意味する、という前提。

## DeleteCustomDomain と ForceReleaseCustomDomain

どちらも「配信を止めてからホスト名を解放する」順序です。違いは呼び出し元と、理由と通知の有無です。

```mermaid
sequenceDiagram
    autonumber
    participant C as 呼び出し元<br/>(テナント / Operator)
    participant RA as routing-admin
    participant DB as routing DB (Postgres)
    participant K as ワークロードクラスタ<br/>(kube API)
    participant RC as routing-controller
    participant NW as notification-worker

    alt DeleteCustomDomain (テナント)
        C->>RA: DeleteCustomDomain(project_id, custom_domain_id)<br/>共通 A → 共通 B (delete)
    else ForceReleaseCustomDomain (Operator / 信頼済みサービス)
        C->>RA: ForceReleaseCustomDomain(custom_domain_id, reason)<br/>internal リスナー、共通 C。reason 必須
    end
    RA->>DB: 行を取得
    alt RELEASED
        RA-->>C: そのまま返す (何もしない。最初の理由が残る)
    else PENDING_DNS / EXPIRED (配信していない)
        RA->>DB: RELEASED へ (deleted_at を記録)
    else 配信中 (PROVISIONING / ACTIVE / ...)
        RA->>DB: DELETING へ
        RA->>K: CustomDomain を foreground 削除 (依頼する)
        K-->>RA: 削除の依頼を受理
        RA->>DB: RELEASED へ (CRD が消えるのは待たない)
        K-->>RC: 削除の検知
        Note over K,RC: 以降、Certificate と IngressRoute が子として GC され、<br/>それが消えてから CRD が消える
    end
    RA-)RA: 監査ログ delete / force_release (共通 D)
    opt ForceRelease のみ
        RA-)NW: custom_domain.force_released (Project の管理者へ。reason は載せない)
    end
    RA-->>C: CustomDomain
```

- クラスタへの削除の依頼に失敗したときは、行は `DELETING` のまま残る。Syncer が CRD の有無を見て削除を再実行し、消えたら `RELEASED` にする。
- **`RELEASED` にする時点が経路で違う**。API の経路（`DeleteCustomDomain`、`ForceReleaseCustomDomain`）は、foreground 削除を依頼して受理されたら、CRD が消えるのを待たずに `RELEASED` にする（`services/routing/service.go`、`platform_service.go`）。Syncer の経路（Application の消滅など）は `DELETING` にして、CRD が消えたのを確かめてから `RELEASED` にする。`KubeRealizer.Unrealize` のコメントは「CRD が無い = ルートが配信していない」を前提にしているが、API の経路はこの確認をしない。解放から配信の停止までの間に、同じホスト名を別の Project が申請できる窓があるかどうかは、本書では確認していない。
- Operator が入力した `reason` は監査ログにだけ残し、テナントへの通知には載せない（内部メモ扱い）。

## Project の有効化と削除時の後始末

Routing は Project ごとに有効化する（opt-in）サービスです（`Enablement_ENABLEMENT_OPT_IN`）。依存は IAM と Application が HARD、Function が SOFT（Function を対象にした独自ドメインが先に消えるべきため）。

```mermaid
sequenceDiagram
    autonumber
    participant PA as project-admin
    participant RA as routing-admin<br/>(ServiceOperatorService)
    participant IA as iam-admin<br/>(IamPlatformAdminService)
    participant DB as routing DB (Postgres)
    participant K as ワークロードクラスタ<br/>(kube API)

    Note over PA,RA: サービスを有効化したとき
    PA->>RA: OnProjectServiceEnabled(project_id)<br/>internal、共通 C (信頼済みサービスのみ)
    RA->>IA: Routing のサービスグループへ project reader ロールを付与<br/>(svcoperator.GrantRolesToServiceGroup)
    IA-->>RA: OK (既存なら成功)
    RA-->>PA: OK

    Note over PA,RA: Project を削除したとき
    PA->>RA: OnProjectDeleted(project_id)<br/>共通 C
    RA->>DB: Project の生きているドメインを全件取得
    loop ドメインごと (最初の失敗で中断)
        RA->>DB: 状態に応じて RELEASED / DELETING
        RA->>K: 配信中なら CustomDomain を削除
    end
    alt 失敗なし
        RA-->>PA: DONE
    else 失敗 (RPC エラーではなく結果として返す)
        RA-->>PA: FAILED + reason
        Note over PA: カスケードを動かす側が理由を記録して再試行
    end
```

- `OnProjectDeleted` は冪等。解放済みの行は一覧に出ないため、再実行は残りだけを処理する。`IN_PROGRESS` は、解放しきれていない行が残るときに返る。
- `DescribeCatalog`（権限と Lifecycle の宣言）は IAM か Operator が読む。

## 内部サービス間の呼び出し

| 呼び出し | 方式 | 補足 |
|---|---|---|
| routing-admin → project-admin（GetProject） | `svcauth.DialClient`（Hydra のクライアント資格情報でトークン取得）で gRPC | audience は `minerva-gateway`（`cmd/routing-admin/main.go`） |
| routing-admin → iam-admin（ロール付与） | 同上。`IAMPlatformAdminAddr` が空のときは付与器が `nil` になり、`OnProjectServiceEnabled` は明示的に失敗する | |
| routing-admin → iam-authz | `pkg/authz`（Node Agent の UDS を先に試し、だめなら直接） | 共通 B |
| routing-admin → ワークロードクラスタ | `kubeclient.Registry`（`cluster_id` ごとの kube クライアント） | Application / Function / Environment の読み取りと CustomDomain の作成・削除 |
| routing-admin → DNS | 設定したリゾルバー（`cfg.DNSResolvers`）。タイムアウト付き | |
| 他サービス → routing-admin（internal リスナー） | 共通 C。内部リスナーは `statusauth` で ForwardAuth のステータスヘッダーを再検証する（ADR-0141、IMP-69） | public リスナーには出さない（ADR-0029） |

## 根拠

- 状態遷移・検証間隔: `services/routing/state.go`
- 申請・検証・削除・上限・案内: `services/routing/service.go`（`CreateCustomDomain`、`VerifyCustomDomain`、`DeleteCustomDomain`、`PurgeProject`、`dnsRecords`）
- DNS チェック: `services/routing/check.go`（`Checker.Check`）
- Verifier（競合解決・実体化）: `services/routing/verifier.go`（`RunOnce`、`provision`）
- Syncer: `services/routing/syncer.go`（`SyncOnce`、`SweepOnce`、`NoticeOnce`）
- CRD の読み書き・対象の参照: `services/routing/kube_adapters.go`（`KubeTargetDirectory`、`KubeRealizer`、`KubeRealizationReader`）
- クラスタ解決: `services/routing/cluster_resolver.go`
- コントローラー: `services/routing/domain_reconciler.go`（`CustomDomainReconciler.Reconcile`）、`cmd/routing-controller/main.go`
- Operator 向け: `services/routing/platform_service.go`、`services/routing/platform_server.go`
- Project 有効化・削除: `services/routing/service_operator_server.go`
- 通知・監査: `services/routing/notification.go`、`services/routing/audit.go`
- 配線とリスナー: `cmd/routing-admin/main.go`
