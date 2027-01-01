# FaaS（Function）設計

[ADR-0064](../adr/0064-faas-as-separate-function-crd-caas-first.md)で「別の`Function` CRD・CaaS優先」とした方針の具体化。実行基盤は[ADR-0108](../adr/0108-faas-runtime-knative-configuration-with-self-generated-ingressroute.md)、利用者モデルは[ADR-0109](../adr/0109-function-model-immutable-versions-http-contract-and-limits.md)、トリガーは[ADR-0110](../adr/0110-function-triggers-http-and-schedule-first-pubsub-via-dispatcher.md)、呼び出し認証は[ADR-0111](../adr/0111-function-invocation-auth-iam-default-via-forwardauth.md)。CaaS（Application/Build/Release/Orchestrator）は[application-execution-design.md](./application-execution-design.md)で、本設計はその上に乗る。

状態（2026-10-16）: **実装済み（Helmの実インストールなど一部を除く。残りは[function-implementation-todo.md](../todo/function-implementation-todo.md)の「実機確認の残り」）。ADR-0108〜0111はaccepted**（2026-10-12）。以下は設計時点（2026-10-12）の記述で、実機確認で変わった点は各節に反映済み。[function-spike-plan.md](../spikes/function-spike-plan.md)のスパイクS1〜S9を実施済みで、ADR-0108の合否基準はG1・G2・G3・G5が合格。G4（アイドル10,000件）は、WSL2 11GBのホストでは載らず未測定だが、**Knativeの`Service`をやめて`Configuration`を直接作り、ネットワーク層（TraefikのKnative provider）を入れない構成（S9）で律速が解消した**。本設計はその結果（公開・内部ともに`IngressRoute`の自前生成、Revision名の固定、Revisionの削除はReconcilerが持つ、など）を反映してある。クラスタあたりの収容数は暫定3,000 Functionで、負荷が高まればワークロードクラスタを増やす（マルチクラスタ、ADR-0097）。実装の分解は[function-implementation-todo.md](../todo/function-implementation-todo.md)。

## 1. スコープ方針

| 対象 | 扱い |
|---|---|
| HTTPで呼び出す関数（scale-to-zero、同時実行数ベースのオートスケール） | 本設計の対象 |
| ソースからのビルド（Functions Framework契約のBuildpacks）と任意のイメージ | 本設計の対象。既存のBuild Serviceを再利用 |
| スケジュール実行（cron） | 本設計の対象（v1、ADR-0110） |
| PubSubトリガー | **後続フェーズ**（ADR-0110、専用ディスパッチャ。設計の方針のみ決定済み） |
| Versionごとのcanary・トラフィック分割 | **スコープ外**（v1）。新Versionが準備完了したら全量切り替え |
| 呼び出しの認証（IAM連携、Project内限定の非公開関数） | 本設計の対象（v1、ADR-0111）。既定`IAM`（Bearer＋`function.functions.invoke`）、`PUBLIC`は明示的に選ぶ。HMAC・APIキーは関数コードの責務 |
| カスタムドメイン | 本設計の対象。Routing Serviceの`targetRef`一般化として実装済み（[ADR-0112](../adr/0112-custom-domain-target-ref-generalization-for-function.md)）。Functionは`status.route`（バックエンドとmiddlewareの並び）を公開し、カスタムホスト名でも認証・レート・本文上限が既定ホスト名と同じ集合で効く |
| Knative Eventing、関数のチェーン・ワークフロー | **スコープ外** |
| 長時間実行（上限300秒を超える処理） | **スコープ外**。Job（ADR-0085）かworkerを使う |
| GPU・永続ボリューム・TCP/UDP | **スコープ外**（Applicationと同じ） |
| Metering/Billing | **スコープ外**。利用量の信号はADR-0087の範囲 |

## 2. サービス構成

| プロセス | 置き場所 | 責務 |
|---|---|---|
| `function-admin`（`services/function`、`cmd/function-admin`） | Platform | `FunctionService`のgRPC。Function/FunctionVersionのCRDへの薄い翻訳層（Application Serviceと同じ作法）。Environment CRDのensure、クォータの確保（`ReserveQuota`）、`name`・ホスト名の衝突検査、認可、監査 |
| `orchestrator`の`FunctionReconciler` | 各ワークロードクラスタ | Function/FunctionVersion → Knative `Configuration`、K8s ServiceAccount、`IngressRoute`・`Middleware`・内部用`ExternalName` Service、スケジュールの`CronJob`。古いRevisionの削除もここが持つ。`PLATFORM_KNATIVE_ENABLED`が真のときだけ登録（Flaggerと同じ方式） |
| `build-controller` | 各ワークロードクラスタ | 既存。Functionのソースもここでビルドする（`Build`を使う） |
| Knative Serving（serving-core） | 各ワークロードクラスタ | データプレーン。activator・autoscaler・queue-proxy。**ネットワーク層（TraefikのKnative provider、Kourier等）は入れない**。`Route`・`Ingress`が生まれないので、公開・内部とも4章の`IngressRoute`が入口になる（ADR-0108） |
| `workload-auth` | 各ワークロードクラスタ | `IAM`モードのFunctionのForwardAuth先。Bearer JWTのローカル検証と`function.functions.invoke`の確認（ADR-0111）。冗長化（複数replica） |
| `function-trigger-dispatcher` | 各ワークロードクラスタ | **後続（Phase 10）**。PubSubの配信（ADR-0110） |

`function-admin`はPlatformに1組だけ置き、Projectの`cluster_id`からクラスタを引いて、クラスタごとのK8sクライアントでCRDを読み書きする（admin系の置き方、[ADR-0097](../adr/0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)）。Knative `Configuration`・Revisionはテナントに見せず、`function-admin`もKnativeのAPIを呼ばない。

```mermaid
flowchart LR
    user["利用者 / CLI / Console"] -->|FunctionService gRPC| fadmin["function-admin"]
    fadmin -->|"Function / FunctionVersion CRD"| apiserver["ワークロードクラスタ apiserver"]
    build["build-controller"] -->|Build CRD| apiserver
    apiserver --> orch["orchestrator / FunctionReconciler"]
    orch -->|"Knative Configuration / IngressRoute / CronJob"| apiserver
    client["呼び出し元"] -->|"https://name-hash.apps-domain"| traefik["Traefik (apps entryPoint)<br/>IngressRoute（Functionごと）"]
    traefik -->|"ForwardAuth（IAMモード）"| fauth["workload-auth"]
    traefik -->|"Knative-Serving-* ヘッダー付き"| act["activator"]
    traefik -.->|"scale ≥1 は activator が<br/>queue-proxy へ中継"| pod["Function Pod<br/>(gVisor, queue-proxy)"]
    act --> pod
    job["function-invoker / dispatcher"] -->|"&lt;name&gt;.&lt;ns&gt;.svc（内部 entryPoint 9082）"| act
```

## 3. CRDスキーマ

いずれも`paas.dev/v1beta1`のNamespaced（`env-<environment_id>`）。IDは`pkg/workloadid`が払い出す形式で、`fn-<10桁>`（Function）・`fnv-<10桁>`（FunctionVersion）を追加する。DNS-1035ラベルで、Knative Serviceの名前にもそのまま使える。

### 3.1 Function

```yaml
apiVersion: paas.dev/v1beta1
kind: Function
metadata:
  name: <function-id>                # fn-xxxxxxxxxx
  namespace: env-<environment_id>
  labels: {paas.dev/project-id, paas.dev/environment-id, paas.dev/hostname}
spec:
  displayName: string
  name: string                       # ADR-0080/0109/0130。DNS-1035ラベル・40文字以内。Application/Functionを通してEnvironment内で一意・作成後不変
  activeVersionRef: string           # 空なら未デプロイ。デプロイ・Rollbackはここの書き換えで表す
  concurrency: int32                 # 既定1、上限100
  timeoutSeconds: int32              # 既定30、上限300
  scaling: {minInstances: int32, maxInstances: int32}   # 既定0/10、上限10/100
  resources: {requests: {cpu, memory}, limits: {cpu, memory}}
  invocation: {auth: IAM | Public}   # ADR-0111。既定IAM。変更は監査ログに残す
  schedules:                         # ADR-0110。最大10件
    - {name: string, cron: string, method: string, path: string, headers: map, body: string}
status:
  observedGeneration: int64
  conditions: [{type: Ready|Degraded, status, reason, message}]
  currentVersionRef: string          # 実際にトラフィックを受けているVersion
  hostname: string                   # <name>-<hash>.<apps-domain>。作成時に記録し不変
  serviceAccountName: string
```

明示的な停止（Applicationの`suspended`）は設けない（scale-to-zeroが自動なので要らない）。conditionの種類は`Ready`と`Degraded`のみ。`reason`の例: `VersionNotReady`、`BuildMissing`、`QuotaExceeded`、`NonRootRequired`、`HostnameConflict`、`KnativeUnavailable`。

### 3.2 FunctionVersion（specは作成後不変）

```yaml
apiVersion: paas.dev/v1beta1
kind: FunctionVersion
metadata:
  name: <version-id>                 # fnv-xxxxxxxxxx
  namespace: env-<environment_id>
spec:
  functionRef: string
  buildRef: string                   # Build CRD。source.type=git|inline|image のいずれでもよい（tarballはBuild Pod未対応）
  entryPoint: string                 # Functions Frameworkの関数名。イメージ指定のときは空
  container:                         # Releaseのcontainerからportとprobeを除いたもの
    command: [string]
    args: [string]
    env: [{name: string, value: string}]    # 非機密のリテラルのみ
  configRef: string                  # 任意。ConfigRevision（ADR-0078）
status:
  phase: Pending | Ready | Failed | Superseded
  conditions: [...]
```

`port`は持たない（常に`PORT`環境変数、Knativeが設定する）。Probeは持たず、Knativeの既定（起動後にTCPで接続できること）に任せる。

### 3.3 Buildへの追加

`Build.spec.buildEnv: [{name, value}]`（ビルド時の環境変数。非機密のリテラルのみ）を追加する。Functions Frameworkの関数名・言語ランタイムの選択（例: `GOOGLE_FUNCTION_TARGET`、`GOOGLE_RUNTIME`）に使う。builderは**Google Cloud Buildpacks**（`gcr.io/buildpacks/builder:google-24`、run image `gcr.io/buildpacks/google-24/run:latest`）で、**Node.js・Python・Go**が既存のBuild Pod構成（gVisor・非root・PSS restricted）でビルドできた（スパイクS5）。ただし**builderのuid/gidは33**（既存のPaketoは1001）なので、Build Podのidentity（`cnbUID`/`cnbGID`）はbuilderごとに持たせる。`BP_DISABLE_PTY`はGoogle builderでは不要（付けても害はない）。Node.js・PythonはFunctions Frameworkを依存に書かなくてよい（Buildpacksが自動で注入する。ローカルのDockerで`exports.fn = (req, res) => ...`・`def fn(request): ...`の素の関数がそのままビルドできて動くことを確認済み。Build Pod上では未確認）。Goは`go.sum`がソースに要る。`applicationRef`は任意のままで、Functionのビルドは`applicationRef`なしの単体Buildにする。`Build.spec.functionRef`は設けない（BuildはFunctionを知らない）。ADR-0083の保持は、`FunctionVersion`が参照するBuildを削除しない対象に加える。`Build.spec.source`には`inline`（`files: [{path, content}]`）を足す（ADR-0114）。Build Podへは`<build>-src` ConfigMapの`items`で渡し、`clone`の代わりに`materialize`ステップがコピーする。

## 4. FunctionReconciler

`Function`をキーに、`activeVersionRef`が指す`FunctionVersion`と`Build.status.imageRef`から、次を生成する。すべて`Function`を`ownerReferences`に持たせ、削除はK8sのGCに任せる（Applicationと同じ）。

| 生成物 | 内容 |
|---|---|
| K8s ServiceAccount | Functionごとに1つ。`automountServiceAccountToken: false`、Workload Identityのprojected tokenのみ（ADR-0063、既定は無権限） |
| Knative `Configuration` | 名前は`<function-id>`（`Service`は作らない。ADR-0108）。`spec.template`に、イメージ（ダイジェスト固定）・`command`/`args`/`env`・`containerConcurrency`・`timeoutSeconds`・`autoscaling.knative.dev/min-scale`/`max-scale`・resources・ServiceAccount・`runtimeClassName: gvisor`・固定の`securityContext`（ADR-0081）を指定する。ラベル`paas.dev/workload-kind=function`・`paas.dev/workload-id=<function-id>`をPod templateに付与する |
| 公開`IngressRoute`（Functionごと、Functionと同じNamespace） | `apps` entryPoint・`Host(<hostname>)`・`tls: {}`（既定のワイルドカード証明書）。middlewareは、`IAM`モードなら`workload-auth`へのForwardAuth、さらに`Knative-Serving-Namespace`/`Knative-Serving-Revision`を付けるheaders。バックエンドは同じNamespaceの`<function-id>-<version-id>`（RevisionのClusterIP Service、80番）。`allowCrossNamespace=false`と両立する（スパイクS8） |
| 内部`IngressRoute`＋`ExternalName` Service（Functionごと） | `fninternal` entryPoint（9082、公開しない）・`Host(<function-id>.<ns>.svc)`・Knativeのヘッダーを付けるheaders（認証は付けない）。バックエンドは公開側と同じRevisionのService。`ExternalName` Service `<function-id>`（→`traefik-fn-internal.traefik.svc.cluster.local`。CoreDNSはCNAMEの向き先を絶対名として引くので、`.cluster.local`まで書かないと解決できない。実クラスタで確認）で、クラスタ内の`http://<function-id>.<ns>.svc`が`fninternal`に届く（スパイクS9） |
| `Middleware`（Functionごと、2つ） | 上記のForwardAuth（`PUBLIC`では作らない）と、Knativeのヘッダーを付けるheaders |
| `CronJob`（スケジュールごと） | `cmd/function-invoker`を実行する（ADR-0110） |

- `Configuration`への書き込みは、spec.templateのハッシュをアノテーションに残し、変化がなければ書き換えない（Revisionの無駄な作成を避ける。Applicationのdesired-hashと同じ方針）
- 状態の写像: `Configuration`の`Ready` conditionと`latestReadyRevisionName`から、`FunctionVersion.status.phase`・`Function.status.currentVersionRef`・`Ready`/`Degraded`を更新する。新Versionがまだ準備完了でなければ`currentVersionRef`は旧Versionのままで、`IngressRoute`も旧Revisionを指し続ける（切り替えは新Revisionが`Ready`になってから）。準備に失敗したVersionは`FunctionVersion.status.phase=Failed`、`Function`は`Degraded`。`ImagePullBackOff`・`NonRootRequired`等が`Configuration`のstatusに`Service`と同じ形で出るかは実装時に確認する
- **Revisionの削除はReconcilerが持つ**: `Route`が無いRevisionは`routingState: pending`のままで、Knativeの`config-gc`は回収しない（スパイクS9）。履歴の正本は`FunctionVersion`で、保持数（直近2件。ロールバックに使う旧Versionと現行）を超えたRevisionをReconcilerが削除する。Functionの削除は`Configuration`の削除で配下のRevision・Deploymentに連鎖する。ロールバック（template名を前のRevisionへ戻す）は、既存のRevisionが残っているとKnativeが`already exists`で拒否するので、Reconcilerがtemplate名を切り替える前にその名前の既存Revisionを削除してから書く（実機で確認、第27弾）
- **Revision名を固定する**: activatorは宛先Revisionをヘッダーで受け取るので、`IngressRoute`がRevision名を知っている必要がある。`Configuration`の`spec.template.metadata.name`を`<function-id>-<version-id>`にして、`FunctionVersion`から決める（検証済み）。`activeVersionRef`を切り替えるたびに、`Configuration`のtemplate名・`IngressRoute`のバックエンドとヘッダーを一緒に更新する（不変バージョン、ADR-0109と整合）。**`IngressRoute`は、Revisionの公開Service（SKSが作る`<revision>`）ができてから書く**（先に書くとTraefikに`kubernetes service not found`が出る。S9）
- ルーティング（スパイクS1・S8・S9で確定）: 公開・内部とも**`IngressRoute`の自前生成**。TraefikのKnative providerは、router単位でmiddlewareを付けられず、数千件で2コア以上を使い続けて収束が止まる（S4）ため使わない（ADR-0108）。公開ホスト名は`Function.status.hostname`（`<name>-<hash>.<apps-domain>`）を`IngressRoute`の`Host`に書くだけで決まり、Knativeの`config-domain`の規則には依らない
- **Traefik・Knativeの設定（クラスタ共通、`deploy/cluster/knative/`）**: Traefikに内部専用のentryPoint `--entrypoints.fninternal.address=:9082`を足し、`traefik-fn-internal` Service（80→9082）を作る（`fninternal`は公開しない）。**`experimental.knative`・`providers.knative`は有効にしない**。Knativeは`config-network`の`ingress-class`を設定せず（Routeを使わない）、`config-features`に`kubernetes.podspec-runtimeclassname`・`kubernetes.podspec-securitycontext`・`secure-pod-defaults`の`enabled`、`config-autoscaler`に`allow-zero-initial-scale`、`config-observability`にメトリクス用の`prometheus`を設定する（手順は`scripts/spike/faas/setup.sh`の`KNATIVE_PROVIDER=off`）。`config-gc`は既定のままでよい（RouteのないRevisionは対象外）
- 縮退とコールドスタート: scale-to-zeroの猶予時間はクラスタ共通の設定。`minInstances>=1`のFunctionは常駐し、その分Quotaを使う

## 5. 隔離・ネットワーク・Quota

[ADR-0081](../adr/0081-tenant-runtime-pod-isolation-gvisor-pss-networkpolicy-quota.md)を、Functionにも同じ水準で適用する。

- **gVisor・PSS・securityContext**（スパイクS2: 合格）: Knativeの機能フラグ（`kubernetes.podspec-runtimeclassname`、`kubernetes.podspec-securitycontext`、`secure-pod-defaults`）を有効にする。`secure-pod-defaults`が`seccompProfile: RuntimeDefault`・`capabilities.drop: [ALL]`・`allowPrivilegeEscalation: false`・`runAsNonRoot`をuser-containerとqueue-proxyに自動で付けるので、**Reconcilerが書く最小は`runtimeClassName: gvisor`と`securityContext.runAsUser`**（イメージがrootのままだと`CreateContainerConfigError`、`NonRootRequired`に写像する）。`env-*`のadmission（gvisor必須・PSS restricted相当）の下で、queue-proxyを含むPodが起動して`Ready`になった。activator・autoscaler・controllerは`knative-serving` Namespaceで、env Namespaceのポリシーの対象外
- **NetworkPolicy**（Knative有効なクラスタでだけ、`EnvironmentReconciler`が生成。`scripts/spike/faas/knative-netpol.yaml`）: (1) `knative-serving` Namespaceから、FunctionのPodへのingress（activatorがqueue-proxyへ、autoscalerが管理ポートをscrape）。ADR-0081の既定のままだとactivator→Podが遮断され、`Failed to probe clusterIP`で応答が返らない。(2) env Namespaceから`traefik` NamespaceのTraefik Pod（`fninternal`の9082）へのegress（クラスタ内URLでFunctionを呼ぶJob・ディスパッチャ用。既定ではプライベートレンジのegressが遮断される）。これだけはK8sのNetworkPolicyではなく`CiliumNetworkPolicy` `allow-egress-to-own-functions`で、HTTPのHostを自Namespaceの`<id>.<ns>.svc`に限る（他Environmentの Functionを内部経路で呼べないようにする。ADR-0111 Decision 3、DES-04）。queue-proxyから`knative-serving`へのegressは**不要**だった。`allow-ingress-from-traefik`はそのまま
- **Quota**: Function PodとApplication・Build・JobのPodは、同じEnvironmentの`ResourceQuota`を共有する。queue-proxyサイドカーのrequests/limitsはLimitRangeの既定で与える。`maxInstances`を使い切っても超えないよう、Quotaの不足は`Function.status`の`QuotaExceeded`に写像する。**`services`のクォータ（既定20）は、1 Functionが3つのService（公開用のExternalName・Revisionの公開・private）を作るため、Function数の上限を実質3分の1にする**。Environmentあたりのservices上限を引き上げるか、Function数の上限に換算する
- **クォータ（Project単位）**: `project_quotas.kind='function'`を追加する（ADR-0097「クォータと容量」）。`function-admin`が`CreateFunction`で`ReserveQuota(project_id, 'function', 1)`を要求する。クラスタ容量の式では、1 Functionを**Application換算で1単位**として数える（スパイクS4: 1 Functionあたりetcd約94KBで、Application約91KBとほぼ同じ。ADR-0097）。ただしFunctionはKnativeのcontroller・autoscaler・activatorのメモリ（3,000件でcontroller 531Mi・autoscaler 372Mi）とTraefikの`IngressRoute`（Functionごとに2本）にも比例するため、**クラスタあたりのFunction数に暫定上限3,000を別に置く**（`clusters.function_capacity`として予約の時点で強制する。新規Projectの配置は2,400で止める。ADR-0146）。超える分はワークロードクラスタを増やして吸収する（マルチクラスタ、ADR-0097）。ResourceQuotaの`services`は1 Functionで3つ（Revisionの公開Service・private Service・内部の`ExternalName`）を使うので、Function数の上限を実質3分の1にする点も容量に入れる

## 6. 認可

スコープはProject。`OPT_IN`（ADR-0076）。`pkg/authz`の`CheckPermission`を**全RPCの先頭**で呼ぶ（最初のREDテストは認可拒否）。

| 権限キー | 対象操作 |
|---|---|
| `function.functions.read` | GetFunction, ListFunctions |
| `function.functions.create` | CreateFunction |
| `function.functions.update` | UpdateFunction（スケール・スケジュール変更を含む） |
| `function.functions.delete` | DeleteFunction |
| `function.versions.read` | GetFunctionVersion, ListFunctionVersions |
| `function.versions.create` | CreateFunctionVersion, DeployFunction |
| `function.versions.update` | ActivateFunctionVersion（Rollbackを含む）, DeployFunction（`create`と両方が要る） |
| `function.sources.read` | GetFunctionSource（writerティア。コードそのものを返すのでVersionの状態を見る`versions.read`とは分ける） |
| `function.functions.invoke` | **公開エンドポイントの呼び出し**（`IAM`モード、ADR-0111）。`workload-auth`と、Web Consoleの試し実行`InvokeFunction`（ADR-0113）が確認する。Projectスコープ。事前定義ロール`function.invoker`を新設 |

`function-admin`の自己申告RoleBinding（`project.environments.reader`の付与）は、Application Serviceと同じ方式（ADR-0055・ADR-0098）。運営向けは`FunctionPlatformAdminService`（cross-projectの一覧）に置く。

### 6.1 関数からのAPI呼び出し（Workload Identity）

関数は、FunctionごとのK8s ServiceAccountを使って、minerva APIやStorageなどを呼び出せる。仕組みはApplicationと同じ（ADR-0063）で、Function専用の新機構は設けない。

1. FunctionReconcilerがFunctionごとにSAを作り、Pod templateにprojected ServiceAccountToken（`aud`はMinerva platform向けの単一値）を載せる。`automountServiceAccountToken`は`false`のまま
2. 関数コードがそのtokenをIAMの`ExchangeWorkloadIdentityToken`に渡す。IAMはissuer・subject・audienceを検証し、`WorkloadIdentityBinding`で紐付いたMinerva上のServiceAccountとして短命のaccess tokenを発行する
3. 関数はそのaccess tokenをBearerにして呼び出す。受け側は既存の`pkg/authz`の`CheckPermission`で認可する

- **既定は無権限（fail-closed）**。Project管理者が`WorkloadIdentityBinding`とロールを明示的に紐付けるまで、何にもアクセスできない。自動付与はしない
- subjectは`system:serviceaccount:env-<environment_id>:<function-id>`。IAMが組み立て、Function Serviceに所有を確認する（ApplicationのBinding管理RPCと同じ。`CreateWorkloadIdentityBinding`がFunction SAを指せるようにする）
- SAはFunction単位で、Version単位ではない。Versionを切り替えてもSAの権限は変わらない
- 呼び出し認証（`function.functions.invoke`、ADR-0111）とは別の話で、こちらは関数が**外へ**呼ぶ方向
- Orchestratorは`MINERVA_API_URL`（ゲートウェイのorigin。`PLATFORM_GATEWAY_URL`）、`MINERVA_PROJECT_ID`、`MINERVA_ENVIRONMENT_ID`をPodに自動で注入する（ApplicationとJobも同じ）。値はワークロード自身のラベルから決まり、`MINERVA_`接頭辞は予約名として`container.env`とConfigのキーで拒否する（`MINERVA_PROJECT_ID`は常に自分のProjectを指す）。別のProjectを呼ぶ場合は関数コードが対象のProject IDを明示的に渡し、そのProjectにこのService AccountのRoleBindingが要る（無ければIAMが拒否する）
- 交換後access tokenのaudienceには、gateway固定値`minerva-gateway`が含まれる（`HydraExchanger`が`audience=minerva-gateway`を要求する）。projected tokenの`aud`は、Hydraのjwt-bearer grantの要件からHydraのtoken URL（`<IAM_ADMIN_HYDRA_PUBLIC_URL>/oauth2/token`）にする
- 実例: サンプルリポジトリ`minerva-samples`の`functions/minerva-api`（旧`examples/functions/call-minerva-api`）（標準ライブラリだけで交換・キャッシュ・API呼び出しを行うGo）。実Podのprojected tokenでの交換と`ProjectService.GetProject`の呼び出しをローカルdevで確認済み。SDKへ取り込む予定

## 7. API（`paas.function.v1.FunctionService`）

| RPC | 概要 |
|---|---|
| `CreateFunction` / `GetFunction` / `ListFunctions` / `UpdateFunction` / `DeleteFunction` | Function。`ListFunctions`は`pkg/apipage`、informerキャッシュの`project-id`索引から返す（ADR-0082） |
| `CreateFunctionVersion` / `GetFunctionVersion` / `ListFunctionVersions` | FunctionVersion。作成時に`buildRef`の存在と`Succeeded`を検査する |
| `ActivateFunctionVersion` | `activeVersionRef`の書き換え（デプロイ・Rollback）。トラフィック分割がないため、進行中の切り替えがあっても競合しない |
| `DeployFunction` | 便利API。ソース（git/image/inline）と`entryPoint`・`runtime`を受け、Build→FunctionVersion→Activateを一つの操作として開始する。Buildの完了は非同期（`Get`で追う、ADR-0102）。`inline`はWeb Consoleのエディタ・CLIの`--source-dir`用（ADR-0114）で、最大16ファイル・合計64 KiBのUTF-8テキスト、runtimeは`nodejs`・`python`・`go`（Goはユーザー自身のコードを素の`net/http`ハンドラとして書き、Functions Frameworkに依存しないので`go.sum`が要らず64 KiBに収まる。Frameworkを使うGoは`go.sum`が約177 KBになるためgitを使う）。`tarball`はBuild Podが未対応のため`INVALID_ARGUMENT`。公開の`TriggerBuild`は`inline`を拒否する |
| `GetFunctionSource` | inlineソースで作ったVersionのコードを返す（ADR-0114）。`function_version_id`が空なら現在のVersion。`FunctionVersion.buildRef`→`Build.spec.source.inline`を読む。inlineでないVersionは`FAILED_PRECONDITION`。`function.sources.read` |
| `InvokeFunction` | Web Consoleの試し実行と、MCPのツール（`mcp:write`が必要。ADR-0113と2026-12-14の追記）用。ブラウザからは公開エンドポイントを直接呼べない（CORS・TLS・到達性・監査）ため、function-adminが`status.hostname`の公開エンドポイントへ1回HTTP呼び出しをし、呼び出し元の`Authorization`を転送する（`PUBLIC`には付けない）。`function.functions.invoke`で認可し、Functionの非2xxはRPCの失敗にせず`status_code`で返す。本文は要求・応答とも1 MiB、リダイレクトは追わない。`FUNCTION_ADMIN_INVOKE_ADDR`未設定なら`FAILED_PRECONDITION`。CLIの`functions invoke`は従来どおり公開エンドポイントを直接呼ぶ（ADR-0111） |

## 8. 横断的関心事

- **監査ログ**: `function.functions.create/update/delete/deploy`、`function.versions.create`、`function.versions.activate`。`pkg/auditlog`の既存パターン
- **通知**: デプロイ成功・失敗は`FunctionReconciler`（orchestrator）から`pkg/platformevents`で送る（送信元はorchestratorの信頼済みSA）。`payload`に`function_id`・`function_version_id`・`environment_id`を含める（ADR-0102）
- **ログ・メトリクス**: Podのラベル`paas.dev/workload-kind=function`・`paas.dev/workload-id=<function-id>`で、既存のWorkload Observability（ADR-0079）のログ収集に載る。メトリクスは`workload_kind=function`の固定PromQLテンプレートを追加する（スパイクS2・S3で確認）。**Knative 1.23は既定でメトリクスを出さない**ので、`config-observability`の`metrics-protocol`・`request-metrics-protocol`を`prometheus`にする（反映は**新しいRevision**から。既存のPodは変わらない）。queue-proxyの系列は`kn_serving_invocation_duration_seconds_{bucket,count,sum}`（ラベルは`http_response_status_code`のみ）、`http_server_request_duration_seconds_*`、`http_server_{request,response}_body_size_bytes_*`で、**ラベルにFunction名・Revision名が無い**。scrape時にPodのラベル（`serving.knative.dev/service`＝`<function-id>`）をrelabelして`workload_id`を付ける方式が簡単（`target_info`とのjoinでも可）。取得は`Accept: text/plain`でPodの`:9091/metrics`（`:9090`は空。ポートは実装時に再確認）。`workloadobs`のAPI側の変更はテンプレートの追加のみ
- **Project削除**: Namespace削除（Environment単位）に含まれる。`Function`にApplicationへのownerReferencesは付けない。`handles_project_deletion`は不要（クォータの解放のみProject Service側で行う）
- **呼び出し認証（ADR-0111）**: 既定の`IAM`モードでは、4章の`IngressRoute`に`workload-auth`へのForwardAuthを付ける（順序: レート制限 → ボディ上限 → ForwardAuth）。`workload-auth`は`pkg/tokenverify`でBearerのHydra JWTをローカル検証し、`pkg/authz`の`CheckPermission(function.functions.invoke)`を短TTL（暫定30秒）でキャッシュして確認する。成功時は`X-Minerva-Principal-Id`を付与（クライアントの同名ヘッダーは上書き）。401（トークンなし・不正）・403（権限なし）、`workload-auth`停止時はfail-closed。認証がactivatorの手前なので、未認証のリクエストはscale-to-zeroのFunctionを起こさない（スパイクS8: 未認証→401、権限なし→403、22回拒否してもPodは0のまま、許可で0→1）。`PUBLIC`のFunctionにはForwardAuthを付けない。クラスタ内URL（`function-invoker`・ディスパッチャ）は認証せず、境界はEnvironment（ADR-0081）。Traefikへの接続方式は**`IngressRoute`の自前生成に確定**（4章）。ForwardAuthのhop自体の追加遅延は、busyboxのCGIで代用した計測では認証なしと同じ（p50 8ms・p95 10ms）で計測限界以下。本物の`workload-auth`（JWKS検証・`CheckPermission`のキャッシュミス・ワークロードクラスタ→Platformの経路）の遅延は未測定
- **セキュリティ**: リクエスト本文の上限（10MiB）・レート制限（クライアントIPあたり100 req/s、burst 200）はTraefikのmiddleware（`<function-id>-bodylimit`・`-ratelimit`）で公開routeに共通に掛ける（暫定値）。Knativeのactivatorが共有コンポーネントになる。スパイクS6（victimを順次呼びながら、隣のFunctionに並列60〜200を45秒）では、victimのp95が10ms台→20ms台（+12ms程度）に増えたが、エラーはなく、影響は限定的。**テール悪化の条件と対策は切り分けていない**（共有するのはactivator・Traefik・ノードのCPU。activatorを3台にすると悪化したが、起動直後で比較が無効）。activatorのHPAの既定は1〜20台でCPU 100%、スケールはFunction数ではなくリクエスト負荷で決まる

### 8.1 PubSubトリガーの規模・接続数・冪等性（ADR-0110 Phase 10）

`function-trigger-dispatcher`（`services/function/trigger`）の現状の振る舞いと、利用者が前提にしてよいこと。

**配信の保証は少なくとも1回（at-least-once）**。同じメッセージが複数回届きうるので、Functionは冪等に書く。

- 再配信が起きる場合: 2xx以外のレスポンス、リダイレクト（追わずに失敗扱い）、呼び出しのタイムアウト（`..._CALL_TIMEOUT`、既定60秒。scale-to-zeroからのコールドスタートも含む）はNak（`..._NAK_DELAY`、既定5秒後に再配信）。2xxを返してもAckが失敗した場合、dispatcherの再起動・切り替え中に処理中だった場合、`ack_wait`を超えた場合は、Consumerが再配信する。`max_deliver`を超えたメッセージは配信されなくなる（PubSub側のadvisoryのみで、dispatcherは検知しない）
- 重複の判定には`ce-id`を使う。値は`<topic>/<JetStreamのstream sequence>`で、再配信されても変わらない。`ce-source`は`/projects/<project_id>/topics/<topic>`
- **順序は保証しない**。1 triggerの配信は1件ずつ順番に行うが、Nakされたメッセージは後から再配信されるため、後続のメッセージを追い越す
- `batchSize`（1〜100）は1回のPull数で、並列度ではない。Pullした分は1件ずつ処理するので、`batchSize × 呼び出しの所要時間`がSubscriptionの`ack_wait`を超えると、まだ処理していないメッセージが再配信される（重複が増える）。呼び出しが遅い関数は`batchSize`を小さくするか、`ack_wait`を長くする
- 1 triggerのスループットは`1 / 呼び出しの所要時間`が上限。足りない場合は別のSubscriptionを作って別のtriggerにする（同じSubscriptionを2つのtriggerには使えない。Consumerの競合を避けるため、API側で拒否する）
- **triggerの状態**: dispatcherは`Function.status.triggers[]`（`name`・`state`・`message`・`lastTransitionTime`・`lastDroppedTime`）に書き、APIの`Function.trigger_statuses`、CLIの`functions get/list`（`TRIGGERS`列）、Web Consoleの一覧に出る。`state`は`Running`（Consumerを開いてPullしている）、`SubscriptionNotFound`（その名前のACTIVEなTopic/Subscriptionが無い。作れば自動で`Running`になる）、`Error`（PubSub ServiceやNATSに繋がらないなど。再試行中）。`message`は固定の短い文で、内部のエラー文は載せない。`lastDroppedTime`は、メッセージが`max_deliver`回の配信を使い切って捨てられた最後の時刻（その配信がNakだったとき、dispatcherが記録する）。報告のないtrigger（作成直後）は状態を持たない。dispatcherは状態が変わったときだけ書く（再試行のたびには書かない）。specから消えたtriggerの古い状態はAPIが返さない。RBACは`functions`のget/listと`functions/status`のpatchのみ

**接続数**。triggerごとにNATSへの接続とuser JWTを1つ持つ（共有・プーリングなし）。

- 1つのProjectのAccountの`conn`上限（[pubsub-service-design.md](./pubsub-service-design.md)の静的上限）を、そのProjectのPubSub利用者全員とtriggerが分け合う。上限に当たると、そのtriggerの接続が失敗し、`..._RETRY_DELAY`（既定30秒）ごとに再試行する（他のtriggerや利用者の接続を奪うことはない）。Functionあたりのtriggerは最大10件
- 資格情報の更新（TTL1時間、失効10分前）は、古い接続を閉じてから新しいNKeyで取り直して接続し直す（接続が重ならないので、更新で`conn`が一時的に増えることはない）。切り替えの間にPull済みで未処理のメッセージは`ack_wait`後に再配信される
- 現在の接続数はPubSubの使用量API（Account単位の`conns`）で見える。dispatcherのメトリクスにtriggerの数や接続数のゲージはまだない

**シャーディング（スケール）**。dispatcherは各ワークロードクラスタに**1レプリカ固定**で、そのクラスタのすべてのFunctionのtriggerを1プロセスの中で処理する（triggerごとにgoroutineを1つ）。2レプリカにすると同じConsumerを奪い合うため、Helmでもreplicasを固定している（リーダー選出もしていない）。

- 利用者から見た影響: dispatcherが落ちている間は、メッセージがConsumerに溜まるだけで失われない。復旧後に配信が再開する（Functionのscale-to-zeroとは独立）
- 容量の目安は未計測（Phase 9）。1プロセスで捌くtrigger数の上限は、メモリとgoroutine・接続の数で決まる。上限を超える場合の分割（Function/Namespaceの集合ごとにdispatcherを分ける、またはConsumerをHash分割する）は、実測してから決める。Project内のtrigger数とクラスタ内のFunction数の上限（3,000暫定）から見積もると、最悪で数千接続になる
- 新しいTriggerの反映は`..._SYNC_INTERVAL`（既定15秒）ごとの全Namespace列挙で行うため、追加・変更の反映に最大その時間がかかる

## 9. 自前データプレーン（代替案）の骨子

ADR-0108の合否基準を満たせない場合に備え、代替案2の骨子だけ残す。実装はしない。

- `FunctionReconciler`が`Deployment`（`replicas`は`minInstances`〜`maxInstances`）と`Service`を生成する。CRD・API・認可・ビルド・ホスト名は本設計のまま変わらない
- クラスタ共有の`function-gateway`（Go、Traefikの背後）が、ホスト名からFunctionを引いてリクエストを保持し、レプリカ0なら`scale`サブリソースを1に上げて、readyになるまで待ってプロキシする。同時実行数はゲートウェイが数え、HPAのカスタムメトリクスではなくゲートウェイから直接レプリカ数を決める
- 変わるのは`FunctionReconciler`の生成物とデータプレーンのみ。CRDの形を保つことが、この切り替えを安く済ませる条件になる

## 10. リポジトリ構成への追加

```
cmd/function-admin/
services/function/                 # gRPC、CRD翻訳、クォータ確保、ホスト名検査
services/orchestrator/function_*.go    # FunctionReconciler
cmd/workload-auth/                 # ForwardAuth（services/workloadauth）
cmd/function-invoker/              # スケジュール呼び出し（services/function/invoker）
cmd/function-trigger-dispatcher/   # PubSubトリガー配信（services/function/trigger）
proto/paas/function/v1/function.proto
apis/paas/v1beta1/function_types.go   # Function / FunctionVersion
pkg/workloadid/                    # fn- / fnv- プレフィックスの追加
deploy/helm/function/              # function-admin・dispatcher（workload-authは deploy/helm/workload-auth/）
deploy/function/                   # RBACの素のYAML
deploy/cluster/knative/                    # Knative Serving（serving-core）と、Traefikの内部entryPoint（fninternal）の設定
```

## 11. 他サービスとの関係

| 相手 | 関係 |
|---|---|
| Project Service | サービス有効化、`GetEnvironment`、`ReserveQuota`（kind=function）、`cluster_id` |
| IAM | 権限の`DescribeCatalog`登録、`CheckPermission`、WorkloadIdentityBinding |
| Build Service | `Build`の作成・参照（`buildEnv`の追加）。保持GCの参照元にFunctionVersionを追加 |
| Config Service | `FunctionVersion.configRef`（ConfigRevision） |
| Container Registry | Buildのpush先。ワークロードクラスタからのpull |
| Routing Service | Functionからは依存しない。カスタムドメインはRoutingが`targetRef`でFunctionを参照する（ADR-0112）。Project削除の順序のため、Routingが`function`にSOFT依存を申告する |
| PubSub Service | ディスパッチャが`IssueCredentials`を使う。有効化時に`pubsub.subscriber`を自己付与するため、`pubsub`にHARD依存を申告する。`build`はSOFT（ソースビルドの削除順序のみ） |
| Workload Observability | `workload_kind=function`のPromQLテンプレート追加 |
| Audit / Notification | 送信側 |
| Web Console / CLI / SDK / MCP | Functionsタブ、`minerva functions ...`、SDK、MCPツール、docs-portalの自動反映 |

## 12. 未決定・要検討事項

スパイクで解決した項目（S1・S2・S3・S5・S7、S8の(a)(b)）は、結果を各章に反映した（詳細は[function-spike-plan.md](../spikes/function-spike-plan.md)）。コールドスタートはgVisorで中央値1.23秒・p95 1.38秒（runcは1.10秒・1.18秒、イメージはノードにキャッシュ済み。初回のpullは含まない）で、暫定の上限（中央値5秒）に十分収まる。ランタイムはNode.js・Python・Goで確定。残りは次のとおり。

- **クラスタあたりの収容数（スパイクS4のG4・S9）**: **暫定上限は3,000 Function**で、超えたらワークロードクラスタを増やす（マルチクラスタ、ADR-0097）。実測できたのはWSL2 11GBのホストで、`Configuration` 3,000件（約22分で収束、静定後のTraefikは1m・498Mi、controller 531Mi・autoscaler 372Mi・activator 165Mi）と、IngressRoute約2.2万本（Traefik 1.1GiB、反映約3秒、1本を毎秒更新で約0.65〜1.0コア、再起動12秒）まで。**Function 10,000件そのものの実測は32GB級のホストが要り未実施**（`scripts/spike/faas/s9-configuration-only.sh create 0 10000`）。その結果で上限とKnativeのcontroller・autoscalerのメモリlimit・requestを決める。初回のS4の「APIサーバー飽和・controllerクラッシュ」は、ホストのメモリ枯渇が原因で、専用クラスタでは再現しなかった
- **Revisionの自前削除とconfig-gcの組合せ**（S9）。保持数を超えたRevisionの削除が漏れないこと（etcdとKnativeのメモリの漏れ）を、テストと監視で押さえる。`Configuration`のstatusが`ImagePullBackOff`・`NonRootRequired`等を`Service`と同じ形で出すか
- **ForwardAuth先の本物の遅延と、呼び出しトークンのaudience**（スパイクS8の(c)(d)）。Function用audienceのトークンをWorkload Identity交換とHydraのclient設定で発行できるか、`workload-auth`の実装と合わせて確認する
- **activator増設のnoisy neighborへの効果**（S6）。新しいPodの起動直後でない状態で再測定する
- **Build PodのNetworkPolicyの下でのビルド**（S5）。スパイクではビルド用Namespaceにポリシーを付けておらず、パッケージレジストリへのegressは未確認
- **Knativeのバージョン固定とアップグレード方針**（`Configuration`を単体で使う構成はKnativeの標準的な使い方から外れるので、アップグレードごとに回帰確認する。スパイクはKnative v1.23.0・Traefik v3.7.13・chart 41.6.0）
- Versionごとのcanaryが必要になった場合の扱い（`Service`のRouteを使わないので、`IngressRoute`の重み付けで実現する。v1では見送る）
- 呼び出し認証（ADR-0111）の未確定事項: 呼び出しトークンのaudience（gateway固定値との関係、Workload Identity交換での発行）、マルチクラスタでの`CheckPermission`の遅延とキャッシュ命中率、第三者Webhook向けの署名検証（APIキー等）の需要
- カスタムドメインの実機確認（ADR-0112。IAMモードでの`acme-challenge`、`status.route`の`nil`化に伴う`IngressRoute`削除、バージョン切替時の欠落）
- PubSubトリガーのディスパッチャ: 配信保証・接続数・シャーディングの現状は8.1。未決定は、1プロセスで捌くtrigger数の実測値、上限超過時の分割方式、Account `conn`共有方式（triggerをまたぐ接続の共有）、Subscription不在のFunctionステータスへの露出
