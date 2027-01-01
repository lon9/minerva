# ADR-0105: カスタムドメインのTLSはドメインごとのcert-manager証明書（HTTP-01）とし、持ち込み証明書・ワイルドカード・TCPはv1の対象外にする

**Date**: 2026-10-09
**Status**: accepted
**Deciders**: lon9, Claude

## Context

既定ホスト名はワイルドカード証明書1枚（DNS-01）でTLSを終端している（[ADR-0080](0080-tenant-default-hostname-and-wildcard-tls-on-dedicated-entrypoint.md)）。カスタムドメインは利用者のドメインなので、ワイルドカードでは覆えず、ホスト名ごとに証明書が要る。制約は次の通り。

- Traefik OSSのACME機能（`certificatesResolvers`）は証明書をファイル（`acme.json`）に保存し、複数レプリカ間で共有できない。Traefikを単一インスタンスに置く現行方針（[ADR-0096](0096-traefik-internal-entrypoint-single-instance-and-cluster-dns-operator-hosts.md)）でも、再起動・差し替え時に証明書の保管が不安定になる
- DNS-01は利用者のDNSへのAPI権限を預かるか、CNAME委譲（`_acme-challenge`をプラットフォーム側のゾーンへ向ける）をさせる必要があり、利用者の手間と運用が増える
- 省リソース優先（証明書の持ち込み・失効管理・秘密鍵の取り扱いを増やしたくない）
- テナントのEnvironment NamespaceはPod Security Standards baselineとValidatingAdmissionPolicyで制約されている（[ADR-0059](0059-environment-crd-for-namespace-bootstrap.md)）

## Decision

### 1. ドメインごとの`Certificate`（cert-manager、HTTP-01）

`routing-controller`が`CustomDomain`ごとに`Certificate`を1つ作る。

- Issuer: 専用の`ClusterIssuer`（`custom-domains-acme-http01`）。既存のワイルドカード用（`apps-acme-dns01`）とは分ける
- Secret（`cd-<domain_id>-tls`）はテナントのEnvironment Namespaceに置く（Traefikの`IngressRoute.tls.secretName`は同一Namespaceの`Secret`だけを参照できるため）。テナントのPodはこのSecretへのRBACを持たない（専用SA、K8s APIへ到達しない）
- 鍵は`rotationPolicy: Always`、更新はcert-managerの既定（有効期間の2/3）に任せる
- HTTP-01のsolverは、cert-managerが作るIngressをTraefikの`kubernetesIngress` providerで受ける。providerは`ingressClass: acme-solver`に限定する。実機スパイクS1（[routing-service-spike-plan.md](../spikes/routing-service-spike-plan.md)、2026-10-10）で成立を確認し、次の4点が必須と分かった
  - **80番のリダイレクトはルーターレベルの最低優先度にする**: `appshttp`のentryPointレベルのリダイレクト（ADR-0080 2.）はルーターより先に効き、チャレンジ経路（`/.well-known/acme-challenge/`）もHTTPSへ飛ばして404になる。entryPointレベルのリダイレクトを外し、`appshttp`上の`priority: 1`の`HostRegexp(.+)`ルーター＋`redirectScheme`ミドルウェアに置き換える。solverのIngressはルール長が優先度になるので必ず勝つ
  - **`acme-solver`の`IngressClass`リソースを作る**（`controller: traefik.io/ingress-controller`）。無いと`spec.ingressClassName`が指す先が無く、Traefikはそのingressを無視する
  - **solverのIngressを`appshttp`だけに紐づける**: Issuerの`ingressTemplate.metadata.annotations`に`traefik.ingress.kubernetes.io/router.entrypoints: appshttp`。無いと`apps`（443）とコントロールプレーンの`web`（8000）にもチャレンジ経路が出る。`serviceType: ClusterIP`にする（既定のNodePortは不要）
  - **solver Podをgvisorで動かす**: Environment Namespaceは`require-gvisor-runtimeclass`（ADR-0081）でgvisorが必須だが、Issuerの`podTemplate`は`runtimeClassName`を設定できない。cert-managerのコントローラーフラグ`--acme-http01-solver-runtime-class-name=gvisor`で全solver Podに付ける。ポリシーの例外ではないので「env-*のPodは全てgVisor」は保たれ、PSS baselineとNetworkPolicyもそのまま通る

### 2. ルートはドメインごとの`IngressRoute`

`cd-<domain_id>`（`entryPoints: [apps]`、`Host(`<hostname>`)`、`tls.secretName`）。ミドルウェア（レート制限・ボディ上限）は`apps` entryPointの共通のものがそのまま掛かる。ForwardAuthは付けない（ADR-0080 3.）。

### 3. 失敗時の扱いと通知

証明書の発行・更新が失敗したら、`CustomDomain.status.conditions`（`CertificateReady`）に理由を載せ、Notification Serviceへ通知する（発行失敗、失効14日前になっても更新できていない）。失敗しても、既に有効な証明書がある限り配信は止めない。

### 4. v1の対象外

| 項目 | 扱い |
|---|---|
| 利用者が持ち込む証明書（BYO） | 対象外。秘密鍵をプラットフォームが預かる運用・失効管理が増える |
| ワイルドカードのカスタムドメイン（`*.example.com`） | 対象外。DNS-01と委譲モデルが要る |
| TCP/gRPC以外の非HTTP公開 | 対象外（[ADR-0085](0085-worker-application-kind-and-job-crd-on-native-batch.md) 3.のまま） |
| ホスト名単位のリダイレクト（www↔apex）、パスベースルーティング、1ホストに複数Application | 対象外。1ドメイン=1Application |
| プロキシ型DNS（Cloudflareのオレンジクラウド等） | 対象外（ADR-0104のルーティング先検査が通らない） |

## Alternatives Considered

### Alternative 1: Traefik組み込みACME（`certificatesResolvers`）
- **Pros**: 追加コンポーネントなし、オンデマンド発行
- **Cons**: 状態がファイルでレプリカ共有できず、OSS版ではHAと両立しない
- **Why not**: 証明書の保管と更新の信頼性を担保できない

### Alternative 2: DNS-01（CNAME委譲）
- **Pros**: 80番の特例が不要。ワイルドカードにも拡張できる
- **Cons**: 利用者が`_acme-challenge`のCNAMEを追加で設定する必要があり、プラットフォーム側にDNSの書き込み権限（acme-dns等の追加コンポーネント）が要る
- **Why not**: 利用者の手間と運用が大きい。S1が失敗した場合のフォールバックに残す

### Alternative 3: 全ドメインを1つのSAN証明書にまとめる
- **Pros**: 発行回数が少ない
- **Cons**: 1ドメインの追加・削除で全体の再発行となり、テナントのドメインが同一証明書のSANに並ぶ（ドメイン名が他テナントに見える）。失敗の影響が全体に及ぶ
- **Why not**: 分離とプライバシーに反する

## Consequences

### Positive
- 追加のDNS権限や秘密鍵の預かりなしに、利用者はTXT/CNAMEだけで独自ドメインにHTTPSを使える
- 既存のcert-managerを使い、更新・再試行はそちらに任せられる

### Negative
- ドメイン1件あたり`Certificate`/`CertificateRequest`/`Order`/`Challenge`/`Secret`のK8sオブジェクトが増え、etcdとcert-manager・Traefikのinformerに載る
- 80番entryPointとkubernetesIngress providerの追加で、Traefikの設定面積が増える

### Risks
- **ACMEのレート制限**（新規発行・同一ホスト名の失敗）。ADR-0104のゲート（DNSが向いてから発行）で失敗試行を抑え、Projectあたりのドメイン数上限（既定20、暫定）で濫用を抑える。Let's Encryptの最初の天井は新規オーダー300件/3時間（アカウント）なので、運用開始前に緩和を申請する。同じドメインの削除→再追加を繰り返すと重複証明書の制限（5件/7日、緩和不可）に当たる。急な増加に備えてIssuerを複数（ZeroSSL等）持てる構造にしておく（実装は先送り）。詳細はスパイク結果を参照
- Environment Namespaceの`ResourceQuota`（ADR-0081）の`services`（既定20）をsolver用Serviceが消費し、1Projectで20ドメインを同時に追加すると`exceeded quota`で発行が遅れる（cert-managerの再試行で最終的には成功。800ドメインの検証で全件成功）。quotaを引き上げるか、`Certificate`の作成を絞る
- cert-managerの自己チェックは、顧客ドメインをクラスタ内から引いて公開LBの80番に届く必要がある（本番のヘアピン経路。スパイクでは未確認）
- 規模は800ドメインまで検証済みで劣化なし（1ドメインあたりetcd約23KB・5オブジェクト、メモリ約0.3MiB、ルート反映は2秒以内でルート数に依存しない）
- etcd暗号化が未整備のため、秘密鍵Secretの保管水準は[ADR-0078](0078-pod-template-in-release-spec-and-environment-scoped-config-crd.md)の未決事項（etcd暗号化の検出）に依存する

## Related

- [routing-service-design.md](../design/routing-service-design.md)
- [ADR-0103](0103-routing-service-claims-in-postgres-realization-via-customdomain-crd.md)、[ADR-0104](0104-custom-domain-ownership-by-txt-token-and-routing-target-dns-check.md)
- [ADR-0071](0071-flagger-for-release-rollout-with-traefik-ingressroute.md)
