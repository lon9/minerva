# Routing Service 実装 TODOリスト

[routing-service-design.md](../design/routing-service-design.md)を実装可能な単位に分解したもの。各フェーズがそれ自体でRED→GREEN→REFACTORを回せる単位にしてある。**`feat/routing-service`ブランチで実装中。Phase 0〜4は実装済み、Phase 5は一部のみ実装済み（各Phaseのチェックを参照）。2026-10-10にPhase S（実機スパイク）を完了**（設計とADR-0103〜0105はproposedのまま）。

共通の基盤（controller-runtime・envtest・`controller-gen`・`buf generate`の配線）は[application-execution-implementation-todo.md](./application-execution-implementation-todo.md) Phase 0で整備済み。テストの階層（pkg単体・db統合・envtest・e2e）とDockerの注意は[AGENTS.md](../../AGENTS.md)に従う。

## 前提: 着手前に決めること

- [x] サービス構成: `routing-admin`（Platform、Postgres）＋`routing-controller`（ワークロードクラスタ、CRD）（[ADR-0103](../adr/0103-routing-service-claims-in-postgres-realization-via-customdomain-crd.md)）
- [x] 所有権検証・ルーティング先検査・claimの引き継ぎ規則（[ADR-0104](../adr/0104-custom-domain-ownership-by-txt-token-and-routing-target-dns-check.md)）
- [x] 証明書の方式（ドメインごとのcert-manager HTTP-01）とv1の対象外（[ADR-0105](../adr/0105-custom-domain-tls-per-domain-cert-manager-http01.md)）
- [x] 3本のADRを`accepted`にする（2026-10-12、スパイクS1〜S3の結果を踏まえて）
- [x] Projectあたり/Applicationあたりのドメイン数上限、`VerifyCustomDomain`のレート、の具体値（2026-10-12確定: 20 / 10 / 毎分10。スパイクS3・ACMEレート制限の確認で維持してよいと結論済み。`services/routing/service.go`の既定値と一致、変更は設定で可能）
- [x] 運営向けの強制解放（`RoutingPlatformAdminService`）はv1に入れる（2026-10-09決定）
- [x] `blocked_hostnames`の粒度: 完全一致のみ（2026-10-09。サフィックス遮断が必要になったら足す）

## OCI の 3 クラスタ環境での確認（2026-11-28）

下の Phase S の「実在の Let's Encrypt」の未チェック項目に当たる。詳細は [検証の TODO](./multicluster-cloud-test-env-implementation-todo.md) の「Phase 5 の記録」。

- **確認できた:** サブドメインのカスタムドメインを、公開 DNS、Let's Encrypt の **staging**、HTTP-01 で発行（w1、LB なし）。Application と Function の両方で、`IAM` モードのまま発行され、HTTPS はトークンありで 200、なしで 401。`Issuing` を付けた更新でシリアルが変わった。
- **確認できなかった:** 本番の Let's Encrypt でのカスタムドメイン。更新時に HTTP-01 が実行されたか（約7秒で終わったので、認可の再利用の可能性が高い）。apex。w2。

## Phase S: 実機スパイク（実装前）

2026-10-10に全項目を実施。結果は[routing-service-spike-plan.md](../spikes/routing-service-spike-plan.md)、再現手順は[scripts/spike/routing/](../../scripts/spike/routing)。DNS-01へのフォールバックは不要。ただしS1で4点の変更が必須と判明し、Phase 5に反映した。

- [x] **S1**: kind＋Traefik＋cert-manager（Pebble）でHTTP-01が成立する。成立した。ただし必須の変更が4点（cert-managerの`--acme-http01-solver-runtime-class-name=gvisor`、80番のリダイレクトをルーターレベルの低優先度に、`acme-solver`のIngressClassリソース、solver Ingressの`router.entrypoints: appshttp`注釈）
- [x] **S2**: Flaggerのカナリア中に、ドメイン別`IngressRoute`が同じ`TraefikService`を指してもカナリアの重み付けが正しく効く。問題なし（昇格・5xxでのロールバックとも両ホストで同じ挙動）
- [x] **S3**: 規模の実測。800ドメインまで劣化なし。1ドメインあたりetcd約23KB（5オブジェクト）、メモリはcert-manager約0.14MiB・Traefik約0.13MiB、ルート反映は0.2〜1.9秒でルート数に依存しない。Environment Namespaceのquota（`services`）を消費する点が要対応
- [x] ACMEレート制限の現行値の確認: 最初の天井は新規オーダー300件/3時間（アカウント）。運用開始前に緩和を申請する。複数CA化は先送り
- [x] 結果を`docs/`に記録（`routing-service-spike-plan.md`）
- [ ] 実在のLet's Encrypt（ステージング）での確認: 公開DNS→公開LBのヘアピン（cert-managerの自己チェック）、証明書の更新。Pebbleでは確認できていない **追記（2026-11-28、OCIの3クラスタ）:** サブドメインを staging の HTTP-01 で発行した（w1。LB が無いので、公開LBではなくノード自身の公開IPへの折り返し）。更新でシリアルが変わったが、更新時に HTTP-01 が実行されたかは未確認。下の「OCI の 3 クラスタ環境での確認」を参照。（2026-12-09: OCI のアカウント停止により [Vultr 版](./vultr-multicluster-test-env-implementation-todo.md)で確認する）

## Phase 0: proto・CRD型・マイグレーション

- [x] `proto/paas/routing/v1/routing.proto`（`RoutingService`: Create/Get/List/Verify/Delete）。`buf lint`・`buf generate`
- [x] `CustomDomain` CRD型（`apis/paas/v1beta1/customdomain_types.go`、CEL: hostname不変・文字種制限）、`make generate-crds`
- [x] `Application.status.route`の型追加（`{kind, name, port}`）、`make generate-crds`
- [x] `custom_domains`のマイグレーションと部分一意インデックス（`db/migrations/`）。リポジトリ層`db/repo`の置き方に合わせ、`db/dbtest`で統合テスト

## Phase 1: ドメイン検査とclaim（`routing-admin`のコア、CRDなし）

実装メモ（2026-10-09）: `services/routing`（hostname/token/state/check/verifier/dns_resolver）と`db/routingrepo`。DNSは`miekg/dns`（CAA取得とCNAME深さ8を自前で扱うため。標準の`net.Resolver`はCAA非対応）。claim競合は`Provision`（1トランザクション、`ErrHostnameHeld`/`ErrHolderChanged`）。`PROVISIONING`のままCRD書き込みに失敗した行は検証ワーカーでは再試行されない（`LeaseDue`の対象外）ため、Phase 3の同期ワーカーで`Realize`を再適用する。`Application.status.route`は型のみで、Orchestratorが書くのはPhase 3。

純粋関数・リポジトリ中心。DockerがなければRepoテストはコンパイル検証のみにする旨を記録。

- [x] ホスト名の正規化・検査（`pkg/`または`services/routing`内）: 小文字化、punycode、ワイルドカード/IPリテラル/公開サフィックス/予約ドメイン/`apps`ドメイン配下/長さ/文字種の拒否（表駆動テスト）
- [x] トークンの生成（256bit・base32）と、DNS検査（TXT一致、ルーティング先の部分集合判定、CAA警告）。DNSリゾルバはインターフェース化してフェイクでテスト。CNAME深さ上限・タイムアウト
- [x] 状態遷移の純粋関数（`PENDING_DNS`→`PROVISIONING`→`ACTIVE`…、バックオフスケジュール、7日で`EXPIRED`）
- [x] claim競合の処理（ADR-0104 4.）: 保持者のTXTが両方ある→拒否、無い→引き継ぎ（`RELEASED`）。トランザクションと並行テスト
- [x] 検証ワーカー（`FOR UPDATE SKIP LOCKED`、複数レプリカ想定のテスト）

## Phase 2: `routing-admin`のgRPC（認可つき）

実装メモ（2026-10-09）: `services/routing`に`Server`（Connectハンドラ、`connect_server.go`）と`Service`（`service.go`、ストア/Application参照/クラスタ解決/証明書参照/ブロックリストはインターフェース）。`Service`は未配線で、`ApplicationDirectory`・`ClusterResolver`・`CertificateReader`・`Realizer`の実体（k8s/Project Service側）は`cmd/routing-admin`の作業で作る。`Verify`は結果を記録するだけで`PROVISIONING`への昇格は検証ワーカーが行う。`custom_domains.application_id`は`app-xxxxxxxxxx`形式のためUUID型からTEXT型に修正した。Listは`DNSRecords`を含めない（`Get`が返す）。Auditは未配線（Phase 7）。

- [x] **RED第一**: 全RPCに`CheckPermission`ガードが無いと失敗するテスト（Project/IAM Adminの過去事例の再発防止）
- [x] `CreateCustomDomain`（`kind: web`のみ、Application存在確認、`cluster_id`の解決、`dns_instructions`の組み立て）。クォータは`project_quotas`の`custom_domains`キー未追加のため、当面は`CountLive`によるProject20/Application10の上限（`Service.MaxPer*`）
- [x] `GetCustomDomain`/`ListCustomDomains`（ページング）/`VerifyCustomDomain`（Projectごとのレート制限）/`DeleteCustomDomain`
- [x] `ServiceOperatorService`: `DescribeCatalog`（権限・`OPT_IN`・`depends_on: [application]`・`handles_project_deletion`）、`OnProjectDeleted`（冪等・ポーリング兼用。`Service.PurgeProject`が全生存ドメインを解放）。`services/routing/service_operator_server.go`
- [x] `cmd/routing-admin`（既定ポート :8111 テナント / :8112 内部=ServiceOperator+PlatformAdmin。設定: `PLATFORM_APPS_BASE_DOMAIN`、`ROUTING_DNS_RESOLVERS`、`ROUTING_RESERVED_DOMAINS`、`ROUTING_ISSUER_ALLOWED_CAA`、`ROUTING_ADMIN_*`）。検証ワーカー（`Verifier.Run`）を同一プロセスで起動。監査/通知recorderは未配線（Phase 5）。Makefile/Procfile/dev配線はPhase 7
- [x] `RoutingPlatformAdminService`（`RequireOperatorOrTrustedSystemService`ガード（人間のOperator Consoleが403になる不具合を修正）、`services/routing/platform_{service,server}.go`）: cross-project `ListAllCustomDomains`、`ForceReleaseCustomDomain`（理由必須・CRD削除・`RELEASED`、解放済みは最初の理由を保持）、`BlockHostname`/`UnblockHostname`/`ListBlockedHostnames`（`blocked_hostnames`テーブル、請求時は`Service.Blocklist`で拒否）。`blocked_hostnames`は**完全一致のみ**で確定。強制解放の監査・通知はPhase 5。`cmd/routing-admin`への配線は未
- [x] 検証通過時の`CustomDomain` CRD作成（`KubeRealizer`。名前は`cd-<claim id>`、Namespaceは`env-<environment id>`。`KubeApplicationDirectory`/`KubeCertificateReader`/`ProjectClusterResolver`も同時に実装。envtestでのCRD検証は未実施でfake clientのみ）

## Phase 3: `Application.status.route`と`routing-controller`

- [x] Orchestrator: `ApplicationReconciler`が`status.route`を書く（canary/非canary両方）。既存テストの更新
- [x] `routing-controller`のreconciler（envtest）: `Certificate`の作成・差分更新（server-side applyではなくGet→Update。cert-manager側が足すフィールドは許容）、`Ready`後に`IngressRoute`を作る、`Application`未準備時の再キュー、削除はownerReference＋前景削除でGCに任せる（finalizerなし。2026-10-12に変更、routing-controllerのdelete/Secret権限を撤廃、cert-managerに`enableCertificateOwnerRef`。実クラスタe2eで確認）
- [x] `status`の反映（`RouteReady`/`CertificateReady`/`notAfter`）、`routing-admin`側の`ACTIVE`同期（定期同期`Syncer`のみ実装。`Get/List`時のマージは未実装: 最大`ROUTING_ADMIN_SYNC_INTERVAL`（既定30s）遅れて`ACTIVE`になる）
- [x] 掃除ワーカー（CRD `NotFound`＋Application不在の解放、`PENDING_DNS`の失効）
- [x] RBAC（`deploy/helm/workload-rbac`）: `routing-controller`は`CustomDomain`/`Certificate`/`IngressRoute`/`Secret`（自分のもの）だけ。`rbac_test.go`に追加

## Phase 4: 結合・e2e

実装メモ（2026-10-10）: `e2e/devcluster/custom_domain_*_test.go`（`go test ./e2e/devcluster/ -run CustomDomain`）。前提は`make dev-cluster-up`＋`make dev-cluster-up FEATURES=routing`（`deploy/dev/cluster/routing.sh`: Pebble、`*.custom-e2e.test`をTraefikへ向けるCoreDNSの書き換え、Pebbleを向く`custom-domains-acme-http01`）で、無ければskip。**偽物はDNS（所有者のTXT/CNAME）だけ**: `routing.Service`・`Verifier`・`Syncer`・`KubeRealizer`は実Postgres（`db/routing/dbtest`）と実クラスタに繋ぎ、`cmd/routing-controller`は`go build`したバイナリを`deploy/helm/workload-rbac/templates/routing.yaml`のServiceAccount権限で起動する（RBACの不足もここで落ちる）。Applicationは本物の`ApplicationReconciler`で立ち上げるので、`status.route`と既定ホスト名のIngressRouteもOrchestratorが作ったもの。HTTPSはTraefikのPodへport-forwardし、SNIとHostにカスタムドメインを載せて到達を確認（発行者がPebbleかも検査）。

- [x] kind＋Traefik＋cert-manager（Pebble）での`e2e/`: ドメイン作成→TXT/CNAME設定（フェイクDNS）→`ACTIVE`→HTTPSでApplicationに到達→削除で到達不能（`TestCustomDomain_ServesHTTPSWithAnIssuedCertificateUntilDeleted`。80番のHTTPSリダイレクト、削除後にCRDが消えることも確認）
- [x] 引き継ぎのe2e（前保持者のTXT消失→別Projectが引き継ぎ）（`TestCustomDomain_TakesOverAHostnameWhenTheHoldersOwnershipRecordDisappears`。両者のTXTが揃う間は保持者が配信し続け、保持者のTXTが消えると請求側が`ACTIVE`になって配信とクラスタ上の実体（CRD）が移り、前保持者は`RELEASED`）
- [x] Project削除の1本通し（`OnProjectDeleted`→行解放→CRD削除）（`TestCustomDomain_ProjectDeletionReleasesItsHostnamesOnly`。`OnProjectDeleted`が委譲する`Service.PurgeProject`を直接呼ぶ（RPCラッパーはcaller検証つきで単体テスト済み）。削除したProjectのホスト名だけが`RELEASED`・CRD削除・到達不能になり、別Projectのドメインは`ACTIVE`のまま配信し続ける）
- [x] 既定ホスト名がカスタムドメイン追加後も有効なことの確認（1本目のテストで、追加後・削除後の両方で既定ホスト名が配信され、プラットフォームの証明書（Pebbleでない）で応答することを確認）

実クラスタ検証の結果:
- **RED確認**: cert-managerの`--acme-http01-solver-runtime-class-name=gvisor`を外すと1本目が落ちる（`ACTIVE`にならない）。失敗時は`Challenge`の`status.reason`（`require-gvisor-runtimeclass`のadmission拒否）まで出力する（`waitState`のタイムアウト診断）ので、スパイクS1の必須変更の回帰はe2eで検出できる。
- **`dev-cluster-up`のギャップ**: `up.sh`のcert-managerが`deploy/cluster/cert-manager/values.yaml`を使っておらず、solverのgVisorフラグが開発クラスタに入っていなかった。`-f`で渡すよう修正。
- 後始末: （2026-10-12にfinalizerをやめた）`drainCustomDomains`はCRDを消してGCを待つだけ。前景削除中のCRDが残ってもNamespaceのTerminatingを招かないよう、念のため残ったfinalizerを剥がす。
- Pebbleの罠: Pebbleのアカウントはインメモリなので、Podやノードが再起動する（Docker/WSL2の再起動など）と、ClusterIssuerが保持する古いアカウントURIが無効になり、すべての注文が`400 malformed: Key ID (kid) in JWS header missing expected URL prefix`で`errored`になる（`Certificate`が`ACTIVE`にならずe2eが落ちる）。`kubectl delete clusterissuer custom-domains-acme-http01 && kubectl -n cert-manager delete secret custom-domains-acme-account-key`のあと`make dev-cluster-up FEATURES=routing`を再実行すると新しいアカウントで直る（開発用のPebble専用で、本番のissuerには関係しない）。
- 非rootの罠: Orchestratorは`runAsNonRoot`を強制するため、busyboxのようなrootイメージのApplicationは`CreateContainerConfigError`になる（nginx-unprivilegedを使う）。
- 未検証: 実在のLet's Encrypt（Phase Sの未チェック項目のまま）、証明書の更新、`FAILED`への遷移（Phase 5の未実装項目）、複数レプリカのrouting-admin。

## Phase 5: 監査・通知・メトリクス・Traefik

- [x] 監査イベント（`custom_domain.*`、引き継ぎは両Project、`force_released`は理由つき）の送信
  - 実装済み（2026-10-09）: テナントAPIの`create`/`delete`と、PlatformAdminの`force_release`（理由つき、所有Project）・`block`/`unblock`（内部Project）を`services/routing/audit.go`で記録。`ROUTING_ADMIN_AUDIT_WRITER_ADDR`未設定なら無効。システムイベントも実装済み（2026-10-12）: `Syncer`の`ACTIVE`化は`routing.custom_domain.activate`、`Verifier`の引き継ぎは請求側Projectに`take_over`・前保持者Projectに`taken_over`。呼び出し元が無いので、アクターは`service_account`型・ID `routing-admin`（`SystemActorID`）で記録する（監査ログに専用のsystem型は無く、protoは変えない）。`TransitionState`が実際に遷移させたときだけ記録するので複数レプリカでも1回
- [x] 通知（発行失敗・更新失敗・失効14日前・`DNS_MISCONFIGURED`・強制解放）
  - 実装済み（2026-10-10）: `custom_domain.dns_misconfigured`（検証ワーカーが`ACTIVE`→`DNS_MISCONFIGURED`に動かしたとき1回だけ）と`custom_domain.force_released`（運営の理由は載せない。監査ログにだけ残す）。いずれも`PROJECT`スコープ・`WARNING`。`ROUTING_ADMIN_NOTIFICATION_WORKER_ADDR`未設定なら無効。`services/routing/notification.go`
  - 実装済み（2026-10-12）: 発行失敗。`PROVISIONING`が`ProvisioningTimeout`（1時間、`VerifiedAt`起点）を超えて`Ready`にならなければ`Syncer`が`FAILED`へ遷移（理由はCRDの`CertificateReady=False`のメッセージ、無ければ定型文）し、`custom_domain.failed`を遷移した1回だけ通知。`FAILED`も同期を続けるので、cert-managerの再試行が成功すれば`ACTIVE`に戻る。`Sweep`の対象にも`FAILED`を追加。
  - 実装済み（2026-10-12）: 更新失敗と失効14日前は`custom_domain.certificate_expiring`の1種類に統合（cert-managerは失効約30日前から更新を再試行するので、14日前でも失効が近いこと自体が更新失敗の証拠）。`Syncer.NoticeOnce`（sweepの周期=10分）がACTIVEの`status.certificate.notAfter`を読み、`custom_domains.expiry_notified_for`（証明書のnotAfter）で1証明書1回に絞る。更新されてnotAfterが変われば再度対象になる。
  - 以下は設計当時の記述（解決済み）: `FAILED`へ遷移させる処理自体がまだ無く（`Syncer`は`PROVISIONING`→`ACTIVE`だけ）、`ACTIVE`のドメインの`CustomDomain.status.certificate`は誰も読んでいない。cert-managerが再試行し続ける失敗を`FAILED`とみなす基準（`Issuing`条件の理由か、経過時間か）と、失効14日前の通知を1回に絞る記録場所（行に列を足すか、CRDのannotation）を決めてから足す。それまで発行が止まっても`RoutingDomainsStuckProvisioning`アラートが運営に出る
- [x] メトリクス（検証結果、状態別ドメイン数、ACME失敗）とアラートルール（2026-10-10: `services/routing/metrics.go`・`otel_metrics.go`の`minerva.routing.verifications{result}`・`verification.duration`・`domains{state}`、`CustomDomainRepository.CountByState`。ACME失敗と失効秒数はcert-managerの既存メトリクスを再利用。`deploy/helm/prometheus/rules/routing-alerts.yml`（promtoolテスト付き）とscrape job（routing-admin・cert-manager）。`for: 1h`で見るべきところを`min_over_time`にすると、データが1時間分無い間も誤発火する点に注意）
- [x] Traefik: 管理API用のrouter（2026-10-10: `routers.yml`に`RoutingService`、`service-operator-routers.yml`に`routing-operator`のHostルーター、`routing-platform-routers.yml`に`RoutingPlatformAdminService`。localコピーと`routing_routers_test.go`、chartの`operatorServices`に`routing`）、80番entryPoint、`kubernetesIngress` provider（`acme-solver`限定）、`custom-domains-clusterissuer.yaml`
  - スパイクS1で必須と判明した4点（[spike-plan](../spikes/routing-service-spike-plan.md)）は反映済み（2026-10-10）: (1) `appshttp`のentryPointレベルのリダイレクトを外し、`priority: 1`の`HostRegexp(.+)`ルーター＋`redirectScheme`に置換（`deploy/dev/traefik/apps/http-redirect.yaml`とchartの`templates/apps.yaml`。ADR-0080 2.も更新）。(2) `kubernetesIngress.ingressClass=acme-solver`と`IngressClass`リソース（chart・`apps/acme-solver-ingressclass.yaml`）。(3) `deploy/cluster/cert-manager/custom-domains-clusterissuer.yaml`（`ingressTemplate`の`router.entrypoints: appshttp`、`serviceType: ClusterIP`）。(4) `deploy/cluster/cert-manager/values.yaml`の`--acme-http01-solver-runtime-class-name=gvisor`。実クラスタへの適用はPhase 4/7
  - cert-managerのNamespaceにegress制限を掛ける場合、顧客ドメイン（公開LB）の80番を許す（cert-managerの自己チェック）
- [x] Environment Namespaceの`ResourceQuota`: solver用`Service`と一時Secretが`services`・`secrets`を消費する。既定の`services`を20→40に引き上げた（2026-10-10、`orchestrator.DefaultQuota()`・ADR-0081。`secrets`は100のまま、solver1つにつき一時Secretは1つで足りる）
- [x] `deploy/helm/traefik/dynamic/failclosed_test.go`など既存の経路テストへの追加（`failclosed_test.go`は`middlewares.yml`だけを対象とする汎用テストで追加不要。routing固有の経路は`routing_routers_test.go`で固定）

## Phase 6: CLI・SDK・MCP・Web Console・docs

- [x] `cli/pkg/domain`と`minerva domains add/list/get/verify/delete`（DNSレコードの表示）、`sdk/go`。Operator側（`operator-cli-sdk`）に強制解放・cross-project一覧、Operator Consoleに画面
  - 実装済み（2026-10-10）: `sdk/go/routing`（`paas.Client.Routing`）と`cli/pkg/domain`（`add`/`get`/`verify`は公開すべきTXT・CNAME/Aレコードと直近の検査結果を表示、`-o json|yaml`はリソースのみ）。Operator側も実装済み（2026-10-10）: `sdk/go/routingplatform`（`operator.Client.RoutingPlatform`）と`minerva-operator domains list|force-release|blocklist add|remove|list`（`cli-operator/internal/domains`、`force-release`は理由必須）。Operator Consoleも実装済み（上記Web Console項目参照）
- [x] MCP Adapterへのツール追加（2026-10-10: protoの`paas.mcp.v1.tool`注釈が既にあり、`sdk/go`が`routingv1`を取り込んだことで`routing_*`の5ツールが自動登録される。`make docs`で`mcp/tenant.json`・`operator.json`に反映）
- [x] Web Console: Application詳細の「ドメイン」タブ（設定すべきレコードのコピー、最後の検査結果、状態）（2026-10-10: `web/console/src/features/applications/custom-domains.tsx`。Application一覧の行の「Domains」パネルとして、追加・今すぐ検査・ホスト名入力確認つき削除、`PENDING_DNS`/`DNS_MISCONFIGURED`/`FAILED`のときだけ設定すべきレコード（コピー）と直近の検査結果・CAA警告を表示。`api-client`に`routing`クライアントとviteのproxyを追加。Operator Consoleの画面も実装済み: `web/operator-console/src/features/custom-domains`、`/custom-domains`。全Project横断の一覧（ホスト名・Project・状態で絞り込み、続きの読み込み）、理由必須の強制解放、ブロックリストの追加・解除。`api-client`に`routingPlatform`クライアントとviteの内部entryPoint proxyを追加）
- [x] docs-portalの自動反映確認（2026-10-10: `make docs`で`minerva domains`のCLI・`routing`のSDK・MCPツールの生成物が出ることは確認済み）、[RUNBOOK.md](../guides/RUNBOOK.md)にDNS伝播・証明書失敗・引き継ぎの対応手順を追加（2026-10-12: 「Routing Service (custom domains)」節。`FAILED`遷移と発行失敗通知が未実装な点も明記）

## Phase 7: 運用・本番展開

- [x] Helm（2026-10-12）: `deploy/helm/routing-admin`（Platform、release-adminと同形: DB URLはSecret参照、Hydra、kubeClusters、audit/notification任意）と`deploy/helm/routing-controller`（各ワークロードクラスタ、レプリカ1固定、RBACは`deploy/helm/workload-rbac/templates/routing.yaml`と一致をテスト）。`IMAGE_SERVICES`に追加。`helm template`までの検証で、実クラスタへのインストールは未実施。cert-managerのChart値`enableCertificateOwnerRef`（`deploy/cluster/cert-manager/values.yaml`）が前提
- [ ] ローカルdev（`make dev FEATURES=application`）への配線と`dev-bootstrap`。Pebble＋ローカルDNSで検証できる形にする
  - 実装済み（2026-10-12）: `005-create-routing-database.sql`、`.air/routing-{admin,controller}.toml`、Procfile（opt-in）、`EXEC_PROCS`、`.env.example`、`dev-bootstrap.sh`（:8112のoperatorリスナーが上がっていればServiceAccount発行・登録・`init-catalog`）。**検証済み（2026-10-12）**: 既存ボリュームにroutingのロール/DBを手で作る（RUNBOOK参照）→`.env`に`ROUTING_ADMIN_*`を足す→`routing-admin`単体が実Postgresにマイグレーションして:8111/:8112で待受、`routing-controller`単体がkindクラスタ（`CustomDomain`・`Certificate`のCRD済み）でreconcilerを起動、までを確認。**未検証**: `make dev FEATURES=application`全体と`dev-bootstrap`のServiceAccount発行（`minerva-operator auth login`が要る）。Pebble＋ローカルDNSの手順は[RUNBOOK.md](../guides/RUNBOOK.md)の`make dev-cluster-up FEATURES=routing`の節にあり（`*.custom-e2e.test`をTraefikへ向けるCoreDNS書き換え＋Pebble）、自動検証は`go test ./e2e/devcluster/ -run CustomDomain`。（2026-10-31）`make dev`のrouting-adminからdev-dns（`*.custom-e2e.test`）を引けるようにした: `ROUTING_DNS_RESOLVERS`が`tcp://host:port`を受け付け（`splitResolver`、TCPのみ。`kubectl port-forward`はUDPを運べないため）、Procfileに`dev-dns-forward`（`svc/dev-dns`を:5353へ。`EXEC_PROCS`に追加）、`.env.example`に推奨値`tcp://127.0.0.1:5353,1.1.1.1:53`。**未検証**: 実クラスタでdev-dnsが他の名前にREFUSEDを返して次のリゾルバーへ落ちること、`make dev FEATURES=application`全体、`dev-bootstrap`のSA発行（クラスタ・Operatorログインが要る）
- [x] `control-plane-architecture.md`・`application-execution-design.md`のスコープ表を「実装済み」に更新（2026-10-12。Helmと実Let's Encrypt確認を除く旨を明記）
- [x] Function（FaaS）の`targetRef`一般化（ADR-0064、[ADR-0112](../adr/0112-custom-domain-target-ref-generalization-for-function.md)、2026-10-16）。CRD（`spec.targetRef`）・Postgres（`target_kind`/`target_id`）・proto（`oneof target`）・`WorkloadRoute`（`middlewares`）・routing-controller（Function watch、`route`が`nil`なら`IngressRoute`削除）・Orchestrator`Function.status.route`・CLI（`--function`）/SDK（`DomainFilter`）/MCP/Web・Operator Consoleまで実装。**実機確認は未実施**（IAMモードの`acme-challenge`がForwardAuthに止められないか、`IngressRoute`削除の反映、バージョン切替時の欠落）

## Vultr の窓での確認（2026-12-12）

- 実在の Let's Encrypt（staging と本番）で、公開 DNS から HTTP-01 が通りカスタムドメインが `Active` になった。期限の更新は未確認。
出典は [Vultr の窓の記録](./vultr-multicluster-test-env-implementation-todo.md)（2026-12-12）。
