# FaaS 実機スパイク計画

[function-design.md](../design/function-design.md)と[ADR-0108](../adr/0108-faas-runtime-knative-configuration-with-self-generated-ingressroute.md)〜[ADR-0110](../adr/0110-function-triggers-http-and-schedule-first-pubsub-via-dispatcher.md)が「実装前に実機で確認する」とした項目。形式は[routing-service-spike-plan.md](./routing-service-spike-plan.md)・[application-execution-spike-plan.md](./application-execution-spike-plan.md)に倣い、実施後に結果を各項目へ書き足す。

**状態**: 2026-10-12実施（S1〜S9。G4はKnative providerを外す案（S9）で5,000件を超える規模まで測ったが、Function 10,000件そのものはホストのメモリ不足で未測定、S8(c)(d)は一部）。検証環境は専用のkindクラスタ`minerva-spike-faas`（既存の`minerva-dev`は触らない）。再現手順は[scripts/spike/faas/](../../scripts/spike/faas)に置いた（`setup.sh`が環境一式、各項目は`s3-coldstart.sh`・`s4-capacity.sh`・`s5-build.sh`・`s6-neighbor.sh`・`s7-job.sh`・`s8-ingressroute.yaml`）。Cilium・gVisor・Traefikの構成は[routing-service-spike-plan.md](./routing-service-spike-plan.md)のセットアップに揃える。

## 合否基準（ADR-0108）

| # | 基準 | 不合格のとき |
|---|---|---|
| G1 | Traefik（またはnet-gateway-api）で、`apps` entryPoint・ワイルドカードTLS・`allowCrossNamespace=false`のまま到達できる | Kourierは採らない。代替案2へ |
| G2 | gvisor必須・PSS restricted・NetworkPolicy既定全拒否のNamespaceで、queue-proxy・activatorを含めて動く | 同上 |
| G3 | 1 Functionのetcd使用量がApplication（約91KB）の3倍以内 | 同上（または`X`を大きくして収容数を下げる判断） |
| G4 | アイドルFunction 10,000件で、Knativeコントローラ・activatorのメモリが許容範囲 | 同上 |
| G5 | gvisor下のコールドスタートが中央値5秒以内 | 同上（`minInstances`の既定を見直す余地は残す） |

## 項目

| # | 項目 | 問い | 手順の要点 | 成功条件 | 影響する文書 |
|---|---|---|---|---|---|
| S1 | Traefik Knative provider | (a) providerを有効にし、`config-network`のingress classをTraefikにして、Functionにホスト名で到達できるか。(b) ワイルドカードTLSの既定証明書で終端できるか。(c) `allowCrossNamespace=false`と矛盾しないか。(d) ホスト名を`config-domain`の規則ではなく`<slug>-<hash>.<apps-domain>`にできるか | Knative Serving(serving-core)とTraefikを入れ、`env-s1`のNamespaceにKnative Serviceを作る。net-gateway-apiも同条件で試す | G1。ホスト名の付与方式が決まる | ADR-0108、設計書4章・12章、Traefikのchart |
| S2 | 隔離との共存 | queue-proxy・activator・autoscalerが、gvisor必須のadmission・PSS restricted・NetworkPolicy既定全拒否で動くか。必要なNetworkPolicyの許可は何か | `services/orchestrator/environment_resources.go`と同じNamespaceで、Knativeの機能フラグ（runtimeClassName・securityContext・secure-pod-defaults）を有効にする | G2。追加のNetworkPolicyが確定する | ADR-0081への追記、設計書5章 |
| S3 | コールドスタートとメトリクス | gvisor下で、0→1の応答までの時間は。queue-proxyが出すメトリクスの系列名は | 小さなGoのHTTPサーバーのイメージで、scale-to-zeroの猶予後に100回測る。runcとgvisorで比較する | G5。`workload_kind=function`のPromQLテンプレートが書ける | 設計書8章、workload-observability-design.md |
| S4 | etcd使用量と規模 | 1 Functionのetcd使用量は。Knativeコントローラのメモリは1,000・10,000件でどう増えるか | `e2e/devcluster/etcd_capacity_test.go`と同じ手法で、Knative Serviceを1,000→10,000件作り（イメージは同一、Podは0）、`etcd_mvcc_db_total_size_in_bytes`・コントローラのメモリを測る | G3・G4。`X`とクラスタあたりの目標数 | ADR-0097への追記、設計書5章 |
| S5 | Functions Frameworkのビルド | Node.js・Python・Goについて、Functions Framework契約のBuildpacks builderがgVisor・非root・PSS restrictedでビルドと実行ができるか。`BP_DISABLE_PTY`の他に回避策は要るか | 既存の`build-controller`と同じBuild Podの構成で、各言語の最小の関数をビルドして`PORT`で動かす | 少なくとも2言語で成功。サポートする言語の一覧が確定する | ADR-0109、設計書3章3.3、ADR-0070への追記 |
| S6 | activatorの共有とnoisy neighbor | 複数Environment・複数Projectが同じactivatorを通るとき、1つのFunctionの大量リクエスト・低速応答が他に影響するか。activatorのスケールはどう決まるか | 2つのFunction（片方は低速応答・大量）を同時に負荷し、他方のレイテンシを見る。activatorのreplicaとリソースを変えて繰り返す | 他方のp95が悪化しない（または悪化の条件と対策が分かる） | ADR-0108 Risks、設計書8章 |
| S7 | スケジュール呼び出し | `CronJob`＋`function-invoker`で、scale-to-zeroのFunctionをクラスタ内URLから起こせるか。NetworkPolicyの許可は足りるか | S2のNamespaceにCronJobを作り、1分間隔で呼び出す。ネットワークは既定のポリシーのまま | 2xxで成功し、Functionが0→1→0する | ADR-0110、設計書5章 |

| S8 | 呼び出し認証（ADR-0111） | (a) TraefikのKnative providerで、router（Function）単位にForwardAuth middlewareを付けられるか。付けられない場合、`IngressRoute`の自前生成で`apps` entryPoint・ワイルドカードTLS・`allowCrossNamespace=false`と両立できるか。(b) 未認証のリクエストが、activatorの手前で拒否され、0のFunctionを起こさないか。(c) Function用audienceのトークンを、Workload Identity交換とHydraのclient設定で発行できるか。(d) `workload-auth`のJWKSキャッシュ＋`CheckPermission`キャッシュで、p95の追加遅延はどの程度か（ワークロードクラスタ→Platformの経路を含む） | S1の環境に`workload-auth`の試作（`pkg/tokenverify`＋`pkg/authz`）を置き、per-router middlewareと自前`IngressRoute`の両方で、トークンなし・権限なし・権限ありを各100回呼ぶ。0→1の発生を確認する | 未認証・権限なしで0→1が起きない。追加遅延のp95が許容範囲。audienceの発行方法が確定する | ADR-0111 Risks、設計書8章 |
| S9 | Knative providerなし（Configuration直接）の成立と規模 | (a) `Service`をやめて`Configuration`だけを作り、Route・Ingress無しで公開（`IngressRoute`の自前生成）・内部URL・scale-to-zeroが成立するか。(b) Routeが無いRevisionがGCされないか・ロールバックできるか。(c) providerを外して、Configuration 3,000件とIngressRoute約2万本でTraefik・収束がどうなるか | `KNATIVE_PROVIDER=off`の`setup.sh`（Traefikにproviderを入れない）と[s9-configuration-only.sh](../../scripts/spike/faas/s9-configuration-only.sh)。`basic`・`gc`・`create`・`create-routes`・`measure` | G4（providerが律速だった件の対処(b)） | ADR-0108の書き換え、設計書4章・12章 |

## 実施順序

S1 → S2 → S3 → S4 → S5 → S6 → S7 → S8 → S9（S8はS1の環境、S9は`KNATIVE_PROVIDER=off`の別環境を使う）。S1かS2が不合格なら、残りを実施せず代替案2の設計を起こす。S5は他と独立なので、並行してよい。

## 結果

**実施日**: 2026-10-12（WSL2 11GB、16コア）。専用のkindクラスタ`minerva-spike-faas`（既存の`minerva-dev`は触っていない）。

| 項目 | バージョン |
|---|---|
| kind / Kubernetes | v0.33.0 / v1.37.0（2ノード） |
| Cilium（`socketLB.hostNamespaceOnly=true`） / gVisor | 1.20.2 / release-20260921.0 |
| Knative Serving（serving-core） | v1.23.0 |
| Traefik（chart / 本体） | 41.6.0 / v3.7.13（`experimental.knative`＋`providers.knative`） |
| cert-manager | v1.21.2 |

### 合否

| # | 結果 | 要点 |
|---|---|---|
| G1 | **合格（条件つき）** | provider設定を4つ足せば、`apps` entryPoint・ワイルドカードTLS・`allowCrossNamespace=false`のまま到達できる（S1・S7）。net-gateway-apiは試していない（providerが通ったので不要） |
| G2 | **合格（条件つき）** | NetworkPolicyの追加が1つ、Knativeの機能フラグが3つ要る（S2） |
| G3 | **合格** | 1 Functionあたり約94KB（Application約91KBとほぼ同じ。許容は3倍=約273KB）（S4） |
| G4 | **未達（10,000件は未測定）。ただしproviderを外す案（S9）で律速は解消** | Knative自体のメモリは許容（5,000件まで測定、外挿でcontroller約1.7GiB）。律速だったTraefikのKnative providerは、`Service`をやめて`Configuration`＋`IngressRoute`の自前生成にすれば不要で、Configuration 3,000件を約22分で収束、IngressRoute約2.2万本でもTraefikは静定後1m・1.1GiB（S9）。10,000件のFunctionそのものは、WSL2 11GBに載らず未測定（32GB級のホストが要る） |
| G5 | **合格** | gVisorのコールドスタートは中央値1.23秒、p95 1.38秒（n=20）。runcは1.10秒・1.18秒（S3） |

**G1・G2・G3・G5は合格。G4はKnative本体のメモリは許容範囲だが、Traefikの Knative providerが数千件で律速になる**（S4の再測定）。**S9で(b)が成立した**（`Service`をやめて`Configuration`を直接作り、公開・内部とも`IngressRoute`の自前生成にする。providerは不要）。ADR-0108を`accepted`にするかは、(b)で進める（推奨。10,000件は32GB級ホストでの実測が残る）か、(a) providerを使い続けて1クラスタ1,000件前後に抑える（マルチクラスタ、ADR-0097）かの判断になる。

### S1 Traefik Knative provider（G1: 合格）

- (a) Functionにホスト名で到達できた。Knativeの`Ingress`（`networking.internal.knative.dev`、ingress-class `traefik.ingress.networking.knative.dev`）をTraefikのproviderが直接読み、`Ready`にする。net-*系の別コントローラは要らない
- (b) `apps` entryPointのTLS（`TLSStore`の既定証明書、SAN `*.apps.<domain>`）で終端できた。providerは`Ingress.spec.tls`が空なら`tls`を付けないが、entryPointレベルのTLSが効くので問題ない
- (c) `allowCrossNamespace=false`と矛盾しない。providerは`kubernetesCRD`とは別経路で、バックエンドはFunctionと同じNamespaceのClusterIP Service
- (d) `config-network`の`domain-template: "{{.Name}}.{{.Domain}}"`と`config-domain: <apps-domain>`で、ホスト名が`<ksvc名>.<apps-domain>`になる。ksvc名を`<slug>-<hash>`にすれば要件どおり
- **罠1: providerは既定で全entryPoint（`web`・`websecure`・`metrics`・`appshttp`を含む）にrouterを作る**。制御面の`web`（8000）からFunctionにHostヘッダーで到達できてしまった。`--providers.knative.publicentrypoints=apps`で絞る（チャートの値には無いので`additionalArguments`で渡す）。絞ると`web`は404、`appshttp`は既存の`http-redirect.yaml`の低優先度ルーターで301になる
- 罠2: `api.insecure`が無いと`/api/rawdata`が見られず、routerの状態を調べにくい（検証用のみ）

### S2 隔離との共存（G2: 合格）

- gVisor必須・PSS restricted相当のAdmissionPolicy（`deploy/cluster/admission/`の2つ）の下で、queue-proxyを含むPodが起動し、`Ready`になった。activator・autoscaler・controllerは`knative-serving` Namespaceにあり、env Namespaceのポリシーの対象外
- Knativeの機能フラグ: `kubernetes.podspec-runtimeclassname`・`kubernetes.podspec-securitycontext`・`secure-pod-defaults`を`enabled`にする。`secure-pod-defaults`が`seccompProfile: RuntimeDefault`・`capabilities.drop: [ALL]`・`allowPrivilegeEscalation: false`・`runAsNonRoot`をuser-containerとqueue-proxyに自動で付ける。**ReconcilerがKnative Serviceに書くべき最小は`runtimeClassName: gvisor`と`securityContext.runAsUser`**（イメージがrootのままだと`CreateContainerConfigError`）
- **必要なNetworkPolicyは1つ**: `knative-serving` Namespaceからenv Namespaceへのingress（activatorがqueue-proxyへ、autoscalerが9090をscrape）。ADR-0081の既定のままだと、activator→Podが遮断され、`Failed to probe clusterIP`で応答が返らない。queue-proxyから`knative-serving`へのegressは**不要**だった（egressを許可せずに、並列30でsmall pod 1→6にスケールすることを確認）。[knative-netpol.yaml](../../scripts/spike/faas/knative-netpol.yaml)
- ResourceQuotaの`services: 20`は、1 Functionが3つのService（公開のExternalName・Revisionの公開・private）を作るため、Function数の上限を実質3分の1にする。ADR-0097のクォータの計算に入れる

### S3 コールドスタートとメトリクス（G5: 合格）

- 手順: [s3-coldstart.sh](../../scripts/spike/faas/s3-coldstart.sh)。scale-to-zeroの猶予5秒、HTTPSでTraefik経由、イメージはノードにキャッシュ済み（初回のpullは含まない）

| ランタイム | n | 最小 | 中央値 | p95 | 最大 |
|---|---|---|---|---|---|
| gVisor | 20 | 1.14s | 1.23s | 1.38s | 1.39s |
| runc | 20 | 1.03s | 1.10s | 1.18s | 1.18s |

- gVisorの追加コストは約0.13秒。初回のイメージpullは含まないため、イメージが大きい場合は別途加算される
- メトリクス: **Knative 1.23は既定でメトリクスを出さない**（`metrics-protocol`・`request-metrics-protocol`の既定が`none`）。`config-observability`で`prometheus`を指定し、**新しいRevisionを作ると**queue-proxyに反映される（既存のPodは変わらない）
- queue-proxyの系列（`Accept: text/plain`を付けてPodの`:9091/metrics`で取得できた。`:9090`は空だった。ポート番号の割り当ては実装時に再確認）: `kn_serving_invocation_duration_seconds_{bucket,count,sum}`（ラベルは`http_response_status_code`のみ）、`http_server_request_duration_seconds_*`、`http_server_request_body_size_bytes_*`、`http_server_response_body_size_bytes_*`。**ラベルにFunction名・Revision名が無い**。`target_info{k8s_namespace_name, kn_service_name, kn_revision_name, k8s_pod_name}`とjoinするか、scrape時にPodのラベル（`serving.knative.dev/service`）をrelabelして付ける。`workload_kind=function`のPromQLテンプレートは後者が簡単

### S4 etcd使用量と規模（G3: 合格、G4: 未実測）

- 手順: [s4-capacity.sh](../../scripts/spike/faas/s4-capacity.sh)。`initial-scale: "0"`（`allow-zero-initial-scale: true`）でPodを作らず、20のNamespaceに分けて投入。計測は`compaction`＋`defrag`後の`dbSizeInUse`
- **1,000件: etcd 7.1MB → 101.0MB（1 Functionあたり約94KB）**。1 Functionあたりのオブジェクトは、ksvc・configuration・route・revision・ingress・podautoscaler・metric・serverlessservice・deployment（replicas 0）・Service 3・EndpointSlice・イベント等
- Knativeのメモリ（metrics-server）:

| 件数 | controller | autoscaler | activator | webhook |
|---|---|---|---|---|
| 0 | 35Mi | 30Mi | 49Mi | 26Mi |
| 1,000 | 251Mi | 145Mi | 93Mi | 27Mi |
| 約4,000（収束前） | 577Mi | 290Mi | 153Mi | 36Mi |

  線形に外挿すると、10,000件ではcontrollerが1.5〜2GiB、autoscalerが1GiB前後になる見込み。メモリlimit・requestの調整が要る見込み（既定のlimitとの比較は未確認）
- **初回の実施では5,000件でこの環境が飽和した**: 単一ノードのkind（WSL2 11GB、`minerva-dev`も同居）で、APIサーバーが`list`に応答しなくなり（`TLS handshake timeout`）、Knative controllerが`exit 1`でクラッシュループした
- **再測定（同日、`minerva-dev`を削除し専用の2ノードkindのみ。手順は同じ`s4-capacity.sh`）**: 5,000件まで投入して、**クラッシュも飽和も再現しなかった**（controllerの再起動0、apiserverのinflightは1桁、control-planeのCPUは75〜140%）。原因は**ホストのメモリ枯渇**: 5,000件の時点でWSL2の使用が9.8GB（空き約0.1GB）。内訳は`kube-apiserver` 3.05GiB・`kube-controller-manager` 0.7GiB・etcd 0.2GiB（DBは519MB、使用453MB）・Traefik 0.9GiB・Knative controller 0.88GiB・autoscaler 0.42GiB・activator 0.21GiB。`minerva-dev`が同居していた初回は、これに加えてメモリを使っていたため、スワップ・OOM相当でAPIサーバーが応答しなくなった、というのが整合する説明（初回のログは残っていないので、**この点は推定**）
- **件数別のメモリ（control-planeコンテナ）**: 1,000件で1.65GiB、3,000件で3.7GiB、5,000件で4.9GiB（apiserverだけで3.05GiB）。1,000件あたり約0.8GiB。10,000件ではcontrol-planeだけで約9GiB、Knativeとworkerで約5GiB（外挿）になり、**WSL2の11GBでは載らない**。Knativeのcontroller・autoscaler・activatorは5,000件で880Mi・417Mi・213Mi（1,000件で251Mi・145Mi・93Mi）で、10,000件ではcontrollerが約1.7GiB、autoscalerが約0.8GiBと外挿できる
- **律速はTraefikのKnative provider（コード上は件数の2乗。件数別の実測はしていない）**: 5,000件の投入後、`Ready`が1分に15〜20件しか進まず、約2,600件で止まって見えた（最初の約3分も47件）。CPUはTraefikが**約2.1〜2.4コア**、Knative controllerは0.12コア。Traefikのpprof（20秒）で、`knative.(*Provider).loadConfiguration`→`mergeHTTPConfigs`が全体の44%、そのうち`maps.Copy`でServices・Routersの全件をコピーしており、GC（42%）と合わせて支配的だった。Ingress 1件の変更・status更新のたびに全件分の動的設定を組み直す作りで、`Updated status on knative ingress`が1件ずつ逐次に出る。`Ready`への収束は、Knativeのcontrollerではなく**providerのIngress status更新**に待たされていると見られる（推定。providerを外した対照実験はしていない）。したがって、provider経由では数千件の同時作成が現実的でない。1件ずつ作る通常運用では影響は小さいが、Traefik再起動時の再同期は全件を処理する
- **クラスタあたりの収容数の目安**: etcd約94KB/件、apiserver約0.6GiB/1,000件、Knative controller約0.18GiB/1,000件。1,000件の収束には約9分かかった（Traefik providerが律速）。G4（10,000件）の合否は、providerをやめれば（S8で公開側は`IngressRoute`の自前生成に決まった）、**メモリは32GB級のホストで測れば判断できる**。providerを内部URL用に残すなら、1クラスタ1,000件前後を上限とするのが安全
- ヒント: 一括投入は8並列で1,000件が約10秒、4,000件が約30秒で終わる。Webhookは詰まらなかった。問題は投入後の収束（Traefik providerの負荷）と、ホストのメモリ

### S5 Functions Frameworkのビルド（合格: 3言語）

- 手順: [s5-build.sh](../../scripts/spike/faas/s5-build.sh)。builderは`gcr.io/buildpacks/builder:google-24`（Google Cloud Buildpacks）、run imageは`gcr.io/buildpacks/google-24/run:latest`。既存の`services/build`のBuild Pod（init: run imageをcraneでOCI layoutに取得 → creatorを`-layout`で実行 → push）と同じ構成で、gVisor・非root・PSS restrictedで走らせた
- Node.js（`@google-cloud/functions-framework`）・Python（`functions-framework`）・Go（`functions-framework-go`）が**すべてビルドに成功**（87〜92秒、初回のイメージpull込み。再実行は54秒）。ビルドしたイメージをKnative Serviceとして起動すると、`PORT`で待ち受け、`200`を返した
- **builderのuid/gidは33**（`CNB_USER_ID=33`）。既存のBuild Podの`cnbUID=1001`（Paketo）とは違うので、**builderごとにuid/gidを持たせる**必要がある（`stepIdentity`）
- **`BP_DISABLE_PTY`は、Google builderのNode.jsでは不要**だった（libpakを使うのはPaketoのbuildpackだけ）。Python・Goは付けたまま成功し、外した場合は未確認。付けても害はないので、既存の既定のまま残してよい
- `CNB_PLATFORM_API`は`0.13`で動いた。Goは`go.sum`が必要（ソースに含める）
- 未確認: Build PodのNetworkPolicy（パッケージレジストリへのegress）の下でのビルド。本スパイクではビルド用Namespaceにポリシーを付けていない
- ランタイムの一覧: **Node.js・Python・Goを確定**

### S6 activatorの共有とnoisy neighbor（合格: 影響は限定的）

- 手順: [s6-neighbor.sh](../../scripts/spike/faas/s6-neighbor.sh)。victim（fn-go、min-scale 1）を300回順次呼びながら、別のFunction（`slow`: 1秒かかるCGI、max-scale 6、target 5）を並列60〜200で45秒間叩く

| 状況 | p50 | p95 | p99 | 失敗 |
|---|---|---|---|---|
| ベースライン（3回） | 8〜9ms | 10〜12ms | 11〜15ms | 0 |
| 隣が並列60 | 11ms | 22ms | 32ms | 0 |
| 隣が並列200 | 11ms | 23ms | 33ms | 0 |
| 隣が並列200、activator 3台 | 23ms | 69ms | 131ms | 0 |

- 隣の負荷で、victimのp95は10ms台→20ms台（+12ms程度）に増えたが、エラーはなく、並列60と200で差が無い（`slow`のmax-scaleで頭打ち）。**テール悪化の条件と対策は絞れていない**: 共有しているのは1台のactivator・Traefik・同じノードのCPUで、どれが効いているかを切り分けていない。activatorを3台に増やしたら**悪化**したが、新しいPodの起動直後で、同居するノードのCPUも奪い合うため、比較は無効（再測定が要る）
- activatorのHPAの既定は1〜20台、CPU 100%。スケールはHPA任せで、Function数ではなくリクエスト負荷で決まる

### S7 スケジュール呼び出し（合格）

- **罠: Traefik providerのまま、クラスタ内URL（`<name>.<ns>.svc.cluster.local`）が使えない**。KnativeはこのServiceを`ExternalName`にし、providerが`Ingress.status`に書いた`privateLoadBalancer`を指す。providerに`privateService`を渡さないと公開ホスト名（`<name>.<apps-domain>`）を指し、クラスタ内から届かない（`000`）。また、`privateEntrypoints`が空だとcluster-local用のrouterが作られない
- **対処**: providerに`--providers.knative.privateentrypoints=fninternal`（内部専用entryPoint、9082）と`--providers.knative.privateservice.{name,namespace}=traefik-fn-internal`を渡し、`traefik-fn-internal` Service（80→9082）を作る。これで`<name>.<ns>.svc`が内部entryPoint経由でactivatorに届く
- **必要なNetworkPolicy**: env Namespaceから`traefik` NamespaceのTraefik Podの9082へのegress（ADR-0081の既定はプライベートレンジのegressを遮断している）。[knative-netpol.yaml](../../scripts/spike/faas/knative-netpol.yaml)に追加
- 結果: gVisor・非rootのJobからscale-to-zeroのFunctionを呼び、`200`（0.97秒、コールドスタート込み）。Functionは0→1→0。1分間隔の`CronJob`（`concurrencyPolicy: Forbid`）でも2回連続で`200`

### S8 呼び出し認証（(a)(b)合格、(c)(d)は一部）

- (a) **providerはrouter単位のmiddlewareを付けられない**（v3.7.13のソース: routerに付くのは`append-headers`のmiddlewareだけで、annotationやlabelからの指定が無い）。エントリポイント単位のmiddlewareはあるが、`apps`にForwardAuthを付けるとApplicationも巻き込む（ADR-0111に反する）。**`IngressRoute`の自前生成を採る**
  - 構成: [s8-ingressroute.yaml](../../scripts/spike/faas/s8-ingressroute.yaml)。`FunctionReconciler`がFunctionごとに、`apps` entryPointの`IngressRoute`（`tls: {}`で既定のワイルドカード証明書）、ForwardAuthの`Middleware`、`Knative-Serving-Namespace`/`Knative-Serving-Revision`を付ける`Middleware`を、**Functionと同じNamespace**に作る。バックエンドは同じNamespaceの`<revision>`のClusterIP Service（80）。`allowCrossNamespace=false`と両立した
  - providerのrouterは`publicentrypoints=fninternal`（内部専用）に移し、`apps`には出さない（`FUNCTION_PUBLIC_ENTRYPOINT=fninternal`）
  - **Revision名を固定する必要がある**: activatorは宛先をヘッダーで受けるので、`IngressRoute`がRevision名を知っていなければならない。`spec.template.metadata.name: <function>-<version>`で`FunctionVersion`から決められる（検証済み）。バージョン切り替えのたびに`IngressRoute`とヘッダーを更新する（ADR-0109の不変バージョンと整合）
- (b) 未認証（トークンなし）→`401`、権限なし→`403`。**22回の未認証・権限なしリクエストの後もPodは0のまま**（activatorの手前で拒否される）。許可されたリクエストで0→1
- (c) **未検証**。Function用audienceのトークンをWorkload Identity交換とHydraのclient設定で発行できるか。`workload-auth`の実装と合わせて実施する
- (d) **一部**: ForwardAuth先は`busybox`のCGIで代用した（`pkg/tokenverify`・`pkg/authz`の試作ではない）。許可リクエストのウォームでp50 8ms・p95 10ms（認証なしのベースライン8ms・10msと同じ）。つまり**ForwardAuthのhop自体は計測限界以下**。本物の`workload-auth`（JWKS検証・`CheckPermission`のキャッシュミス・ワークロードクラスタ→Platformの経路）の遅延は未測定

### S9 Knative providerなし（Configuration直接）の成立と規模（成立。10,000件のFunctionは未測定）

- 環境: `KNATIVE_PROVIDER=off scripts/spike/faas/setup.sh`（Traefikに`experimental.knative`・`providers.knative`を入れず、`fninternal`のentryPointだけ作る。`config-network`の`ingress-class`も設定しない）。専用kind `minerva-spike-faas`（2ノード、WSL2 11GB）を作り直して測った。手順は[s9-configuration-only.sh](../../scripts/spike/faas/s9-configuration-only.sh)
- **(a) 成立**: Knative Serviceをやめて`Configuration`だけを作ると、Route・Ingress・ksvcは生まれず、`spec.template.metadata.name`で固定したRevisionが`Ready`になる（Revisionの公開Service `<revision>`はSKSがActivator向けに作るので、Routeが無くても`IngressRoute`のバックエンドにできる）。`IngressRoute`（`apps`、`Knative-Serving-*`ヘッダーのMiddleware付き）経由でHTTPS 200（0→1、約1.1秒）、scale-to-zeroは約45秒でPod 0へ戻る（PAのreachabilityが`Unknown`でも効く）。内部URLは、自前の`ExternalName` Service `<name>`（→`traefik-fn-internal`）と`fninternal`のIngressRouteで`http://<name>.<ns>.svc`が200（gVisorの初回起動込み10.7秒）。`web`（8000）からHostヘッダーで叩くと404で、公開の分離も保てる。**罠**: IngressRouteをConfigurationと同時に作ると、Revisionの公開Serviceが無い瞬間に`kubernetes service not found`がTraefikに出る（その後は解消する）。ReconcilerはRevisionの`Ready`後にIngressRouteを書くのが無難。また、env Namespaceの既定のNetworkPolicyは`fninternal`（9082）以外へのegressを許さないので、`apps`への疎通確認はクラスタ外相当のNamespaceから行う
- **(b) GCは「回収しない」側に倒れる**: RouteがいないRevisionは`routingState: pending`のままで、`config-gc`を最も強く（`retain-since-create-time`・`retain-since-last-active-time`=1m、`min/max-non-active-revisions`=0）しても、v1・v2とも6分以上残った。GCが対象にするのはRouteが`reserve`にしたRevisionだけ、と読める。したがってアクティブなRevisionの誤回収は起きない一方、**古いRevisionが自動では消えない**。不変バージョン（ADR-0109）の保持数・削除は、Reconcilerが`FunctionVersion`に合わせて自前で`Revision`を削除する必要がある（Configurationを消せば配下は連鎖して消える）。ロールバック（templateの名前を前のRevisionへ戻す）は、既存のRevisionが再利用され、`latestReady`が戻った
- **(c) 規模（providerなし）**:

| 構成 | 結果 |
|---|---|
| Configuration 1,000件（IngressRoute 2,005本） | 全件`Ready`まで約7分（後半は約200件/分、Traefikはアイドル1m）。ルート反映約0.5秒 |
| Configuration 3,000件（IngressRoute 6,005本） | 全件`Ready`まで約22分（平均136件/分）。静定後のTraefikは1m・498Mi、controller 531Mi・autoscaler 372Mi・activator 165Mi、apiserver 2.7GiB。反映遅延約0.7秒 |
| IngressRoute＋Middleware＋ダミーService（Configuration無し）を追加 | 4,000件（IngressRoute 10,005本）でTraefik 620Mi、10,000件（22,005本）で**1.1GiB**、いずれも静定後は1〜6m。作成中は2〜3コアを30〜100秒使う。ルート反映は本数にほぼ線形（約0.5s@2千本 → 約3s@2.2万本、`kubectl exec`込み） |
| 1本のIngressRouteを毎秒更新（22,005本） | Traefikは約0.65〜1.0コア |
| Traefikの再起動（22,005本） | 12秒でreadyになり、直後からルートが引ける |

- **Traefikの`kubernetesCRD`は、Knative providerのような件数の2乗にはならない**が、Service・EndpointSliceの変化のたびに設定を組み直す（`providersThrottleDuration`の2秒で束ねられる）。Configurationの大量作成中（Revisionごとに新しいServiceができる）は、約1.2〜1.9コアを断続的に使い、その間の収束は約100件/分に下がる。アイドルの間は約190件/分。S4のprovider経由で見えた「約2,600件で1分に15〜20件」とは桁が違う
- **収束の律速はKnative controller側の線形な処理**（1,000件で約7分、3,000件で約22分）。S4の「1,000件で約9分」と比べると、1,000件ではproviderの有無による差は小さく、差が大きく出るのは数千件以降（providerあり: 約2,600件で停滞、providerなし: 3,000件まで線形に完走）
- **メモリ（3,000件、ホスト全体）**: 約9.1GB使用。Configuration 1,000件あたりのcontrol-plane（apiserver・etcd・controller-manager）は約0.9GiBと、S4のksvcより少し軽い（Route・Ingress・ksvc・ExternalName等が無いため）。10,000件は、この構成でも11GBでは載らない（外挿でapiserverが約5GiB、Knativeが約3GiB）。**Function 10,000件の実測は、32GB級のホストで`create 0 10000`を回す**
- 未確認: (1) 10,000件の実測、(2) Revisionの自前削除（`FunctionVersion`の保持数）とconfig-gcの組合せ、(3) 本物の`workload-auth`を付けた状態、(4) `Configuration`のステータス（`latestReadyRevisionName`・`Ready`の理由）から`FunctionVersion`の状態への写像（`ImagePullBackOff`・`NonRootRequired`等がConfigurationでも同じ形で出るか）

### 設計への反映（TODO）

**function-design.mdへの反映は済み**（2026-10-12。設計書の3.3・4章・5章・8章・12章。S9の結果を受けて4章・12章を`Configuration`直接・providerなしに書き換えた）。ADR-0108は書き換え済み（`Configuration`直接・`IngressRoute`の自前生成、暫定上限3,000）、ADR-0111・0097は該当箇所を更新済み。ADR（0081・0070）への反映は未実施。反映先:

- ADR-0108: **反映済み**（S9の結果で、providerを外し`Service`でなく`Configuration`を直接作る構成に確定）。ADR-0111: `IngressRoute`の自前生成に確定、Revision名の固定、provider routerの内部entryPoint化
- 設計書4章・12章: データプレーン（`apps`のIngressRouteを自前生成、providerは内部のみ）、Traefikの追加設定（`publicentrypoints`・`privateentrypoints`・`privateservice`・`fninternal`・`traefik-fn-internal`）
- 設計書5章・ADR-0081: Knative用のNetworkPolicy2つ（`knative-serving`からのingress、`traefik:9082`へのegress）。`services: 20`のクォータとFunction数
- 設計書3章3.3・ADR-0070: Google builder（uid/gid 33）とbuilderごとのidentity。Node.js・Python・Go
- 設計書8章: `workload_kind=function`のメトリクス（`request-metrics-protocol: prometheus`、新Revisionで反映、Podのラベルをrelabel）
- ADR-0097: 1 Function約94KB。`X`とクラスタあたりの収容数はG4の再測定後に決める
