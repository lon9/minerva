# Routing Service 設計（`routing-admin` / `routing-controller`）

実装TODO（進捗の正本）: [routing-service-implementation-todo](../todo/routing-service-implementation-todo.md)

[control-plane-architecture.md](../architecture/control-plane-architecture.md) 8章のRouting Serviceの詳細設計をまとめる。テナントのApplicationに**利用者自身のドメイン（カスタムドメイン）**でHTTPS公開する機能を担う。既定ホスト名とワイルドカードTLS（[ADR-0080](../adr/0080-tenant-default-hostname-and-wildcard-tls-on-dedicated-entrypoint.md)）は引き続きOrchestratorの責務で、本サービスはその上に追加する。

実装は未着手（本ドキュメントは設計のみ）。2026-10-09、[ADR-0103](../adr/0103-routing-service-claims-in-postgres-realization-via-customdomain-crd.md)〜[ADR-0105](../adr/0105-custom-domain-tls-per-domain-cert-manager-http01.md)で方針を決めた（いずれもproposed）。

## 1. スコープ方針

| 対象 | 扱い |
|---|---|
| `kind: web`のApplicationへのカスタムドメイン（HTTPS）の追加・検証・削除 | 本設計の対象。1ドメイン=1Application、1Applicationに複数ドメイン可 |
| 所有権の検証（TXT）とルーティング先のDNS確認 | 本設計の対象（[ADR-0104](../adr/0104-custom-domain-ownership-by-txt-token-and-routing-target-dns-check.md)） |
| ドメインごとの証明書の発行・更新（cert-manager、HTTP-01） | 本設計の対象（[ADR-0105](../adr/0105-custom-domain-tls-per-domain-cert-manager-http01.md)） |
| 既定ホスト名の生成・ワイルドカードTLS | **依存しない**。Orchestratorの責務のまま。カスタムドメインを追加しても既定ホスト名は常に有効（ADR-0080 5.） |
| 利用者持ち込みの証明書（BYO） | **スコープ外** |
| ワイルドカードのカスタムドメイン | **スコープ外** |
| TCP/非HTTPの公開 | **スコープ外**（[ADR-0085](../adr/0085-worker-application-kind-and-job-crd-on-native-batch.md) 3.） |
| ホスト名のリダイレクト（www↔apex）、パスベースルーティング、1ホストで複数Application | **スコープ外** |
| プロキシ型DNS（CDNのオレンジクラウド等）の背後 | **スコープ外**（ルーティング先検査が通らない） |
| Function（FaaS）へのドメイン割り当て | 対象。`CustomDomain`の参照先は`targetRef {kind, name}`（`Application` \| `Function`）。Functionの経路は`status.route`のmiddleware付きで受け取る（[ADR-0112](../adr/0112-custom-domain-target-ref-generalization-for-function.md)、[ADR-0064](../adr/0064-faas-as-separate-function-crd-caas-first.md)） |
| ドメインの購入・DNSホスティング・DNSレコードの自動設定 | **スコープ外**。利用者が自分のDNSに設定する |

## 2. サービス構成（プロセス分離）

| プロセス | 置き場所 | 責務 |
|---|---|---|
| `routing-admin`（`services/routing`） | Platform | gRPC CRUD、claimの一意性（Postgres）、DNS検証ワーカー、`CustomDomain` CRDの書き込み、掃除ワーカー、`ServiceOperatorService` |
| `routing-controller`（`cmd/routing-controller`） | 各ワークロードクラスタ | `CustomDomain` CRDのreconcile（`Certificate`と`IngressRoute`の生成、`status`への反映） |

```mermaid
flowchart LR
    user["利用者"] -->|"CreateCustomDomain<br/>(Traefik: ForwardAuth)"| admin["routing-admin<br/>(Platform)"]
    admin -->|claim・検証状態| pg[("Postgres<br/>custom_domains")]
    admin -->|"TXT / A / CAA 検査"| dns["権威DNS<br/>(利用者のゾーン)"]
    admin -->|"検証通過後のみ作成"| cd["CustomDomain CRD<br/>(env-&lt;id&gt; Namespace、ワークロードクラスタ)"]
    cd --> ctrl["routing-controller"]
    ctrl --> cert["Certificate<br/>(cert-manager)"]
    ctrl --> ir["IngressRoute cd-&lt;id&gt;<br/>(entryPoint: apps)"]
    cert -->|HTTP-01| acme["ACME CA"]
    orch["Orchestrator"] -->|"Application.status.route"| ctrl
    ir --> svc["Application Service /<br/>TraefikService(Flagger)"]
```

マルチクラスタでの配置は[ADR-0097](../adr/0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)に従う: `routing-admin`はPlatformに置き、Projectの`cluster_id`に対応するワークロードクラスタのapiserverへCRDを書く（「Projectからクラスタを引く処理」の共通関数を経由する）。`routing-controller`は各ワークロードクラスタに1リリースずつ置く。

## 3. データモデル

### 3.1 Postgres: `custom_domains`

ドメインの**請求**と検証状態の正。クラスタ横断の一意性をここで強制する。

| 列 | 型 | 説明 |
|---|---|---|
| `id` | uuid PK | `custom_domain_id` |
| `project_id` / `environment_id` | uuid | 所有者。Applicationの存在確認はRPC時にApplication CRDで行う |
| `target_kind` / `target_id` | text | 参照先。`Application`（`app-xxxxxxxxxx`）または`Function`（`fn-xxxxxxxxxx`）のCRD名（UUIDではない）。ホスト名の一意性は参照先の種類に依存しない |
| `cluster_id` | text | 作成時に`project.cluster_id`から確定（以後不変） |
| `hostname` | text | 小文字・punycode正規化済み。ADR-0104 5.の予約検査を通ったもの |
| `verification_token` | text | 256bit乱数のbase32。TXTの値に使う。ドメインごとに固有 |
| `state` | text | `PENDING_DNS`/`PROVISIONING`/`ACTIVE`/`DNS_MISCONFIGURED`/`FAILED`/`EXPIRED`/`RELEASED`/`DELETING` |
| `last_check` | jsonb | 直近の検査結果（`txt_ok`、`target_ok`、`caa_warning`、観測したアドレス、`checked_at`）。UIに表示する |
| `next_check_at` | timestamptz | 検証ワーカーのスケジュール |
| `failure_reason` | text | `FAILED`/`EXPIRED`の理由 |
| `created_at` / `verified_at` / `deleted_at` | timestamptz | |

- **一意性**: `UNIQUE (hostname) WHERE state IN ('PROVISIONING','ACTIVE','DNS_MISCONFIGURED','FAILED','DELETING')`の部分一意インデックス。`PENDING_DNS`は予約にならない（ADR-0104 4.）
- 検証ワーカーは`next_check_at <= now()`の行を`SELECT ... FOR UPDATE SKIP LOCKED`で取るため、`routing-admin`を複数レプリカにしてもよい
- マイグレーションは新規のスキーマ（`db/migrations/`）。既存テーブルは変えない

### 3.2 `CustomDomain` CRD（Namespace-scoped、`env-<environment_id>`）

`paas.dev/v1beta1`グループ。ownerReferenceは対象のApplication。

```yaml
apiVersion: paas.dev/v1beta1
kind: CustomDomain
metadata:
  name: cd-<custom_domain_id>
  namespace: env-<environment_id>
  labels: {paas.dev/project-id: <project_id>}
spec:
  projectID: string
  hostname: string              # 検証済み・正規化済み
  targetRef:                    # 同じNamespaceのApplicationまたはFunction
    kind: Application | Function
    name: string
status:
  observedGeneration: int
  conditions:                   # RouteReady, CertificateReady
  certificate: {notAfter: timestamp, issuedAt: timestamp}
```

- CRDには**検証済みのものだけ**を書く。未検証のclaimはPostgresにしかない
- `spec`はCEL検証で`hostname`のイミュータブル化、`hostname`の文字種制限（`[a-z0-9.-]`）を行う（Traefikの`Host(...)`ルールへの埋め込み前の二重防御）

### 3.3 `Application.status.route`（Orchestratorが公開）

`{kind: Service|TraefikService, name, port}`。`ensureIngressRoute`が使うバックエンドと同じ値を書く。`routing-controller`はこれを読んで`IngressRoute`を作る。`kind: worker`には存在しない（`CustomDomain`の作成時に`worker`を拒否する）。

## 4. 検証と状態遷移

詳細は[ADR-0104](../adr/0104-custom-domain-ownership-by-txt-token-and-routing-target-dns-check.md)。要点:

1. **作成**: ホスト名を正規化・検査し、`PENDING_DNS`で行を作る。応答に「設定すべきDNSレコード」を含める。
   - `TXT  _minerva-challenge.<hostname>  minerva-verification=<token>`
   - サブドメイン: `CNAME  <hostname>  <Application.status.hostname>`
   - apex: クラスタの受け口のアドレスへの`A`（またはALIAS/ANAME）。アドレスは探針ホスト名`routing-probe.<apps-base-domain>`の解決結果から導く
2. **検証**: ワーカーがTXTとルーティング先を検査する。両方通ったら、トランザクション内でclaimの競合を処理し（引き継ぎ規則、ADR-0104 4.）、`PROVISIONING`にして`CustomDomain` CRDを作る。
3. **実体化**: `routing-controller`が`Certificate`と`IngressRoute`を作る。HTTP-01が通れば`CertificateReady`、`status.route`が揃えば`RouteReady`。両方Trueで`routing-admin`が`ACTIVE`に進める（`Get/List`時にCRDの`status`を読んで反映し、掃除ワーカーでも定期同期する）。
4. **維持**: 24時間ごとにTXTとルーティング先を再検査する。外れても経路は維持して`DNS_MISCONFIGURED`にする。
5. **削除**: `DeleteCustomDomain`で`DELETING`にし、CRDを削除する。CRDが消えたら行を`RELEASED`にする。

DNS問い合わせは、設定したリゾルバ（`ROUTING_DNS_RESOLVERS`）に対して、タイムアウト5秒・CNAME追跡の深さ8で行う。CAAは警告のみ。

## 5. `routing-controller`のreconcile

1. `CustomDomain`が削除中なら何もしない（`Certificate`・`IngressRoute`は`CustomDomain`の子、TLS Secretはcert-managerの`--enable-certificate-owner-ref`で`Certificate`の子なので、GCが消す。routing-adminが前景削除するので、子が消えるまで`CustomDomain`＝ホスト名のclaimが残る。routing-controllerにdelete権限は不要）
2. 参照先（`Application`または`Function`）を取得。存在しない/`status.route`が未設定なら、既存の`IngressRoute`を削除して（証明書は残す。Functionが認証フック未設定でfail closedに取り下げた経路を素通りさせない）`RouteReady=False`（reason: `TargetNotReady`）で再キュー
3. `Certificate`をserver-side applyで作る（Issuer: `custom-domains-acme-http01`、`dnsNames: [hostname]`、`secretName: cd-<id>-tls`）
4. `Certificate`が`Ready`になってから`IngressRoute`を作る（`entryPoints: [apps]`、`Host(...)`、`services`と`middlewares`（解釈せずそのまま列挙）は`status.route`、`tls.secretName`）。**証明書が無い間はルートを作らない**ことで、既定のワイルドカード証明書を自分のドメインのSNIに誤って提示するのを避ける
5. `status`を更新（条件、`notAfter`）。Notificationの発行失敗・失効間近は、Notification Serviceの既存recorder経由で送る（[notification-service-design.md](./notification-service-design.md)）

reconcileは冪等で、Orchestratorの`ensure`系（`desiredHash`による差分適用）と同じ作法を使う。

## 6. 認可

| 権限 | 内容 |
|---|---|
| `routing.customdomains.create` | `CreateCustomDomain`、`VerifyCustomDomain` |
| `routing.customdomains.read` | `GetCustomDomain` |
| `routing.customdomains.read` | `ListCustomDomains` |
| `routing.customdomains.update` | `UpdateCustomDomain`（`labels`だけ） |
| `routing.customdomains.delete` | `DeleteCustomDomain` |

- スコープはProject（Applicationは`application_id`をリソースの識別子に使う）。権限の登録は`DescribeCatalog`（[ADR-0029](../adr/0029-permission-tier-and-pull-based-catalog-registration.md)）、組み込みロールは既存のサービスと同じ分け（`admin`が全部、`viewer`が`get`/`list`）
- `OPT_IN`、`depends_on: [application]`、`handles_project_deletion: true`。有効化されていないProjectの権限は実効権限から落ちる（[ADR-0100](../adr/0100-service-enablement-masks-effective-permissions-with-distinct-deny-reason.md)）
- `pkg/authz`のclientを使う。呼び出し側は全RPCで`CheckPermission`を先に通す（Project ServiceやIAM Adminの過去の「認可チェック皆無」を繰り返さないため、**RED第一テストとして認可ガードの欠如を検出するテストを書く**）
- 運営向け（Operator）: **v1に含める**（2026-10-09決定）。`RoutingPlatformAdminService`に、cross-projectの`ListCustomDomains`（ホスト名・Project・状態で検索）と`ForceReleaseCustomDomain`（悪用対応: CRDを削除し行を`RELEASED`、理由必須）を置く。テナントRPCは変えず、`RequireOperatorOrTrustedSystemService`ガードの別RPCにする（ADR-0029。Operator Console は人間の Operator として、CLI はサービスアカウントでも呼べる）。強制解放は監査イベント（`custom_domain.force_released`、理由つき）を残し、対象Projectのadminに通知する。解放後に同じホスト名を同じProjectが再請求するのは通常のフローで可能だが、運営が理由つきで`blocked_hostnames`に登録した名前は請求を拒否する（ADR-0104 5.の予約検査に合流）

## 7. API（`paas.routing.v1.RoutingService`）

| RPC | 概要 |
|---|---|
| `CreateCustomDomain(project_id, environment_id, application_id \| function_id, hostname, labels)` | 検査→`PENDING_DNS`で作成。応答に`verification`（設定すべきレコード）と`dns_instructions`。`labels`は予約キー`paas.dev/managed-by`だけ（[ADR-0130](../adr/0130-declarative-apply-with-names-field-mask-updates-and-etag.md)決定16） |
| `GetCustomDomain` / `ListCustomDomains` | 状態、`last_check`、CRD由来の証明書情報（`not_after`）をマージして返す。`ListCustomDomains`はProject/Environment/Application/Functionで絞り込めて、ページング必須 |
| `VerifyCustomDomain` | 即時再検査。Projectごとにレート制限（毎分N回、暫定10） |
| `UpdateCustomDomain` | `update_mask`は`labels`だけ。ホスト名と参照先は作成後に変えられない。`etag`は持たない（検証ループの行を変えず、最後の書き込みが勝つ） |
| `DeleteCustomDomain` | 即時に配信停止（CRD削除）。論理削除の猶予は設けない |

- Projectあたりのドメイン数は上限あり（既定20、暫定）。`project_quotas`（ADR-0097）に`custom_domains`のキーを足し、`CreateCustomDomain`で予約する
- 同一参照先（Application/Function）あたりの上限は10（暫定）

## 8. 横断的関心事

- **Traefik**: テナントトラフィックは`apps` entryPointのまま（ForwardAuthなし、共通のレート制限・ボディ上限が掛かる、ADR-0080 3.）。管理APIは`routing-admin`向けのrouterを追加（`storage-platform-routers.yml`を雛形にする）。80番entryPoint（`web`）とHTTP-01 solver用の`kubernetesIngress` providerを追加（ADR-0105 1.）
- **監査ログ**: `custom_domain.created/verified/activated/deleted/taken_over/verification_expired`。引き継ぎは両Projectに記録する。`pkg/auditlog`の既存recorderパターンで`routing-admin`から送る
- **通知**: 発行失敗、更新失敗、失効14日前、`DNS_MISCONFIGURED`への遷移（Projectのadminに）
- **メトリクス**: 検証の結果別カウンタ、検証レイテンシ、状態別のドメイン数、証明書の失効までの秒数（cert-managerの`certmanager_certificate_expiration_timestamp_seconds`を再利用）、ACME失敗数。OTelの既存規約（[observability-design.md](./observability-design.md)）
- **Project削除**: `OnProjectDeleted`で当該Projectの行を`DELETING`にしてCRDを削除する。冪等で、再実行がポーリング（ADR-0074/0075）
- **掃除ワーカー**: `PROVISIONING`/`ACTIVE`の行でCRDが`NotFound`かつApplicationが存在しないものを解放する（ADR-0103 Risks）。`PENDING_DNS`が7日を超えたら`EXPIRED`
- **セキュリティ**: ホスト名の厳格な検査（文字種・予約）、トークンは定数時間比較、検証用DNS問い合わせは固定のリゾルバとタイムアウト、検査結果にDNS応答の生データを返さない（他人のゾーン情報の漏洩を避ける）、`Secret`（秘密鍵）はテナントのPodから読めないNamespace RBACのまま

## 9. 未決定・要検討事項

- ~~スパイクS1・S2・S3とACMEレート制限~~: 2026-10-10に実施済み。結果は[routing-service-spike-plan.md](../spikes/routing-service-spike-plan.md)。
  - **S1**: HTTP-01は成立する（DNS-01へのフォールバックは不要）。ただしTraefikとcert-managerに4点の変更が必須（80番のリダイレクトをルーターレベルの最低優先度に、`acme-solver`の`IngressClass`、solver Ingressの`router.entrypoints`注釈、cert-managerの`--acme-http01-solver-runtime-class-name=gvisor`）。ADR-0105 Decision 1に反映
  - **S2**: カナリア中でも、ドメイン別`IngressRoute`が同じ`TraefikService`を共有して問題ない（重み付けも5xxでのロールバックも両ホストで同じ）
  - **S3**: 800ドメインまで劣化なし。1ドメインあたりetcd約23KB（5オブジェクト）、メモリ約0.3MiB、ルート反映は2秒以内でルート数に依存しない。Environment Namespaceの`ResourceQuota`の`services`を消費するため要対応
  - **ACMEレート制限**: 最初の天井は新規オーダー300件/3時間（アカウント）。運用開始前に緩和を申請する。重複証明書は5件/7日（緩和不可）なので、削除→再追加の繰り返しに注意。Projectあたり20・Applicationあたり10の暫定上限は維持してよい。複数CA化は先送り
- **実在のLet's Encryptでの確認**: Pebbleでは、公開DNS→公開LBのヘアピン経路（cert-managerの自己チェック）と証明書の更新を確認できていない。ステージングで確認する
- **アドレスの案内**: クラスタごとの受け口のアドレスが固定でない環境（クラウドLBがホスト名のみ）では、apexのAレコード案内が成立しない。`routing-probe`の解決結果を案内値に使う前提でよいか、実環境で確認する
- ~~ブロックリストの粒度~~: 完全一致のみで確定（2026-10-09）
- **IPv6**: 探針ホスト名にAAAAがある環境での比較規則（A/AAAA両方の部分集合）
- **`Application.status.route`の追加**はOrchestratorの小変更。`ApplicationReconciler`のカナリア/非カナリア両方で書く

## 10. リポジトリ構成への追加

```
cmd/
  routing-admin/
  routing-controller/
services/routing/                 # admin（gRPC・検証・掃除）とcontroller（reconcile）
proto/paas/routing/v1/routing.proto
apis/paas/v1beta1/customdomain_types.go
db/migrations/                    # custom_domains
db/repo/                          # routingrepo（既存のrepoの置き方に合わせる）
deploy/
  cert-manager/custom-domains-clusterissuer.yaml
  traefik/routing-platform-routers.yml     # 管理APIのrouter
  traefik/apps/                            # web(80)・kubernetesIngress provider の追加
  helm/routing/                            # routing-admin（Platform）/ routing-controller（ワークロード）
```

## 11. 他サービスとの関係

| 相手 | 関係 |
|---|---|
| Orchestrator | `Application.status.route`・`Function.status.route`の公開（Functionはmiddlewareの並び付き）。`IngressRoute`は別々（Orchestrator=既定ホスト名、Routing=カスタムドメイン） |
| Application Service / Function | `application_id`の存在確認と`kind: web`の確認、`function_id`の存在確認（`status.hostname`が決まっていること） |
| Project Service | `cluster_id`の解決、`OnProjectDeleted`のフック、`project_quotas`の予約、サービス有効化 |
| IAM | 権限・ロールの`DescribeCatalog`登録、`CheckPermission` |
| Audit / Notification | 監査イベントと通知の送信側 |
| Workload Observability | 本サービスのPodのログ・メトリクスは通常のPlatformの観測経路 |
| Web Console / CLI / SDK / MCP | ApplicationのDomainsタブ、`minerva domains ...`、SDK、MCPツール |
