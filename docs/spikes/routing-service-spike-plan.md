# ルーティングサービス 実機スパイク結果

[routing-service-design.md](../design/routing-service-design.md)の§9と[ADR-0103](../adr/0103-routing-service-claims-in-postgres-realization-via-customdomain-crd.md)〜[ADR-0105](../adr/0105-custom-domain-tls-per-domain-cert-manager-http01.md)が「実装前に実機で確認する」とした項目（S1〜S3とACMEレート制限）の結果。形式は[application-execution-spike-plan.md](./application-execution-spike-plan.md)に合わせた。

**実施日**: 2026-10-10（WSL2 + Docker Desktop）。検証環境は専用のkindクラスタ`minerva-spike-routing`（既存の`minerva-dev`は触っていない）。再現手順は[scripts/spike/routing/](../../scripts/spike/routing)。

| コンポーネント | バージョン |
|---|---|
| kind / Kubernetes | v0.33.0 / v1.37.0 |
| Cilium（`socketLB.hostNamespaceOnly=true`） / gVisor | 1.20.2 / release-20260921.0 |
| cert-manager | v1.21.2 |
| Traefik（chart / 本体） | 41.6.0 / v3.7.13 |
| Pebble（テスト用ACME CA） | 2.10.0 |
| Flagger / Prometheus | 1.45.0 / v3.14.0 |

テストでは実在の認証局を使っていない。**ACMEの相手はPebble**で、`*.spike.test`をクラスタのCoreDNSの書き換えでTraefikのServiceへ向けた。実際のLet's Encryptでの検証（DNSの伝播、ステージングのレート制限の実挙動）は未実施（各項目の「未検証」を参照）。

## 実施順序と結論

| # | 項目 | 結論 | 影響する文書 |
|---|---|---|---|
| S1 | HTTP-01の成立 | **成立する（DNS-01へのフォールバックは不要）。ただし4点の変更が必須** | ADR-0105、ADR-0080 2.、設計書§9、Traefikのchart・values |
| S2 | カナリア中のIngressRoute共有 | **問題なし** | ADR-0071（変更なし） |
| S3 | 規模の実測 | **800ドメインまで劣化なし。線形に増える** | 設計書§9（上限値） |
| — | ACMEレート制限 | **新規発行は1アカウント300件/3時間が最初の天井** | 設計書§9、ADR-0105 Risks |

## S1. HTTP-01の成立

- **問い**: (a) solver Podと`acme-solver`のIngressが、PSS baseline＋ValidatingAdmissionPolicy＋NetworkPolicyのEnvironment Namespaceで動くか。(b) 80番のHTTPSリダイレクトとチャレンジ経路が共存するか。(c) `kubernetesIngress` providerを`acme-solver`に限定しても、`allowCrossNamespace=false`と矛盾しないか
- **手順**: [setup.sh](../../scripts/spike/routing/setup.sh)で環境を作る。Environment Namespace`env-s1`は、PSS（enforce baseline、audit/warn restricted）、ADR-0081のNetworkPolicy（default-deny・Traefik namespaceからのingress・DNS・インターネット（プライベート範囲除外））、ResourceQuota、LimitRangeを`services/orchestrator/environment_resources.go`と同じ形で再現し、本番の`deploy/cluster/admission/`の2つのValidatingAdmissionPolicy（gVisor必須・restricted相当）を適用した。そこに`Certificate`（ClusterIssuer `custom-domains-acme-http01`）と、発行後に`IngressRoute`（`apps` entryPoint、`tls.secretName`）を作り、HTTPSでgVisorのアプリに届くかを見た
- **成功条件**: 証明書が`Ready`になり、`https://<ドメイン>/`がアプリの応答を返す。チャレンジ経路が意図した範囲にだけ露出する
- **結果**: **成功**。`Certificate`は`Ready`になり、Pebbleが発行した証明書（issuer `Pebble Intermediate CA`）がSNIで提示され、`200 hello-from-app-s1`が返った。証明書の無い別ホストは既定のワイルドカード証明書が返り、ドメイン別ルートは作られない。**ただし、そのままでは動かず、次の4点が必須だった**

### S1で見つかった、必須の変更

1. **cert-managerのsolver Podがgvisor必須のポリシーに拒否される（(a)の障害）**
   - `require-gvisor-runtimeclass`が`runtimeClassName: gvisor`の無いPodを拒否し、`Challenge`が`PresentError: ... must set runtimeClassName to gvisor`で止まる。Issuerの`podTemplate`は`runtimeClassName`を持たない（`nodeSelector`・`tolerations`・`affinity`・`priorityClassName`・`serviceAccountName`・`securityContext`・`imagePullSecrets`・`resources`のみ）
   - **対処: cert-managerのコントローラーフラグ`--acme-http01-solver-runtime-class-name=gvisor`**。Helmの`extraArgs`で渡す。これで全solver Podがgvisorで起動し、PSS baseline・restricted相当のポリシー・NetworkPolicyをそのまま通る（solver Podはegress不要で、Traefikからのingressは既存の`allow-ingress-from-traefik`で足りる）
   - 検証の経緯: 最初に`MutatingAdmissionPolicy`（`request.userInfo`がcert-managerのServiceAccountで、solverのラベルを持つPodに`runtimeClassName`を注入）で解決できることを確認し、その後フラグに置き換えて同じ結果を得た。フラグの方が可動部品が少ないので採用。除外（ポリシーの例外）ではなく注入なので、「env-*のPodは全てgVisor」という不変条件は保たれる
2. **80番のentryPointレベルのリダイレクトがチャレンジ経路を潰す（(b)の障害）**
   - 現行の`appshttp`は`entryPoints.appshttp.http.redirections.entryPoint`で全リクエストを443へ301する。これはルーターより先に効くので、`/.well-known/acme-challenge/<token>`も`https://…`へ飛ばされ、そこには経路が無く404になる。cert-managerの自己チェックは`wrong status code '404', expected '200'`で止まる（実測）
   - **対処: entryPointレベルのリダイレクトをやめ、最低優先度（`priority: 1`）のルーターでリダイレクトする**。`appshttp`上の`HostRegexp(`.+`)`を`redirectScheme`ミドルウェアに繋ぐ（行き先は`noop@internal`）。solverのIngressのルーター優先度はルール長なので必ず勝つ。リダイレクト自体は従来通り働く（`http://a.spike.test/` → 301）。ADR-0080 2.の「80番は443へ全体リダイレクト」は、この形に書き換える
3. **`acme-solver`のIngressClassリソースが必要**
   - `kubernetesIngress.ingressClass=acme-solver`を設定しても、`spec.ingressClassName: acme-solver`が指す`IngressClass`リソースが存在しないと、TraefikはそのIngressを無視する（404のまま）。`controller: traefik.io/ingress-controller`の`IngressClass`を作ると取り込まれる。Traefikのchartに含める
   - 既定のクラス（`traefik`）や`ingressClassName`無しのIngressは、providerに取り込まれない（80番では全体リダイレクトの対象になるだけ）。(c)の「`acme-solver`に限定」は成立する
4. **solverのIngressを`appshttp`だけに紐づける注釈が必須**
   - `traefik.ingress.kubernetes.io/router.entrypoints`が無いIngressは**全entryPointに付く**。実測で、チャレンジ経路が`appshttp`（80）に加えて`apps`（443）とコントロールプレーンの`web`（8000）でも応答した。注釈ありでは80番だけ（443・8000は404）
   - **対処: Issuerの`solvers[].http01.ingress.ingressTemplate.metadata.annotations`に`traefik.ingress.kubernetes.io/router.entrypoints: appshttp`**。あわせて`serviceType: ClusterIP`にする（既定はNodePortで、NodePortの割り当てを不必要に消費する）
- **(c) `allowCrossNamespace=false`との整合**: 矛盾しない。`kubernetesIngress` providerは別のproviderで、Ingressのbackendは仕様上同一Namespaceのみ。`allowExternalNameServices: false`にして、ExternalNameで他へ向ける経路も閉じた。CRD側（`IngressRoute`）の同一Namespace制約はそのまま効く
- **失敗時の影響（フォールバック）**: DNS-01（CNAME委譲、ADR-0105 Alt.2）は**不要**
- **未検証**: 実在のLet's Encrypt（ステージング含む）、証明書の更新（Pebbleの有効期間が長く更新を観測していない。更新も同じHTTP-01経路を通るので、同じ構成で動くはずだが未確認）、複数レプリカのTraefik（現行は単一インスタンス、ADR-0096）、IPv6

### S1で見つかった、運用上の注意

- **cert-managerの自己チェックは、顧客のドメインをクラスタ内から引いて、80番に届く必要がある**。cert-managerはACME CAへ検証を依頼する前に、自分のPodから`http://<ドメイン>/.well-known/acme-challenge/<token>`を取りに行く。本番では公開DNSが公開LBを指すので、クラスタ内から公開LB経由（ヘアピン）で到達できる必要がある。cert-managerのNamespaceにegress制限を掛ける場合は80番（公開LB宛）を許す。本検証ではCoreDNSの書き換えで代用したので、**この経路は実環境で未確認**
- **solverのServiceは、Environment NamespaceのResourceQuota（`services`）を消費する**。S3で顕在化した（S3を参照）
- Pebbleはアカウント情報をメモリにしか持たない。Pebbleを再起動すると、cert-managerの保持するアカウントが`accountDoesNotExist`になり発行が止まる（検証環境だけの問題。`custom-domains-acme-account-key`のSecretとClusterIssuerを作り直せば復旧する）

## S2. カナリア中のApplicationとドメイン別IngressRoute

- **問い**: カナリア中（TraefikService）のApplicationに対して、ドメイン別`IngressRoute`が同じTraefikServiceを共有してもFlaggerが壊れないか
- **手順**: [s2-canary.sh](../../scripts/spike/routing/s2-canary.sh)。`Canary`（`stepWeights: [25, 50]`、`interval: 10s`、`threshold: 5`、本番の`error-rate`MetricTemplate）を持つApplicationに、既定ホスト名のIngressRouteとカスタムドメインのIngressRoute（`tls.secretName`）の2本を、同じ`TraefikService`へ向ける。両ホストへランダムに負荷を掛けて、(1)健全な新バージョン、(2)5xxを返す新バージョンの2回ロールアウトする
- **成功条件**: 両ホストに重み付けが効き、昇格・ロールバックが正しく行われる
- **結果**: **成功**
  - **重み付け**: `TraefikService`の`weighted.services`が`primary=75/canary=25`→`50/50`と進み、両ホストが同じ分布で新旧を受けた（ランダム負荷での全体の比率は、25%/50%の窓でホストごとに概ね一致）。昇格で`primary=100`、`Succeeded`
  - **ロールバック**: 5xxを返す新バージョンでは、両ホストの失敗率が同程度（約25%）で、`failedChecks`が5に達したところで`Failed`、`primary=100`に戻った。メトリクスは`service`ラベル単位（`traefik_service_requests_total{service=~"<ns>-<app>-canary-…@kubernetescrd"}`）なので、**どのIngressRoute経由かに関わらずカナリアのトラフィックが合算される**
  - Flaggerは`IngressRoute`に触れない（`TraefikService`だけを管理する）ので、ドメイン別の`IngressRoute`と干渉しない
- **発見（設計への影響なし）**:
  - 2本のIngressRouteが同じ`TraefikService`を指すと、重み付けバランサは**1つを共有**する。リクエストをホストについて交互に打つと、バランサの順番と同期して片方のホストが新バージョン、他方が旧バージョンに偏って見える（全体の比率は正しい）。実トラフィックでは起きない、検証の落とし穴
  - 昇格（`Promoting`）の間に数件の`502 Bad Gateway`が出た（両ホストで出る。既定ホスト名だけでも起きる既存のFlagger+Traefikの挙動で、カスタムドメイン固有ではない）
- **未検証**: `status.route`が`Service`から`TraefikService`に切り替わる瞬間のIngressRoute（`routing-controller`が`status.route`を読んで張り替える。TraefikServiceが未作成の間の挙動）、Flagger 1.45.0以外

## S3. 規模の実測

- **問い**: 1ドメインあたりのetcd使用量、cert-manager・Traefikのメモリ、ルート数が増えたときの設定反映の遅延、発行の所要時間。Projectあたり・クラスタあたりの上限を決める材料
- **手順**: [s3-scale.sh](../../scripts/spike/routing/s3-scale.sh)。1つ20ドメインのEnvironment Namespace（上記の制約つき、アプリ用のServiceを1つ置く）を増やしながら、`Certificate`を作り、発行後に`IngressRoute`を作る。累計を0→20→50→100→200→400→600→800と上げ、各段階で計測した
- **結果**:

| 累計ドメイン | 発行時間（段階） | 未発行 | cert-manager | Traefik | kube-apiserver | etcd（プロセス） |
|---|---|---|---|---|---|---|
| 0 | — | 0 | 54 MiB | 82 MiB | 762 MiB | 129 MiB |
| 20 | 65 s（20件） | 0 | 70 MiB | 75 MiB | 800 MiB | 111 MiB |
| 100 | 123 s（50件） | 0 | 83 MiB | 88 MiB | 778 MiB | 122 MiB |
| 200 | 220 s（100件） | 0 | 93 MiB | 108 MiB | 797 MiB | 136 MiB |
| 400 | 418 s（200件） | 0 | 116 MiB | 137 MiB | 863 MiB | 176 MiB |
| 800 | 442 s（200件） | 0 | 164 MiB | 182 MiB | 951 MiB | 203 MiB |

  - **etcdに載る値のサイズ（1ドメインあたり、800ドメインでの実測の平均）**: 約**23 KB**。内訳は`Certificate` 2.3 KB、`CertificateRequest` 7.3 KB、`Order` 7.3 KB、TLS`Secret` 5.0 KB、`IngressRoute` 1.2 KB。`Challenge`は発行後に消える。`CertificateRequest`と`Order`は`Certificate`ごとに1つ残る。1万ドメインで約230 MB。etcdのDBは800ドメイン時点でクラスタ全体で85 MiB使用（既定の上限は2 GiB）。**ドメインに関連するオブジェクト数は1ドメインあたり5個**（`Certificate`・`CertificateRequest`・`Order`・`Secret`・`IngressRoute`）
  - **メモリ**: ドメインあたり、cert-managerが約0.14 MiB、Traefikが約0.13 MiB、kube-apiserverが約0.24 MiB増える。いずれも線形で、800ドメインで急な増え方はない。1,000ドメインあたり合計で約0.5 GiB
  - **ルート反映の遅延**: IngressRouteを1本足してからそのホストが200を返すまで、**ルート数0〜800で変わらず、0.2〜1.9秒**（アイドル時は約0.2秒、直前2秒以内に別の設定変更があると約1.6〜1.9秒）。Traefikのprovider設定の反映スロットル（`providersThrottleDuration`既定2秒）が支配的で、ルート数に依存しない
  - **発行の所要時間**: 1ドメインあたり約2秒（0.45件/秒）で、規模に依らず線形。Pebbleはレート制限を持たないので、cert-manager（`--max-concurrent-challenges`既定60）とgVisor上のsolver Podの起動、下記のQuotaが律速。800件で失敗はゼロ
- **発見（設計への影響あり）: ResourceQuotaの`services`**
  - solver用の`Service`が、Environment Namespaceの`ResourceQuota`（ADR-0081の既定は`services: 20`）を消費する。1つのNamespaceで20ドメインを同時に発行すると、アプリの`Service`と合わせて20を超え、`services "cm-acme-http-solver-…" is forbidden: exceeded quota: env-quota, requested: services=1, used: services=20, limited: services=20`が出る。800ドメインの検証で**215回**発生したが、cert-managerが再試行して**最終的に全件発行できた**（発行が遅れるだけ）
  - 実アプリは`Service`を複数持つ（Flaggerのカナリアで`<app>`・`-primary`・`-canary`の3つ）。1Projectあたり20ドメイン（暫定）を同時に追加するケースでは、**quotaの`services`を20から引き上げる**（ドメインの同時発行数＋アプリのServiceを賄える値。目安は40）か、`routing-controller`が`Certificate`の作成を絞る
  - TLS`Secret`もquotaの`secrets`（既定100）を消費する（ドメインごとに1つ、発行中は秘密鍵の一時Secretがもう1つ）
- **未検証**: 800ドメインを超える規模、複数のワークロードクラスタ、Traefikを複数レプリカにしたときのメモリ、更新（再発行）が大量に重なる場合の負荷、Prometheusのカーディナリティ（ルート数に応じた`traefik_service_*`系列）

## ACMEレート制限の確認

公式（[Let's Encrypt Rate Limits](https://letsencrypt.org/docs/rate-limits/)、2026-10-10に確認）の現行値:

| 制限 | 値 | 本サービスへの影響 |
|---|---|---|
| アカウントあたりの新規オーダー | **300件/3時間**（36秒に1件の回復）。要請で緩和可 | **最初の天井**。1アカウントで共有する前提だと、ピークの追加は約100件/時間。大量移行や一斉の再発行で詰まる |
| 登録ドメインあたりの新規証明書 | 50件/7日（全アカウント横断）。要請で緩和可 | 利用者の登録ドメインごとの制限。1人の利用者が同じ登録ドメインの下に大量のサブドメインを追加する場合に効く |
| 同一の識別子集合（重複証明書） | **5件/7日**。緩和不可 | **同じドメインの削除→再追加を繰り返すと詰まる**。`Certificate`を作り直す運用（強制解放→再追加など）に注意。Runbookに記載する |
| 認証失敗（識別子ごと、アカウントごと） | 5件/時間（12分に1件の回復） | DNSが向く前に発行を試みると失敗が溜まる。**ADR-0104のゲート（DNSが向いてから`Certificate`を作る）が必須** |
| 連続した認証失敗 | 1,152件で停止（成功でリセット） | 放置された失敗ドメインの再試行が長期に続く場合。cert-managerの再試行は指数バックオフ |
| 新規アカウント | IPあたり10件/3時間 | `ClusterIssuer`は1つ（アカウント1つ）。複数のIssuerに分けても、同じIPからのアカウント作成は制限される |
| **更新** | ARI更新は全制限の対象外。ARIでない更新も、同じ識別子集合なら新規オーダー・登録ドメイン制限の対象外 | 更新は天井に寄与しない（失敗した更新は認証失敗制限には数える）。cert-managerの更新（既定で有効期間の2/3）は同じ識別子集合なので該当する |

- **見直し**: 設計書§9の「ドメイン数上限・Issuerの冗長化」は、(1)**300件/3時間のオーダー上限の緩和を、運用開始前にLet's Encryptへ申請する**、(2)Projectあたり20・Applicationあたり10の暫定上限は、レート制限の観点では維持してよい（1Projectの一括追加は20件）、(3)重複証明書の制限（5件/7日）に当たったときの`CertificateReady=False`の理由表示と通知を用意する、とする。複数CA（ZeroSSL等）への分散は、オーダー上限の緩和が得られない場合の手段として残す（実装は先送り）

## 反映先のまとめ

| 文書・コード | 反映内容 |
|---|---|
| [ADR-0105](../adr/0105-custom-domain-tls-per-domain-cert-manager-http01.md) | Decision 1にS1の4点（cert-managerのフラグ、リダイレクトのルーター化、IngressClass、entryPoints注釈・`serviceType: ClusterIP`）を追記。Risksを実測で更新 |
| ADR-0080 2.（`appshttp`の80→443全体リダイレクト） | ルーターレベルの低優先度リダイレクトに置き換える（Phase 5で`deploy/dev/traefik/apps/values.yaml`・Traefik chart・`apps_entrypoint_test.go`を変更） |
| [routing-service-design.md](../design/routing-service-design.md) §9 | S1〜S3とレート制限の結果を記録 |
| [routing-service-implementation-todo.md](../todo/routing-service-implementation-todo.md) | Phase Sを完了にし、Phase 5のTraefikとcert-managerの項目にS1の必須変更を追加。Environment Namespaceのquota引き上げを追加 |
| ADR-0103〜0105のStatus | 3本とも`proposed`のまま。S1〜S3の結果は`accepted`への障害にならないが、`accepted`にするかは別途判断する |
