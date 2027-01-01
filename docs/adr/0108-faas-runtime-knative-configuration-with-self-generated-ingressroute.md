# ADR-0108: FaaSの実行基盤はKnative ServingのConfigurationを直接使い、公開・内部ともTraefikのIngressRouteを自前生成する

**Date**: 2026-10-12
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0064](0064-faas-as-separate-function-crd-caas-first.md)は、FaaSを別の`Function` CRDとし、Knative ServingをFunction専用に採ると決めた。CaaS（Application/Build/Release/Orchestrator）は実装済みで、着手の前提が揃った。ADR-0064の後に決まった次の制約が、Knative採用の前提を変えうる。

- テナントの入口はTraefikの専用entryPoint `apps`で、既定ホスト名とワイルドカードTLSを使う（[ADR-0080](0080-tenant-default-hostname-and-wildcard-tls-on-dedicated-entrypoint.md)）。Knativeは別のネットワーク層（Kourier/Contour/Istio/Gateway API）を要求するため、Traefikと並ぶ第二のプロキシを持ち込むと省リソース方針に反する
- 実行Podはgvisor必須・PSS restricted・NetworkPolicy既定全拒否・Quota共有（[ADR-0081](0081-tenant-runtime-pod-isolation-gvisor-pss-networkpolicy-quota.md)）。Knativeが注入するqueue-proxyとactivatorが、この制約下で動く必要がある
- 1クラスタ50,000ワークロードを目標にetcd容量で規模を設計している（[ADR-0097](0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)）。FaaSは小さく数の多いワークロードが典型で、Knativeは1 Function（Service）あたりConfiguration・Revision・Route・Ingress・PodAutoscaler・SKS・Service等を作る
- 自動のscale-to-zeroとリクエスト駆動の起動は、[ADR-0086](0086-explicit-application-suspend-resume-instead-of-auto-scale-to-zero.md)がFaaSに委ねた機能で、FaaSの中核要件になる

当初は、TraefikのKnative providerをネットワーク層にする案（`Service`を作り、providerがKnativeの`Ingress`を読む）を第一候補とした。実機スパイク（[function-spike-plan.md](../spikes/function-spike-plan.md)、2026-10-12、Knative v1.23.0・Traefik v3.7.13）で次がわかった。

- providerで`apps` entryPointへの到達・ワイルドカードTLS・`allowCrossNamespace=false`は成立する（S1）。ただしrouter単位のmiddlewareを付けられず、ForwardAuthが要る呼び出し認証（[ADR-0111](0111-function-invocation-auth-iam-default-via-forwardauth.md)）は`IngressRoute`の自前生成になる（S8）。providerのrouterは既定で全entryPointに出るため、絞らないと制御面の`web`にもHostヘッダーで届く
- providerは`Ingress`1件の変更・status更新のたびに全件分の動的設定を組み直す。数千件では2コア以上を使い続け、`Ready`への収束が1分に15〜20件まで落ちた（S4）。公開を自前の`IngressRoute`にしても、内部URLのためにproviderを残す限りこのコストが残る
- 一方、Knative自体（controller・autoscaler・activator・webhook）のメモリは許容範囲で、1 Functionあたりのetcdは約94KB（Application約91KB）と、Applicationとほぼ同じだった（S4）
- `Service`をやめて`Configuration`だけを作ると、Route・Ingress・ksvcが生まれず、ネットワーク層（provider）が要らない。公開・内部URL・scale-to-zero・ロールバックは`IngressRoute`の自前生成で成立する（S9）

## Decision

**Function専用のデータプレーンとして、Knative Serving（serving-coreのみ。Eventing・Knative CLIは入れない）を使う。ただし`Service`ではなく`serving.knative.dev/v1` `Configuration`を直接作る。Knativeのネットワーク層（TraefikのKnative provider、Kourier等）は入れない。** 公開・内部とも、`FunctionReconciler`が自前で生成するTraefikの`IngressRoute`でactivatorに届ける。ワークロードクラスタごとに導入する（[ADR-0097](0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)）。

Function CRDがテナント向けの正本で、`FunctionReconciler`（`orchestrator`内、設定`PLATFORM_KNATIVE_ENABLED`が真のときだけ登録。Flaggerと同じ方式）が`Function`/`FunctionVersion`から`Configuration`を生成する。`Configuration`はテナントに公開しない実装詳細とし、`ownerReferences`でFunctionに紐づけてGCに任せる。

- **Revisionは名前を固定する**: `spec.template.metadata.name`を`<function-id>-<version-id>`にする。`IngressRoute`はこのRevisionの公開Service（SKSが作る`<revision>`）をバックエンドにし、`Knative-Serving-Namespace`/`Knative-Serving-Revision`ヘッダーのMiddlewareでactivatorに宛先を伝える。`activeVersionRef`の切替は`Configuration`のtemplate名と`IngressRoute`の更新で行う（不変バージョン、[ADR-0109](0109-function-model-immutable-versions-http-contract-and-limits.md)）
- **公開**: `apps` entryPointの`IngressRoute`（`Host(<hostname>)`・`tls: {}`、`IAM`モードならForwardAuth、ADR-0111）
- **内部URL**: Functionと同じNamespaceに`ExternalName` Service `<function-id>`（→`traefik-fn-internal`）と、内部専用entryPoint `fninternal`（9082、公開しない）の`IngressRoute`を作る。`http://<function-id>.<ns>.svc`で呼べる。境界はEnvironment（ADR-0081）
- **Revisionの寿命はReconcilerが持つ**: Routeが無いRevisionは`routingState: pending`のまま、Knativeの`config-gc`では回収されない（S9）。履歴の正本は`FunctionVersion`で、保持数を超えた古いRevisionは`FunctionReconciler`が削除する。Functionの削除は`Configuration`の削除で配下に連鎖する
- **クラスタあたりの収容数は実測で決め、超えたらワークロードクラスタを増やす**（マルチクラスタ、ADR-0097）。スパイクで実測できたのは、WSL2 11GBのホストでConfiguration 3,000件（約22分で収束）と、IngressRoute約2.2万本（Traefik 1.1GiB）まで。**暫定のクラスタあたり上限は3,000 Function**とし、32GB級ホストでの10,000件の実測結果で見直す。負荷が高まった場合も、1クラスタを大きくせずクラスタを増やす

この決定の前提となったスパイクの合否（function-spike-plan.md）: G1（Traefikで`apps`のホスト名・ワイルドカードTLS・`allowCrossNamespace=false`のまま到達）・G2（gvisor・PSS・NetworkPolicy下で動作）・G3（etcd 1 Function約94KB）・G5（コールドスタート中央値1.23秒）は合格。G4（アイドル10,000件）は、providerを外した構成でKnative本体のメモリが許容範囲であることと、Traefikが律速でなくなることまで確認し、10,000件そのものは未測定（上限は暫定3,000として運用し、実測で見直す）。

## Alternatives Considered

### Alternative 1: TraefikのKnative providerを使い、`Service`を作る（当初の第一候補）
- **Pros**: Knativeの標準的な使い方に近く、`Service`のRoute・トラフィック分割・Readyの集約が使える。net-*コントローラが要らない
- **Cons**: 数千件でproviderが2コア以上を使い続け、収束が1分に15〜20件に落ちる（件数の2乗に近い）。router単位のmiddlewareを付けられず、公開は結局`IngressRoute`の自前生成になる。providerのrouterは既定で全entryPointに出る。providerは実験的機能（`experimental.knative`）で、Traefik・Knativeのバージョンの組が縛られる
- **Why not**: 公開に使えないproviderを内部URLのためだけに残すと、規模のコストだけが残る。1クラスタ1,000件前後に抑える代替（マルチクラスタで吸収）も取れたが、`Configuration`直接のほうがオブジェクトも少なく、性能の上限も高い

### Alternative 2: Knative Serving + Kourier（Knative標準のネットワーク層）
- **Pros**: Knativeの組み合わせとして最も実績がある
- **Cons**: Traefikに加えてEnvoyのゲートウェイが1段増える。テナントの入口（ADR-0080）が二重になり、ワイルドカードTLS・ホスト名・レート制限の設定が二箇所に分かれる
- **Why not**: 省リソース方針に反し、ADR-0080の入口を壊す

### Alternative 3: 自前の軽量データプレーン（Deployment＋クラスタ共有のfunction-gateway）
- **Pros**: Knativeのオブジェクト群とactivatorの肥大を避けられる。ワークロード1件あたりのetcd使用量をApplicationに近づけられる
- **Cons**: リクエストの保留・0→1の起動・同時実行数に基づくオートスケールを自作することになり、実装とテストの量が大きい
- **Why not**: Knativeの`Configuration`直接利用でactivator・autoscalerを使えることがスパイクで確認できたため、再実装の必要がない。Knativeの運用に問題が出た場合の撤退先として、設計の骨子だけ[function-design.md](../design/function-design.md)に残す

### Alternative 4: KEDA HTTP add-on
- **Pros**: Deploymentをそのまま使え、Knative CRDが増えない
- **Cons**: 常駐のインターセプターが全リクエスト経路に入り、まだ成熟途上。同時実行数ベースのスケールとrevision管理は別途必要
- **Why not**: Knativeが提供する範囲の一部しか置き換えられない

### Alternative 5: OpenFaaS / Fission等の既存FaaS基盤
- **Pros**: 関数のデプロイとトリガーまで揃っている
- **Cons**: 独自のCRD・ゲートウェイ・イメージ規約を持ち込む。マルチテナントの隔離と、既存のBuild/Config/Workload Identityとの統合が自前になる。OpenFaaSのCEはライセンス上、商用利用に制約がある
- **Why not**: 既存の実行基盤との統合コストが、Knative採用より大きい

## Consequences

### Positive
- scale-to-zero・リクエスト駆動の起動・同時実行数ベースのオートスケールを、成熟した実装に任せられる
- ネットワーク層が不要になり、1 Functionあたりのオブジェクトが減る（Route・Ingress・ksvc・Routeの`ExternalName`が無い）。Traefik providerの実験的機能への依存と、そのバージョン縛りも無くなる
- 公開・内部とも`IngressRoute`で一貫し、ForwardAuth・レート制限・ボディ上限などのmiddlewareを同じ方法で掛けられる
- Function CRDを正に保つため、ADR-0003（CRDが正）とCaaSの運用（ADR-0082のバックアップ・不変検証）をそのまま使える

### Negative
- ワークロードクラスタごとにKnative Servingの運用が増える（controller・activator・autoscaler・webhook）
- `Service`が提供するRoute（トラフィック分割・段階的ロールアウト・Readyの集約）を使えない。v1ではVersionごとのcanaryを見送る（必要になったら`IngressRoute`の重み付けで実現する）
- Revisionの削除（保持数の管理）と、`Configuration`のstatusから`FunctionVersion`の状態への写像を、Reconcilerが持つ
- Knative Revisionという、テナントから見えない二段目のオブジェクトがあり、障害調査が一段深くなる
- `Configuration`を単体で使う構成はKnativeの標準的な使い方からは外れる。Knativeのバージョンアップごとに回帰確認が要る

### Risks
- 10,000件のFunctionは未測定。クラスタあたりの上限は暫定3,000とし、超える分はクラスタを増やす。32GB級のホストでの実測で見直す
- Revisionが自動では消えない。削除の漏れは、etcdとKnativeのメモリの漏れに直結するため、保持数を超えたRevisionの削除にテストと監視を付ける
- `Configuration`のstatus（`latestReadyRevisionName`・`Ready`の理由）が、`ImagePullBackOff`・`NonRootRequired`等で`Service`と同じ形で出るかは未確認
- activatorがマルチテナントの共有コンポーネントになり、noisy neighborの影響を受ける（スパイクS6では影響は限定的だったが、条件の切り分けは未了）

## Related

- [ADR-0064](0064-faas-as-separate-function-crd-caas-first.md): 別Function CRD・Knative採用の方針（本ADRで具体化する）
- [ADR-0060](0060-plain-k8s-rollout-strategy-over-argo-rollouts.md)・[ADR-0086](0086-explicit-application-suspend-resume-instead-of-auto-scale-to-zero.md): Applicationにはscale-to-zeroを採らない
- [ADR-0080](0080-tenant-default-hostname-and-wildcard-tls-on-dedicated-entrypoint.md)・[ADR-0081](0081-tenant-runtime-pod-isolation-gvisor-pss-networkpolicy-quota.md)・[ADR-0097](0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)・[ADR-0111](0111-function-invocation-auth-iam-default-via-forwardauth.md)
- [function-design.md](../design/function-design.md)・[function-spike-plan.md](../spikes/function-spike-plan.md)
