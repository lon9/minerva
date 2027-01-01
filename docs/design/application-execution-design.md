# アプリケーション実行基盤 設計（Application / Build / Release / Orchestrator）

[control-plane-architecture.md](../architecture/control-plane-architecture.md) 8章で「未着手」として残っていたApplication Service・Build Service・Release Service・Orchestrator（K8s Controller）の詳細設計をまとめる。この4サービスは実装済みの他サービス（IAM/Project/Organization/Audit/Notification）と異なり、**CRDが正（ADR-0003）**のモデルで動作する点が最大の違いであり、本ドキュメントではその一貫性を軸に設計する。

実装済み（CaaS本体。進捗は[application-execution-implementation-todo.md](../todo/application-execution-implementation-todo.md)を正とする）。2026-09-28、Workload Identity federation・将来のFaaS方針を追加設計し（[ADR-0063](../adr/0063-workload-identity-federation-consolidated-in-iam.md)・[ADR-0064](../adr/0064-faas-as-separate-function-crd-caas-first.md)）、続けて残っていた未決事項の大半を解決した（[ADR-0066](../adr/0066-storage-service-assumes-role-with-own-credentials-not-webidentity.md)〜[ADR-0070](../adr/0070-build-execution-pod-sandbox-mandatory-gvisor.md)、10章参照）。

2026-09-29、**Storage ServiceとContainer Registryを本ドキュメントから独立した文書に分離した**。Storage ServiceはEnvironmentから独立してBucketを独立したProjectスコープのCRDに改め（[ADR-0072](../adr/0072-bucket-as-independent-project-scoped-crd-decoupled-from-environment.md)）、コンテナレジストリもApplication実行基盤から独立してIAM連携のトークン認証でユーザーに直接公開する方針に改めた（[ADR-0073](../adr/0073-container-registry-as-independent-project-scoped-service-with-token-auth.md)）ため。設計は[storage-service-design.md](./storage-service-design.md)・[container-registry-design.md](./container-registry-design.md)を参照する。本ドキュメントに残るのは、それらを利用する側（Build・Orchestrator・Workload Identity）との接点のみ。実装可能な単位への分解は[application-execution-implementation-todo.md](../todo/application-execution-implementation-todo.md)を参照。

## 1. スコープ方針

| 対象 | 扱い |
|---|---|
| Application / Build / Release / Environment | 本設計の対象。いずれもK8s CRDとして表現し、対応するgRPCサービスはCRDへの薄い翻訳層とする |
| Namespace（Environmentの実体） | 本設計の対象。[ADR-0059](../adr/0059-environment-crd-for-namespace-bootstrap.md)の通りEnvironment CRD経由でOrchestratorが払い出す |
| ロールアウト戦略（Canary。Blue/Greenは実機検証で成立せず対象外） | 本設計の対象。[ADR-0071](../adr/0071-flagger-for-release-rollout-with-traefik-ingressroute.md)の通り最初からFlaggerに委譲する（ADR-0060の自前実装方針はsupersede済み） |
| Config/Secrets Service | **本設計の対象**（2026-09-29、[ADR-0078](../adr/0078-pod-template-in-release-spec-and-environment-scoped-config-crd.md)）。EnvironmentスコープのConfigRevision CRD＋K8s Secretで持ち、外部シークレットマネージャは導入しない（3.5節）。なおストレージ資格情報は[ADR-0063](../adr/0063-workload-identity-federation-consolidated-in-iam.md)によりConfig/Secrets Service経由の静的注入を必要としなくなった |
| Workload Observability Service（ログ・メトリクス参照） | **独立文書に分離**（2026-09-29、[workload-observability-design.md](./workload-observability-design.md)・[ADR-0079](../adr/0079-workload-observability-service-victorialogs-and-fixed-metrics.md)）。Application/Function共通の参照口として`services/workloadobs`を新設し、ログはVictoriaLogs（7日）、メトリクスは固定PromQLテンプレートのみ。本設計との接点は、Orchestratorが生成するリソースへの`paas.dev/workload-kind`・`paas.dev/workload-id`ラベル付与のみ |
| Storage Service（`storage-admin`/`storage-controller`） | **独立文書に分離**（2026-09-29、[ADR-0072](../adr/0072-bucket-as-independent-project-scoped-crd-decoupled-from-environment.md)）。[storage-service-design.md](./storage-service-design.md)を参照。本設計との接点は、Build CRDの`tarballObjectRef`・Buildログの退避先（3.3節）、Workload Identity経由の資格情報取得（6章）のみ |
| Container Registry（`registry-admin`、zot） | **独立文書に分離**（2026-09-29、[ADR-0073](../adr/0073-container-registry-as-independent-project-scoped-service-with-token-auth.md)）。[container-registry-design.md](./container-registry-design.md)を参照。本設計との接点は、Buildのpush先（`Build.status.imageRef`、3.3節）とBuildのpush資格情報（[ADR-0069](../adr/0069-build-push-credentials-isolated-in-separate-container.md)）のみ |
| Routing Service（カスタムドメイン・TLS証明書） | **本設計のスコープ外・別設計（実装済み、2026-10-12時点で本番Helmのみ未着手）**（[routing-service-design.md](./routing-service-design.md)、[ADR-0103](../adr/0103-routing-service-claims-in-postgres-realization-via-customdomain-crd.md)〜[ADR-0105](../adr/0105-custom-domain-tls-per-domain-cert-manager-http01.md)、2026-10-09、proposed）。既定ホスト名とワイルドカードTLSはv1の対象、[ADR-0080](../adr/0080-tenant-default-hostname-and-wildcard-tls-on-dedicated-entrypoint.md)、5章）。v1のTraefik `IngressRoute`（[ADR-0071](../adr/0071-flagger-for-release-rollout-with-traefik-ingressroute.md)）はOrchestratorがApplication名から機械的に生成する既定ルールのみ |
| Metering/Billing Service | **スコープ外** |
| FaaS（Function CRD） | **スコープ外・別設計**（2026-10-12、[function-design.md](./function-design.md)、[ADR-0108](../adr/0108-faas-runtime-knative-configuration-with-self-generated-ingressroute.md)〜[ADR-0110](../adr/0110-function-triggers-http-and-schedule-first-pubsub-via-dispatcher.md)、proposed）。本設計との接点は、`Build.spec.buildEnv`の追加、Buildの保持GCの参照元にFunctionVersionを加えること、`orchestrator`への`FunctionReconciler`の追加 |
| Build実行環境の詳細（Buildpacks/Kanikoの具体的な起動パラメータ） | 本設計では「Build CRDのspec/status」までを扱い、実行Podのビルド設定詳細は実装時に決定する |

## 2. サービス構成（プロセス分離）

| プロセス | 責務 |
|---|---|
| `application-admin`（`services/application`） | Application CRDへのCRUD、Environment CRDのensure（[ADR-0059](../adr/0059-environment-crd-for-namespace-bootstrap.md)） |
| `build-admin`（`services/build`） | Build CRDへのCRUD（Trigger/Get/List） |
| `build-controller`（`services/build`の別プロセス、`cmd/build-controller`） | Build CRDをwatchし、Buildpacks/rootless BuildKit（[ADR-0091](../adr/0091-buildkit-rootless-replaces-kaniko-and-env-namespaces-enforce-baseline.md)）の実行Podを起動・完了待ち |
| `release-admin`（`services/release`） | Release CRDへのCRUD（Create/Get/List）と、Application CRDの`activeReleaseRef`書き換え（Promote/Rollback） |
| `orchestrator`（`services/orchestrator`、controller-runtime） | `EnvironmentReconciler`・`ApplicationReconciler`の2つのreconcilerを持つ単一プロセス（5章）。Application用K8s ServiceAccountの自動生成・Projected Token投影（[ADR-0063](../adr/0063-workload-identity-federation-consolidated-in-iam.md)）もここで行う |

Storage Service（`storage-admin`/`storage-controller`）とContainer Registry（`registry-admin`）は本ドキュメントのプロセス構成に含めない（独立文書、[storage-service-design.md](./storage-service-design.md)・[container-registry-design.md](./container-registry-design.md)）。`EnvironmentReconciler`・`ApplicationReconciler`を持つOrchestratorは、いずれのサービスも知らない。

Build実行（`build-controller`）を`build-admin`から分離するのは、IAM Admin/Authz分離・Audit Admin/Writer分離と同じ理由（gRPC CRUD層とジョブ実行/reconcileという性質の異なる処理を分ける）による。Application/Release ServiceはIAM/Audit級の高頻度ホットパスをまだ持たないため単一プロセスとする（YAGNI、既存サービスと同じ判断基準）。

## 3. CRDスキーマ

いずれも`paas.dev/v1beta1`グループ。Namespace-scopedなものはEnvironmentごとのNamespace（3.0節）に配置される（[ADR-0059](../adr/0059-environment-crd-for-namespace-bootstrap.md)）。

### 3.0 K8sリソースの命名制約

K8sのリソース名は種類ごとに文字種・長さの制約が異なり、ここを誤るとreconcileが恒常的に失敗する。

- **Namespace名は`env-<environment_id>`とする**（[ADR-0059](../adr/0059-environment-crd-for-namespace-bootstrap.md) Decision 1）。Project Serviceの`environments.name`は文字種・長さの制約がないTEXTで（`db/project/migrations/000002_create_environments.up.sql`）、`UNIQUE (project_id, name)`は大文字小文字を区別する。`project_id`（UUID、36文字）と組み合わせるとNamespace名（DNS-1123ラベル、63文字以内）に収まらない場合があり、正規化すると`Prod`/`prod`のような別Environmentが衝突し、同名で再作成するとTerminating中の旧Namespaceとも衝突する。`environment_id`（UUID）は不変かつ一意で、`env-`を付けても40文字に収まる。`project_id`はlabel（`paas.dev/project-id`）、Environment名はannotation（label値の文字種制約を受けないため）に持たせる
- **Service名はDNS-1035ラベル**（英小文字始まり、63文字以内）でなければならない。UUIDは数字で始まりうるため、そのままでは使えない。`application-id`/`release-id`は、Service名・label値（63文字以内）・Deployment名`<application-id>-<release-id>`のいずれにもそのまま使える形式で払い出す（例: 英小文字のプレフィックス＋短いID）。形式は`<prefix>-<10桁の[a-z0-9]>`（`app-`/`rel-`/`bld-`、計14文字）で、`pkg/workloadid`が払い出す（2026-09-30決定）

### 3.1 Environment（cluster-scoped）

```yaml
apiVersion: paas.dev/v1beta1
kind: Environment
metadata:
  name: env-<environment_id>          # Namespace名と同一（3.0節）
  labels: {paas.dev/project-id: <project_id>}
spec:
  projectID: string
  environmentID: string
  quota:                            # (2026-09-29追加) ADR-0081。任意。運用者のみが上書きでき、未指定ならプラットフォーム既定値（Helm values）
    requestsCPU: string
    requestsMemory: string
    limitsCPU: string
    limitsMemory: string
    pods: int32
    services: int32
    secrets: int32
    configMaps: int32
    requestsEphemeralStorage: string
    limitsEphemeralStorage: string   # (2026-10-24追加) ノイジーネイバー対策。既定40Gi
  autoActivate: bool                # (2026-09-29追加) ADR-0084。既定false。trueの場合、webhook起点のReleaseをactiveReleaseRefへ自動で切り替える（ロールアウトはFlagger canaryに従う）
status:
  namespaceCreated: bool
  conditions: [{type: NamespaceReady, status, reason, message}]
```

（2026-09-29）Environmentはバケットに関与しない。バケットは独立した`Bucket` CRDで、Environmentの作成・削除とライフサイクルを共有しない（[storage-service-design.md](./storage-service-design.md) 3章。[ADR-0072](../adr/0072-bucket-as-independent-project-scoped-crd-decoupled-from-environment.md)が[ADR-0065](../adr/0065-bucket-creation-owned-by-environment-reconciler-versioning-for-overwrite-protection.md) Decision 1を置き換え）。

### 3.2 Application

```yaml
apiVersion: paas.dev/v1beta1
kind: Application
metadata:
  name: <application-id>
  namespace: env-<environment_id>
spec:
  displayName: string
  kind: Web | Worker                # (2026-09-29追加) ADR-0085。既定Web・作成後不変。WorkerはIngressRoute/Canary/hostnameを持たず、portは任意（指定時のみClusterIPのServiceだけを持つ。ADR-0177）・rolloutStrategyはRollingUpdateのみ
  name: string                      # (2026-11-01 slugから改名) ADR-0080・ADR-0130。DNS-1035ラベル・40文字以内・Environment内でFunctionと共有して一意・作成後不変。web/workerとも必須。webでは既定ホスト名の素。Application CRDでは`spec.name`と`paas.dev/name`ラベル
  scaling:
    minReplicas: int32
    maxReplicas: int32
    metric: cpu | memory            # v1はこの2つのみ。customはYAGNIで見送り
    targetUtilization: int32
  resources:
    requests: {cpu: string, memory: string}
    limits:   {cpu: string, memory: string}
  activeReleaseRef: string          # 空なら未デプロイ。Promote/Rollbackはいずれもここの書き換えのみで表現する
  suspended: bool                   # (2026-09-29追加) ADR-0086。既定false。trueで`Canary.spec.suspend: true`とし、primary Deploymentを0レプリカにする（Canary CRDの削除・再作成は使わない、スパイク項目9。Service/IngressRouteは残す）。自動scale-to-zeroは採らない
  autoBuild: {enabled: bool, branch: string, credentialRef: string}  # (2026-09-29追加) ADR-0084。git pushのwebhookでBuild（と、既存ReleaseがあればRelease）を自動作成。本番反映はEnvironment.spec.autoActivate（既定false）
status:
  observedGeneration: int64
  conditions: [{type: Ready|Degraded, status, reason, message}]
  currentReleaseRef: string         # Orchestratorが実際に反映済みのRelease。activeReleaseRefと一時的にずれうる
  readyReplicas: int32
  serviceAccountName: string        # (2026-09-28追加) ADR-0063。Orchestratorが自動生成するK8s ServiceAccount名
  hostname: string                  # (2026-09-29追加) ADR-0080。<name>-<hash>.<apps-domain>。作成時にApplication Serviceが記録し不変。label paas.dev/hostnameにも付与
```

Orchestratorが生成するDeployment/Service/IngressRoute/HPA/ServiceAccount/Flagger Canaryは、すべてApplication CRDを`ownerReferences`に持たせる。DeleteApplicationはApplication CRDを削除するだけで、配下のワークロードはK8sのガベージコレクションで消える（Orchestratorに削除専用のロジックを持たせない）。

（2026-09-28追加）Orchestratorは`ApplicationReconciler`がDeploymentを生成する際、Applicationごとに専用のK8s ServiceAccountを自動生成し、PodSpecへ指定してProjected ServiceAccountTokenをマウントする（[ADR-0063](../adr/0063-workload-identity-federation-consolidated-in-iam.md)）。既定は無権限（fail-closed）で、Storage/RPCアクセスにはProject管理者がIAM側でWorkloadIdentityBindingとRoleBindingを明示的に作る必要がある。

（2026-10-21追加）Orchestratorは、ワークロードが自分のProjectとAPIの場所を知るための環境変数`MINERVA_API_URL`（`PLATFORM_GATEWAY_URL`、必須）・`MINERVA_PROJECT_ID`・`MINERVA_ENVIRONMENT_ID`を、Application・Function・JobのPodへ注入する（値はワークロード自身のラベルから決まる）。`MINERVA_`接頭辞は予約名で、`container.env`とConfigのキーに使うと`InvalidArgument`になる。別Projectを呼ぶのは呼び出し側が明示的にProject IDを渡す形で、そのProjectにService AccountのRoleBindingが要る。

### 3.3 Build

```yaml
apiVersion: paas.dev/v1beta1
kind: Build
metadata:
  name: <build-id>
  namespace: env-<environment_id>
spec:
  applicationRef: string                   # 任意（2026-09-29、ADR-0073）。Applicationを作らずにBuild単体でイメージを作れる
  destination:
    repository: string                     # push先リポジトリ名。<project_id>/はサーバー側で付与。applicationRefがありdestination省略時は<application-id>
  source:
    type: Git | Tarball | Image
    git: {url: string, ref: string, credentialRef: string}  # type=gitの場合のみ。credentialRefは任意でGitCredentialのID（2026-09-29、ADR-0084）。urlはhttps/sshのみ
    tarballObjectRef: string               # type=tarballの場合のみ。Storage Service（ADR-0061）上のオブジェクト参照
    existingImage: string                  # type=imageの場合のみ。ビルド自体をスキップ。レジストリは許可リスト（既定は自レジストリのみ）に限り、Build時にダイジェストへ解決して固定（ADR-0088）
  builder: Buildpacks | BuildKit
  timeoutSeconds: int32                    # (2026-09-29追加) ADR-0083。任意。既定30分、上限60分。Podの`activeDeadlineSeconds`で強制
status:
  phase: Pending | Running | Succeeded | Failed
  imageRef: string          # 成功時のイメージダイジェスト
  resolvedCommit: string    # (2026-09-29追加) ADR-0084。type=gitでrefを解決したコミットSHA
  logsRef: string           # ログの格納先参照。Storage Serviceの内部システムバケットへの退避先（10章で決定済み）
  startTime: timestamp
  completionTime: timestamp
```

`existingImage`の場合もBuild CRDを経由させ、Release側からの参照経路を`buildRef`一本に統一する（Releaseが直接イメージ参照を持たないようにし、Build履歴を一貫させる）。

**動かないカナリアの扱い（2026-12-23決定、ARCH-L16）**: カナリアの`status.lastTransitionTime`が30分（`CANARY_STALL_TIMEOUT`、chartの`canaryStallTimeout`）変わらなければ、Releaseを`Failed`（理由`RolloutStalled`）にして通知する。Flaggerが止まると、ほかに進行中を終える手段が無いためである。トラフィックの分割は変えない。Flaggerが戻ってカナリアが進めば、その結果を反映する。30分は、Releaseが`RollingOut`に入った時刻（`status.progressingSince`）とカナリアが最後に動いた時刻の新しい方から数える。理由がワークロードの診断（イメージ取得失敗など）なら、その理由は残す。Flaggerが終えた後のprimaryの復旧待ちは数えない。前のロールアウトの結果かどうかは、`status.rolloutStartedAt`（直前にActiveだったReleaseの再開では更新しない）より前に動いたかで判定する。

**保持・後始末・上限（[ADR-0083](../adr/0083-release-build-retention-gc-and-build-limits.md)）**: (1) Releaseは`activeReleaseRef`・`RollingOut`・直近10件（`RELEASE_RETENTION_COUNT`）を残し、古い`Superseded`/`Failed`を`ApplicationReconciler`が削除する。(2) 保持中のReleaseが参照するBuildは削除せず、それ以外の完了済みBuildは7日（`BUILD_CONTROLLER_UNREFERENCED_TTL`）で`build-controller`が削除する（削除直前にキャッシュを通さずReleaseの参照を再確認、`CreateRelease`は作成後にBuildの存在を再確認）。(3) pushするタグは`build-<build_id>`で、Build削除時にBuildが押したタグだけを`DeleteTag`で消す（zotのGCが回収。`source.type=image`のBuildや利用者のタグは消さない）。ログは内部バケットのオブジェクトをfinalizerで削除し、後始末が5分失敗したらfinalizerを外して漏れをメトリクスに出す。(4) `Release`と`applicationRef`付きの`Build`にApplicationへのownerReferencesを付け、`DeleteApplication`でK8sのGCが消す。(5) Buildの上限: Environmentあたり同時2・全体10・待ち＋実行の合計20（超過は`RESOURCE_EXHAUSTED`）、タイムアウト既定30分・上限60分、Build Podのrequests 500m/1Gi・limits 2CPU/4Gi/一時ストレージ10Gi（Environmentの`ResourceQuota`をアプリと共有、不足時は`QuotaExceeded`）。値はすべてプラットフォーム設定

### 3.4 Release（specは作成後不変）

```yaml
apiVersion: paas.dev/v1beta1
kind: Release
metadata:
  name: <release-id>
  namespace: env-<environment_id>
spec:
  applicationRef: string
  buildRef: string
  container:                        # (2026-09-29追加) ADR-0078。Podの起動定義はReleaseに置き、Rollbackで一緒に戻す
    port: int32                     # kind=webでは必須、workerでは任意（クラスタ内のTCPポート。ADR-0177）
    command: [string]
    args: [string]
    env: [{name: string, value: string}]   # 非機密のリテラルのみ。シークレットは不可
    readinessProbe: {type: HTTP|TCP|Exec, path: string, initialDelaySeconds, periodSeconds, failureThreshold}   # 省略時はportへのTCPチェック
    livenessProbe: {同上}           # 任意
  configRef: string                 # 任意。同一NamespaceのConfigRevision名（3.5節）。同名キーはcontainer.envが優先
  rolloutStrategy:
    type: RollingUpdate | Canary       # BlueGreenはFlagger(Traefik provider)で成立しないため設けない（スパイク項目5）
    canarySteps: [{weight: int32}]   # type=Canaryの場合のみ。Flagger CanaryのstepWeightsへ写像（5章）
    analysis: {enabled: bool, profile: string}   # プラットフォーム定義のMetricTemplateプロファイル名。任意のPromQLは不可（ADR-0071）
status:
  phase: Pending | RollingOut | Active | Superseded | Failed
  trafficPercentage: int32          # Flagger Canaryのstatus.canaryWeightから写像（5章）
  conditions: [...]
```

ロールアウトの進行状態（旧`currentStep`/`stepStartedAt`）はReleaseに持たない。進行はFlaggerのCanary CRDのstatusが持ち、OrchestratorはそのstatusからReleaseのphaseとtrafficPercentageを写像するだけにする（[ADR-0071](../adr/0071-flagger-for-release-rollout-with-traefik-ingressroute.md)）。再起動・リーダー交代をまたいだ再開もFlagger側の責務になる。

### 3.5 ConfigRevision（specは作成後不変）

[ADR-0078](../adr/0078-pod-template-in-release-spec-and-environment-scoped-config-crd.md)の通り、Config/Secretsは`config-admin`（`services/config`）が管理する不変のCRDで、Releaseと同じ`env-<environment_id>` Namespaceに置く。

```yaml
apiVersion: paas.dev/v1beta1
kind: ConfigRevision
metadata:
  name: <config-name>-<revision>
  namespace: env-<environment_id>
  labels: {paas.dev/config-name: <config-name>, paas.dev/project-id: <project_id>}
spec:
  configName: string
  revision: int32               # 単調増加。サーバーが採番
  data: {key: value}            # 非機密
  secretName: string            # 任意。K8s Secret（immutable: true）名。値はCRDに持たない
  secretRefs: [{name, secret, version}]   # Secret Serviceの版の参照（ADR-0153）
```

- 更新は新revisionの作成。Releaseは`configRef`でrevisionを固定するので、Rollbackで設定も戻る
- シークレット値はSecret Serviceが持つ。`config-admin`はrevisionの作成時に呼び出し元のトークンで読み、展開先は`SecretStore`インターフェースの背後（v1はK8s Secret）。Configに値を返すRPCはない（[secret-service-design.md](secret-service-design.md) 7章）。**etcdの保存時暗号化を必須のデプロイ前提**とする
- 権限キー: `config.configs.read`/`write`/`delete`。`OPT_IN`、`depends_on`はApplication。Environment ensureはApplication Serviceと共通ロジック
- 参照中のrevisionはGCしない。未参照のrevisionはconfigごとに直近10件を残して削除する

### 3.6 関係図

```mermaid
flowchart LR
    env["Environment CRD<br/>(cluster-scoped)"] -->|EnvironmentReconciler| ns[("K8s Namespace<br/>+ResourceQuota/NetworkPolicy")]
    app["Application CRD"] -->|activeReleaseRef| rel["Release CRD<br/>(spec不変)"]
    rel -->|buildRef| build["Build CRD<br/>(不変)"]
    rel -->|configRef| cfg["ConfigRevision CRD<br/>(不変、ADR-0078。未実装)"]
    build -->|imageRef| img[("Container Registry<br/>(独立サービス、container-registry-design.md)")]
    app -.->|ApplicationReconciler| workload[("Deployment/Service/IngressRoute/<br/>HPA/ServiceAccount/Flagger Canary")]
    workload -->|Projected ServiceAccountToken| wi["IAM<br/>ExchangeWorkloadIdentityToken"]
    wi -->|Minerva access token| sts["Storage Service<br/>GetStorageCredentials<br/>(独立サービス、storage-service-design.md)"]
```

### 3.7 Volume（永続ボリューム、[ADR-0176](../adr/0176-volumes-are-environment-resources-owned-by-tasks-and-mounted-into-applications-and-workspaces.md)）

段階1はRWOでApplicationとJobにマウントする。段階2でRWX（Workspaceへのマウント）を足した。RWXはプラットフォームが容量制限つきのRWX StorageClassを宣言した時だけ有効になる（下の「RWX」）。

- **Volume**（Environment Namespace内）: `spec.name`・`displayName`・`sizeGB`・`deletionProtection`。`name`と縮小は不変（CELで拒否）。StorageClassは利用者に指定させず、プラットフォームで1つ（`PLATFORM_VOLUME_STORAGE_CLASS`）。`VolumeReconciler`がPVCを作り、Volumeをownerにする（Volumeが消えるとPVCも消える）。削除保護のfinalizerを持つ。statusは`phase`・`conditions`・`capacityGB`。`WaitForFirstConsumer`のStorageClassでは、未使用の間`Pending`（理由は最初の利用待ち）で異常ではない。拡張できないStorageClassでは理由が`ResizeFailed`になる。
- **マウント**: `ApplicationSpec.volumes[{volumeRef, mountPath}]`、`JobSpec.volumes`。Deploymentは`Recreate`（RWOは旧Podが消えるまで新Podが起動できない）と、`fsGroup: 65532`（`OnRootMismatch`）を付ける。停止（ADR-0086）中もマウントは残り、再開で同じVolumeに繋がる。
- **制約**（CELとApplication Serviceの検証）: ReadWriteOnceのVolumeがあればレプリカ1（[ADR-0191](../adr/0191-applications-with-only-rwx-volumes-may-run-several-replicas.md)）。カナリア、Blue/Greenとは併用できない（Reconcilerでも`VolumeStrategyUnsupported`でFailedにする）。`mountPath`は絶対パスで、`/`・`/proc`・`/sys`・`/dev`・`/etc`・`/var/run`とその配下、`..`、重複を拒否する。Jobは並列度1で、`concurrencyPolicy: Allow`と併用できず、CronJobは常に`Forbid`。同じVolumeを使うJobの実行が重なる場合と、Applicationが使用中のVolumeをJobが参照する場合は作成時に拒否する。
- **上限**: 1個10GiB、Environmentあたり合計50GiB、Projectあたり20個（実測の根拠なし。定数）。Environmentの`persistentvolumeclaims`と`requests.storage`は、Volumeの数と`spec.sizeGB`の合計を加算する（停止中も満額、`environment_volume_quota.go`）。クラスタ容量には、容量によらず1個1ユニットで加算する。
- **削除**: Applicationが参照している間の`DeleteVolume`は`FAILED_PRECONDITION`。削除保護のVolumeを持つEnvironmentは、`OnEnvironmentDeleted`が拒否し、Taskは`DeletionBlocked`で理由を示して残る（Databaseと同じ作法）。Projectの削除は別で、30日の猶予の後、削除保護があってもVolumeとDatabaseを消す（猶予の間は`UndeleteProject`で戻せる。2026-12-24決定）。バックアップは提供しない。
- **RBAC**: orchestratorに`volumes`と`persistentvolumeclaims`の権限を付ける（workload-rbac）。Podの`persistentVolumeClaim`はPSS baselineと`require-restricted-pod-security`が許す。
- **RWX（段階2）**: `VolumeSpec.accessMode`（`ReadWriteOnce`既定／`ReadWriteMany`）は作成後に変えられない（CELで拒否）。RWXのStorageClassは`PLATFORM_VOLUME_RWX_STORAGE_CLASS`で宣言し、空なら無効。無効の時、`CreateVolume`は`FAILED_PRECONDITION`、Reconcilerは`Failed`にせず`Pending`の理由`RWXNotEnabled`で止める。容量の既定・上限・合計とQuotaの加算はRWOと同じ枠。マウントできるのは、複数のWorkspaceと1つのApplication。マウントするVolumeがすべてRWXのApplicationは複数レプリカで共有できる（ADR-0191）。デプロイは`Recreate`のまま。
- **Workspaceへのマウント**: `CreateWorkspaceRequest.volumes[{volume_id, mount_path, shared_mount_path?}]`と`task_id`。同じEnvironment・同じProjectのRWXで削除中でないVolumeだけ。`subPath`はサーバーが組み立て（`tasks/<task_id>`、無ければ`workspaces/<workspace_id>`）、利用者は指定できない。`shared_mount_path`を付けるとVolume内の`shared/`を`readOnly`で見せる。権限`workspace.workspaces.mountVolume`を`create`に加えて要求し、adminの段に置く（`task_id`に他のTaskの値を入れるとその作業領域が見えるため）。Volumeは`task_id`で所有でき（ラベル`paas.dev/task-id`）、Taskが閉じると削除される（削除保護・マウント中は`TaskRefusal`で残す）。Workspaceが消えてもVolumeは残る（PVCはWorkspaceの所有でない）。
- **ファイルロック**: gVisorのサンドボックスをまたぐと`flock`・`fcntl`は効かない。書き込みの可視性は数十ms。文書とMCPの`description`に明記し、Workspaceをまたぐロックの代替は提供しない。
- **基盤**: 特定の基盤を前提にしない。有効にする条件はRWXのPVCが作れる・`storage`が上限として効く・可視性が数十ms・拡張できる、の4つで、実機の合否は`docs/spikes/volume-rwx-spike-results.md`に残す。
- **Longhorn RWXの実測（2026-12-19）**: 4つの条件のうち、容量・拡張は合格、可視性は**StorageClassの`nfsOptions`に`actimeo=0`を付けた時だけ**合格（既定は約30秒）。ファイル数の多い作業は桁違いに遅い（7千ファイルの作業ツリーで約200秒、ローカルは約4秒）ため、**共有するのはbareリポジトリや成果物のような少数の大きなファイルに限り、作業ツリー・ビルドの出力・キャッシュは置かない**（ADR-0176決定6）。容量計画: RWXのVolumeごとにshare-managerのPodが約100MiBのメモリを使う（10個で約1GB）。ディスクはレプリカ数に比例する（`requests.storage`の合計×レプリカ数）。

## 4. Namespace bootstrap

[ADR-0059](../adr/0059-environment-crd-for-namespace-bootstrap.md)の通り、Application ServiceはCreate/UpdateApplication時にProject ServiceへgRPCで`environment_id`の実在と所属`project_id`を確認した上でEnvironment CRDをidempotentにensureし、OrchestratorのEnvironmentReconcilerがNamespace/ResourceQuota/NetworkPolicyを生成する。

- **実在確認に使うRPC**: テナント向けの`EnvironmentService.GetEnvironment(project_id, environment_id)`を公開RPCとして新設し、`project.environments.read`でガードする（従来は`DeleteEnvironment`の認可ガード用の内部メソッドに留まり、公開RPCはIDで1件引けなかった）。`project_id`を引数に取るので、`environment_id`の実在と所属`project_id`の一致を1回の呼び出しで確認できる。Application Serviceのプリンシパル（信頼済みSA）には、[ADR-0055](../adr/0055-notification-fanout-role-binding-instead-of-platform-admin-bypass.md)と同じ自己申告RoleBindingパターンで、`project.environments.read`のみを持つ事前定義ロール`project.environments.reader`（新設）をApplicationの有効化時（`OnProjectServiceEnabled`）に付与する。`ProjectPlatformAdminService`に`RequireTrustedSystemService`のみでガードした読み取りRPCを置く案は、登録済みの信頼済みSAが任意projectのEnvironmentを無条件に読めてテナント境界を曖昧にする（ADR-0055と同じ理由）ため採らない。付与は`IamPlatformAdminService.GrantEnvironmentReaderRole(project_id)`（principalは呼び出し元自身に固定）を`services/application.ServiceOperatorServer.OnProjectServiceEnabled`から呼ぶ。Applicationは`OPT_IN`のワークロード機能であり（[ADR-0076](../adr/0076-service-enablement-policy-core-always-on-workload-opt-in.md)、2026-09-29に「常時有効」から変更）、`CreateProject`の`CoreServiceEnabler`からは起動しない。Projectごとに`EnableService`で有効化する。内部用Projectも、運用者が必要に応じて`EnableService`で有効化する（[ADR-0057](../adr/0057-internal-project-core-service-enablement.md)の`EnableCoreServicesForInternalProject`は基盤サービスのみが対象になる）
- **Namespace未作成時の挙動**: Application CRD自体がNamespace-scopedなので、Environmentを初めて使う`CreateApplication`は、EnvironmentReconcilerがNamespaceを作るまでApplication CRDを書き込めない。Application ServiceはNamespaceの完成を同期的に待たず、その場合は`UNAVAILABLE`（再試行可能）を返し、エラー詳細にEnvironment CRDの`NamespaceReady` conditionのreason/messageを載せる。呼び出し側（CLI/SDK/Web Console）はこのコードで再試行する。これによりOrchestrator停止時にNamespaceが作られ続けない状態（ADR-0059 Risks）も、呼び出し側のエラーとして見える
- **Environment削除時の後始末**: Project Serviceの`DeleteEnvironment`/`DeleteProject`（Environmentはカスケード削除）が走っても、現状Environment CRD・Namespace・バケットを消す経路がない。`OnEnvironmentDeleted`フック経由でApplication Serviceへ通知し、Namespaceを即時削除する（[ADR-0068](../adr/0068-environment-deletion-via-hook-with-grace-period-bucket-purge.md)）。バケットはEnvironmentと独立しているためこの経路では消えない（2026-09-29、[ADR-0072](../adr/0072-bucket-as-independent-project-scoped-crd-decoupled-from-environment.md)。`DeleteProject`は、[ADR-0074](../adr/0074-project-lifecycle-soft-delete-and-async-cascade.md)の非同期カスケードで、猶予期間の満了後に`OnProjectDeleted`を、Application → Registry・Storage（同じ段は並列）→ IAMの順に各サービスへ通知する。ApplicationはRegistry・StorageへのSOFT依存を宣言して先に実行され、その受け口で当該Projectの全クラスタのEnvironment CRDを削除する。Namespaceが消えるまでIN_PROGRESSを返す。Environment単独の削除も同じ`EnvironmentDeleter`を通り、CRD削除の前にApplicationのwebhook Secret（Namespaceの外にある）を削除して失敗時はCRDを残し再試行させ、クォータ（ADR-0097）を返却する。実クラスタ（envtest）でのe2eは`e2e/environment_deletion_cascade_test.go`Namespaceと一緒に消えるBuildのfinalizerがRegistryのタグを消すため、Registryより先に走らせる）

## 5. Orchestratorのreconciler構成とロールアウト戦略

[ADR-0071](../adr/0071-flagger-for-release-rollout-with-traefik-ingressroute.md)の通り、ロールアウトは最初からFlaggerに委譲する（[ADR-0060](../adr/0060-plain-k8s-rollout-strategy-over-argo-rollouts.md)の自前実装方針はsupersede済み）。Orchestratorは自前のロールアウトstate machineを持たず、Flagger `Canary` CRDを生成してその結果を写像するだけにする。

| Reconciler | 責務 |
|---|---|
| `EnvironmentReconciler` | Environment CRD → Namespace（PSS `baseline`をenforce、`restricted`相当はVAPで補う。ADR-0091）+ ResourceQuota + LimitRange + NetworkPolicy（既定全拒否と許可ポリシー、[ADR-0081](../adr/0081-tenant-runtime-pod-isolation-gvisor-pss-networkpolicy-quota.md)、下記「実行Podの隔離」）（バケットには関与しない。`Bucket` CRDのreconcileは`storage-controller`、[ADR-0072](../adr/0072-bucket-as-independent-project-scoped-crd-decoupled-from-environment.md)） |
| `ApplicationReconciler` | Application CRDをキーに、`activeReleaseRef`が指すReleaseのpod templateを単一のDeployment（`<application-id>`）へ反映し、Service/Traefik `IngressRoute`/HPA/ServiceAccount/Flagger `Canary` CRDを生成する。Canary CRDのstatusをwatchしてApplicationキーへ写像し、`Application.status.currentReleaseRef`と各`Release.status`を更新する |

ロールアウトのreconcileキーをReleaseではなくApplicationにするのは、ロールアウトを起動する操作（Promote/Rollback = `activeReleaseRef`の書き換え）もスケーリングポリシーの変更（HPAの更新）もApplication CRDへの書き込みであり、Releaseのspecは不変で変化しないため。Releaseをキーにすると、Rollbackのたびに旧Releaseを外部から起こす仕組みが別途必要になる。

- **Deployment**: Applicationごとに1つ（名前`<application-id>`、3.0節の通りDNS-1035ラベル）。世代ごとのDeploymentは持たない。Flaggerが`<application-id>-primary`へ複製し、元のDeploymentは0にスケールされる
- **Traefik連携**: テナントのトラフィックはTraefikを通す。Orchestratorは標準Ingressではなく`IngressRoute`を生成し、Flagger（`provider: traefik`）が管理する`TraefikService`の重み付けを参照させる。Traefikはメトリクスを既存のOTLP送信に加えてPrometheus形式でも公開し、Prometheusがスクレイプする
- **既定ホスト名・TLS・入口（[ADR-0080](../adr/0080-tenant-default-hostname-and-wildcard-tls-on-dedicated-entrypoint.md)）**: `IngressRoute`は`entryPoints: [apps]`（テナント専用、entryPoint自体にはForwardAuthなし）のみを指定し、`spec.access.auth`が`IAM`（既定）のときだけ`<app>-auth`（`workload-auth`へのForwardAuth、`application.applications.invoke`を確認）→`<app>-headers`（`Authorization`を空にする）をrouterに付ける（[ADR-0122](../adr/0122-application-access-auth-iam-or-public-via-forwardauth.md)。`PUBLIC`は付けない。`workload-auth`のアドレス`PLATFORM_WORKLOAD_AUTH_ADDRESS`が無い`IAM`のApplicationは公開せず`Ready=False`（reason: `AuthUnavailable`）。middleware列は`status.route.middlewares`にも入り、カスタムドメインも同じ認証を通る）。`Host(<Application.status.hostname>)`だけにマッチさせる。ホスト名は`<name>-<hash>.<apps-domain>`（`<hash>`は`application_id`のSHA-256先頭6桁）で、`apps-domain`は必須設定`PLATFORM_APPS_BASE_DOMAIN`。TLSはcert-managerがDNS-01で発行するワイルドカード証明書`*.<apps-domain>`をTraefikの`TLSStore`既定証明書とし、`IngressRoute`は`tls: {}`のみ（Orchestratorは証明書を作らない）。Traefikは`allowCrossNamespace=false`。ホスト名の衝突は作成時に検査し、Orchestratorは最後の防御として`Ready=False`（reason: `HostnameConflict`）にする。`apps-domain`はConsole/APIと親ドメインを共有しない
- **実行Podの隔離（[ADR-0081](../adr/0081-tenant-runtime-pod-isolation-gvisor-pss-networkpolicy-quota.md)）**: (1) `ApplicationReconciler`が生成するPodはgVisorの`runtimeClassName`を必須とし、`env-*`ではADR-0070と同じadmission機構でfail-closedに拒否する。(2) Namespaceに`pod-security.kubernetes.io/enforce=baseline`（`audit`・`warn`は`restricted`）を付け、`restricted`にあってbaselineに無い規則は`env-*`の全PodへValidatingAdmissionPolicyで課し（[ADR-0091](../adr/0091-buildkit-rootless-replaces-kaniko-and-env-namespaces-enforce-baseline.md)。rootless BuildKitのsetuidのため）、Podの`securityContext`（`runAsNonRoot`・`allowPrivilegeEscalation: false`・`capabilities.drop: [ALL]`・`seccompProfile: RuntimeDefault`）はOrchestratorが固定する（テナントは変更不可。rootで動くイメージは`Release.status`に`NonRootRequired`を写像）。`automountServiceAccountToken: false`とし、マウントするのはWorkload Identityのprojected tokenのみ。(3) NetworkPolicyは標準API（`networking.k8s.io/v1`。CNIはCilium、固有機能は使わない）で、`default-deny`＋許可（Traefikからのingress、同一Namespace内、DNS、インターネット（プライベート範囲・メタデータ・ノード等を除く）、SeaweedFSのS3、Traefikの公開entryPoint）。同一Environment内の通信は許可し、Environment・Projectを跨ぐ通信は許可しない。(4) ResourceQuotaは既定値（例: `requests.cpu: 4`、`pods: 50`、`secrets: 100`、`persistentvolumeclaims: 0`。Volumeを作った分だけ3.7のとおり加算する）を`Environment.spec.quota`で運用者が上書きでき、canary中のPod増加でrolloutが止まる場合は`QuotaExceeded`を写像する。(5) デプロイ後にNetworkPolicyの強制を検査する
- **ロールアウト種別とFlaggerへの対応**: `RollingUpdate`はCanary CRDを作らずDeploymentの標準ローリング更新に任せる。`Canary`は`Release.spec.rolloutStrategy.canarySteps`の`weight`をCanaryの`stepWeights`へ写像する。FlaggerのTraefik providerが対応するのはweightのCanaryのみで、A/B（ヘッダーmatch）は無視されて全量切替になり、BlueGreenはcanaryに実トラフィックが流れず分析できないため、`rolloutStrategy.type`に`BlueGreen`は設けない（実機検証済み、[スパイク計画](../spikes/application-execution-spike-plan.md)の項目5）
- **分析**: `MetricTemplate`（成功率・レイテンシ）はプラットフォーム側で固定する。テナントは`rolloutStrategy.analysis`で分析の有無とプロファイル名だけを選べ、任意のPromQLは書けない（ADR-0071）。Canary分析が失敗した場合はFlaggerが自動ロールバックし、Orchestratorは`Release.status.phase`を`Failed`へ写像する
- **Rollback**: `activeReleaseRef`を旧Releaseへ戻し、OrchestratorがそのReleaseのpod templateをDeploymentへ書き戻す。Flaggerには新規rolloutとして扱われるため、`Canary.spec.skipAnalysis`で分析を飛ばして昇格させる。旧世代Deploymentは保持しない（Releaseのspecは不変で、イメージはzotに残るため再作成できる）。手順は(1) `skipAnalysis: true`をpatch、(2) pod templateを旧Releaseへ書き戻す、(3) Canaryが`Succeeded`になったら`skipAnalysis: false`へ戻す。順序は結果に影響しない（実機検証済み、スパイク項目6）が、`true`のまま残すと次のreleaseも無検証で昇格するため(3)は必須。進行中のrolloutがあるときはRollbackを拒否する（`skipAnalysis: true`は進行中の別rolloutも無検証で昇格させる）
- **HPA**: OrchestratorはDeploymentを`scaleTargetRef`とするHPAと、Canaryの`autoscalerRef`を生成する。primary側のHPAはFlaggerが作るため、canary側のレプリカ数をOrchestratorが計算する必要はない
- **状態の写像**: `Release.status.phase`/`trafficPercentage`は、`ownerReferences`でOrchestratorが所有するCanary CRDのstatus（`phase`/`canaryWeight`）から写像する。進行状態を独自に持たない
- **実装上の決定（2026-09-30、`services/orchestrator/application_*.go`）**:
  - Deploymentへの書き込みはpod templateのみ（`replicas`はHPAまたはFlaggerが持つ）。書き込んだ内容のハッシュをアノテーション`paas.dev/desired-hash`に残し、変化が無ければ書き換えない（Flaggerはtemplateへの書き込みごとに新revisionとしてrolloutを開始するため）。
  - Flaggerは新revisionを次のtick（`analysis.interval`）まで検知せず、その間`status.phase`は前回の`Succeeded`/`Failed`のまま。Canaryが既にある状態でtemplateを切り替えた直後は、Releaseの`Ready`condition（reason `RolloutStarted`）を目印に終端phaseを90秒間信用しない。途中のphaseを1度でも観測すれば`RollingOut`に進み、観測できないほど速く終わった場合は猶予後に終端phaseを採用する。
  - `Application.status.currentReleaseRef`はActiveに到達したReleaseだけを指す。新Releaseが`Failed`になっても、Flaggerが旧primaryへ戻すため`currentReleaseRef`は旧Releaseのままで、`Ready=False`＋`Degraded=True`（reason: `AnalysisFailed`/`ProgressDeadlineExceeded`）を立てる。
  - Canary適用済みのApplicationを`RollingUpdate`のReleaseへ切り替えるのは未対応（`StrategyChangeUnsupported`で拒否）。Canaryを消すとFlaggerが管理するリソースがGCされ停止に近い状態になり、残すとFlaggerが標準ローリング更新に介入するため、`revertOnDeletion`の実機検証（スパイク項目9の未検証部分）後に設計する。
  - `PLATFORM_FLAGGER_ENABLED`が偽のクラスタでは`Canary`のReleaseを`CanaryUnavailable`で`Failed`にする（Flagger CRDが無いとwatch登録に失敗しOrchestrator全体が起動しないため）。
  - `IngressRoute`は`Application.status.hostname`（Phase 7b、ADR-0080）が前提のため未生成。

## 6. 認可

Environmentは権限スコープを持たない既存決定（[project-service-design.md](./project-service-design.md) 1章）をApplication/Build/Release Serviceでもそのまま踏襲する。**production/staging等のEnvironment単位の追加ガードはv1では設けず、Project権限で一律判定する。**

| 権限キー | 対象操作 |
|---|---|
| `application.applications.read` | GetApplication, ListApplications |
| `application.applications.create` | CreateApplication |
| `application.applications.update` | UpdateApplication（scaling policy変更含む）, SuspendApplication, ResumeApplication, RotateWebhookSecret, SetAutoActivate |
| `application.applications.delete` | DeleteApplication |
| `build.builds.create` | TriggerBuild, ソースのアップロード |
| `build.builds.cancel` | CancelBuild |
| `build.builds.read` | GetBuild, ListBuilds, ログ取得 |
| `build.notifications.receive` | 通知の受信者判定のみ（RPCのガードには使わない。`build.succeeded`/`build.failed`のfan-out用、reader） |
| `release.releases.create` | CreateRelease |
| `release.releases.update` | PromoteRelease（activeReleaseRef切替）, RollbackRelease |
| `release.releases.read` | GetRelease, ListReleases |

Application/Build/Release Serviceはいずれも`pkg/authz`クライアントを持ち、既存サービスと同じくNode Agent経由UDS優先・フォールバック直接gRPC（[ADR-0012](../adr/0012-fail-closed-authz-with-node-agent-fallback.md)）のパターンをそのまま再利用する。permission catalogへの登録は既存の`AllPermissionKeys`パターンを踏襲する。Storage Service（`storage.*`）・Container Registry（`registry.*`）の権限キーは、それぞれの設計書（[storage-service-design.md](./storage-service-design.md) 4章・[container-registry-design.md](./container-registry-design.md) 4章）で定義する。

**Workload Identity（2026-09-28追加、[ADR-0063](../adr/0063-workload-identity-federation-consolidated-in-iam.md)）**: デプロイ済みApplicationがStorage Serviceやテナント向けRPCを呼ぶ場合、静的なServiceAccount資格情報（`cli-sdk-design.md` §4のClient Credentials）ではなく、OrchestratorがApplicationごとに自動生成するK8s ServiceAccountのProjected TokenをIAMの`ExchangeWorkloadIdentityToken`（仮称）で短命なMinerva access tokenへ交換する方式を既定とする。交換後のaccess tokenは、HydraのRFC 7523 JWT Bearer grant（K8s APIサーバーのissuerとのtrust relationship）経由で発行し、常にHydraを発行者に保つ（[ADR-0067](../adr/0067-workload-identity-token-exchange-via-hydra-jwt-bearer-grant.md)）。ストレージアクセスではさらにStorage Serviceがブローカーとなって一時資格情報を発行する（詳細は[storage-service-design.md](./storage-service-design.md) 4章・[ADR-0066](../adr/0066-storage-service-assumes-role-with-own-credentials-not-webidentity.md)）。権限の紐付けは、[ADR-0030](../adr/0030-project-service-enablement.md)・[ADR-0055](../adr/0055-notification-fanout-role-binding-instead-of-platform-admin-bypass.md)のようなサービス自身による自己申告ではなく、通常のRoleBindingと同じくProject管理者が明示的に行う。

## 7. データストア

Application/Build/Release/Environmentはいずれも独自Postgresを持たない（CRDが正、2章参照）。ログ（Build）・監査（Audit Serviceへの`pkg/auditlog`送信）は既存の横断的関心事の仕組みをそのまま利用する。

**CRDが正であることの運用（[ADR-0082](../adr/0082-crd-source-of-truth-operations-backup-versioning-list-orphans.md)）**: (1) バックアップはetcdスナップショットのみ（暗号化・クラスタ外保管、Secretを含むためetcdの保存時暗号化が必須、Veleroは採用しない）。リストア手順は`docs/guides/RUNBOOK.md`。(2) `Release.spec`・`ConfigRevision.spec`・`Application.spec.name`はCRDのCEL検証（`self == oldSelf`）でAPIサーバー側でも不変を強制し、CRDは`v1alpha1`のまま追加変更を基本とする（CRDを先、コントローラーを後に更新）。(3) 全CRDに`paas.dev/project-id`（Namespace-scopedは`paas.dev/environment-id`も）ラベルを付け、各サービスはinformerキャッシュの`project-id`索引から一覧を返す（ページングはサービス側、`(作成時刻, 名前)`ソート＋不透明トークン）。各サービスのK8s ServiceAccountは自分のCRD種別のみの最小権限。(4) Postgres（Project/IAM）との不整合は、`application-admin`の定期ジョブが孤児CRDを数えてメトリクスとレポートに出す（自動削除しない）

Storage Service・Registry Serviceのデータストアは、それぞれ[storage-service-design.md](./storage-service-design.md) 5章・[container-registry-design.md](./container-registry-design.md) 6章を参照（いずれも独自Postgresを持たない）。

WorkloadIdentityBinding・認証バインディング（[ADR-0063](../adr/0063-workload-identity-federation-consolidated-in-iam.md)）はIAM Service自身の既存Postgres（マイグレーションは`db/migrations`）に追加する想定で、Application/Build/Releaseのいずれも独自に持たない。

## 8. 横断的関心事との接続

- **監査ログ**: Application/Build/ReleaseのCUD操作は既存の`pkg/auditlog`（[ADR-0048](../adr/0048-audit-log-ingest-without-broker.md)）でaudit-writerへ送信する
- **通知**: デプロイ完了・失敗等のイベントは既存の`pkg/platformevents`（[ADR-0053](../adr/0053-notification-ingest-without-broker.md)）でnotification-workerへ送信する。デプロイ完了・失敗を知るのは`ApplicationReconciler`（`orchestrator`）なので、送信元は`release-admin`ではなく`orchestrator`になる。Buildの完了・失敗（`build.succeeded`/`build.failed`）を知るのは`BuildReconciler`（`build-controller`）なので、送信元はBuild Serviceの信頼済みSA（`source_service=build`）で`build-controller`になる
- **進捗のUI反映**: 通知は進捗の正本にせず、UIがリソースの`Get`を再取得する合図としてのみ使う（[ADR-0102](../adr/0102-provisioning-progress-ui-uses-get-as-truth-and-notifications-as-refetch-signal.md)、accepted）。上記の通知`payload`には、再取得に必要な識別子（`application_id`/`release_id`/`build_id`/`environment_id`）を含める
- **Observability**: 既存のgRPCインターセプタ（[observability-design.md](./observability-design.md)）をそのまま適用する
- **ワークロードのログ・メトリクス**: [ADR-0079](../adr/0079-workload-observability-service-victorialogs-and-fixed-metrics.md)の通り、独立したWorkload Observability Service（`workloadobs-admin`、[workload-observability-design.md](./workload-observability-design.md)）が提供する。`ApplicationReconciler`は生成するDeployment/Podに`paas.dev/workload-kind=application`・`paas.dev/workload-id=<application-id>`ラベルを付与する（同サービスはこのラベルとNamespaceだけで対象を特定し、Application CRDには依存しない）

## 9. リポジトリ構成への追加

```
/proto/paas/
  /application/          # (新規)
  /build/                 # (新規)
  /release/               # (新規)
                          # orchestratorはgRPCサービスを持たないためprotoなし
/apis/paas/v1beta1/      # (新規) Environment/Application/Build/ReleaseのCRD Go型（kubebuilderマーカー付き。Bucketも同じパッケージに置く、storage-service-design.md）
/services/
  /application/
  /build/
  /release/
  /orchestrator/          # controller-runtime実装
/cmd/
  application-admin/
  build-admin/
  build-controller/
  release-admin/
  orchestrator/
/config/crd/bases/        # (新規) apis/からcontroller-genで生成するCRD YAML
```

Storage Service（`proto/paas/storage/`・`services/storage/`・`cmd/storage-*`・`deploy/helm/seaweedfs/`）とContainer Registry（`proto/paas/registry/`・`services/registry/`・`cmd/registry-admin/`・`deploy/helm/zot/`）のディレクトリ構成は、それぞれの設計書（[storage-service-design.md](./storage-service-design.md) 7章・[container-registry-design.md](./container-registry-design.md) 8章）を参照する。

## 10. 未決定・要検討事項

（2026-09-28、[ADR-0065](../adr/0065-bucket-creation-owned-by-environment-reconciler-versioning-for-overwrite-protection.md)〜[ADR-0069](../adr/0069-build-push-credentials-isolated-in-separate-container.md)で以下の大半を解決した。スコープ外として意図的に残す項目とあわせて、残りを再整理した。）

### 引き続きスコープ外（意図的に保留）

- **Routing Service（カスタムドメイン）との統合**: v1のIngressRouteは既定ホスト名のみ（[ADR-0080](../adr/0080-tenant-default-hostname-and-wildcard-tls-on-dedicated-entrypoint.md)）で、カスタムドメイン対応時にRelease CRDまたは別CRDとの関係を再設計する必要がある
- **外部（他社クラウド）オブジェクトストレージへの認証情報**: [storage-service-design.md](./storage-service-design.md) 9章で管理する（プラットフォーム提供のStorage Serviceは解決済み、テナントが外部のオブジェクトストレージを指定するケースは別問題として残る）
- ~~Function CRD（FaaS）の設計そのもの~~: **[function-design.md](./function-design.md)で設計（2026-10-12、ADR-0108〜0110、proposed）**。実装前にスパイク（[function-spike-plan.md](../spikes/function-spike-plan.md)）で合否を確認する

### 2026-09-28、ADRで解決

- ~~サプライチェーン（イメージスキャン・署名・SBOM）と利用量のメータリング~~: **[ADR-0087](../adr/0087-supply-chain-scan-sbom-and-usage-signals-without-metering-service.md)で解決（2026-09-29、proposed）**。スキャンはzot組み込みで情報提供のみ（ゲートなし）、SBOMはBuildpacksの標準出力、署名は見送り。利用量は新サービスを作らず既存のPrometheus・ゲージから導出（Metering/Billing Service・課金は引き続きスコープ外）。外部イメージ（`existingImage`）の許可範囲は[ADR-0088](../adr/0088-external-image-allowlist-with-digest-pinning.md)で解決

- ~~外部イメージ（`existingImage`）の許可範囲~~: **[ADR-0088](../adr/0088-external-image-allowlist-with-digest-pinning.md)で解決（2026-09-29、proposed）**。運用者が設定する許可リスト（`PLATFORM_ALLOWED_IMAGE_REGISTRIES`、既定は自レジストリのみ）に限り、Build時にダイジェストへ解決して固定する。pull secretは扱わず公開イメージのみ

- ~~scale-to-zero~~: **[ADR-0086](../adr/0086-explicit-application-suspend-resume-instead-of-auto-scale-to-zero.md)で解決（2026-09-29、proposed）**。`minReplicas: 0`と自動のアイドル制御は採らず（HPAは1以上、KEDA HTTP add-onはADR-0071と衝突）、`Application.spec.suspended`による明示的な停止・再開にする。自動停止・リクエスト駆動の起動はFaaS（Function CRD）で扱う。Flaggerのprimary Deploymentを0にできるかは実機スパイク（8番）で確認

- ~~非HTTPワークロード（Worker・Cron/Job・TCP）~~: **[ADR-0085](../adr/0085-worker-application-kind-and-job-crd-on-native-batch.md)で解決（2026-09-29、proposed）**。`Application.spec.kind: web | worker`、Cron/Jobは別の`Job` CRD（定義のみ・`buildRef`直接指定）でK8s `batch/v1`のCronJob/Jobに乗せ、実行履歴は揮発（各10件）。TCPは`apps` entryPointの前提が変わるためスコープ外のまま（カスタムドメイン・Routing Serviceと一緒に再設計）。`Job`の`buildRef`はADR-0083のBuild保持の対象に追加、Job Podはworkloadobsの収集対象に追加が必要

- ~~Gitソース（privateリポジトリの認証情報・webhookによる自動ビルド・ビルドキャッシュ）~~: **[ADR-0084](../adr/0084-git-source-credentials-webhook-autobuild-and-registry-build-cache.md)で解決（2026-09-29、proposed）**。Projectスコープの`GitCredential`（clone用initContainerにのみ渡す）、`resolvedCommit`の記録、HMAC署名のwebhookでBuildまで自動（本番反映は`Environment.spec.autoActivate`、既定off）、キャッシュはレジストリの`buildcache`タグ（PVCなし）。ビルドコンテナへ資格情報を渡さずキャッシュを読み書きする経路は実装Phase 0で検証

- ~~Release/Buildの履歴保持・GC、イメージタグの後始末、Buildの同時実行・タイムアウト・リソース上限~~: **[ADR-0083](../adr/0083-release-build-retention-gc-and-build-limits.md)で解決（2026-09-29、proposed）**。Release10件・Build7日・同時実行2/10、Build削除時にタグとログを後始末、Application削除はownerReferencesでカスケード。レジストリの容量クォータ（利用者が直接pushしたイメージ）は引き続きスコープ外

- ~~CRDが正であることの運用（バックアップ・CRDバージョニング・Project横断List・Postgresとの整合）~~: **[ADR-0082](../adr/0082-crd-source-of-truth-operations-backup-versioning-list-orphans.md)で解決（2026-09-29、proposed）**。etcdスナップショットのみ、CELによる不変検証、informer索引付きList、孤児レポート（自動削除なし）。etcd容量に対する履歴の保持ポリシーは別ADR（未検討事項10番）

- ~~テナントの実行Podの隔離（サンドボックス・PSS）、NetworkPolicy・ResourceQuotaの中身~~: **[ADR-0081](../adr/0081-tenant-runtime-pod-isolation-gvisor-pss-networkpolicy-quota.md)で解決（2026-09-29、proposed）**。実行PodもgVisor必須、PSS `restricted`、標準NetworkPolicyの既定全拒否、Environmentごとの固定Quota（CNIはCilium）。ローカル開発でgVisor・NetworkPolicyが使えない問題は[ADR-0089](../adr/0089-dev-cluster-meets-sandbox-requirements-instead-of-code-level-switch.md)で解決（開発クラスタ側を本番の要件に合わせ、コードに無効化スイッチを設けない。WSL2で動かない場合のみ条件付きopt-inを別ADRで検討）

- ~~公開ホスト名の付け方とテナントTLS・入口の構成~~: **[ADR-0080](../adr/0080-tenant-default-hostname-and-wildcard-tls-on-dedicated-entrypoint.md)で解決（2026-09-29、proposed）**。`<name>-<hash>.<apps-domain>`、ワイルドカード証明書1枚、専用entryPoint`apps`、Console/APIと別ドメイン

- ~~テナントのワークロードのランタイムログ・メトリクスの参照経路~~: **[ADR-0079](../adr/0079-workload-observability-service-victorialogs-and-fixed-metrics.md)で解決（2026-09-29、proposed）**。FaaSも見据えて独立したWorkload Observability Serviceとし、ログはVictoriaLogs（既定7日）、メトリクスは固定クエリのみ（テナント独自の`/metrics`はv1見送り）

- ~~Pod templateの置き場（port/command/probe/env）とConfig/Secretsの実体~~: **[ADR-0078](../adr/0078-pod-template-in-release-spec-and-environment-scoped-config-crd.md)で解決（2026-09-29、proposed）**。`Release.spec.container`に置き、Config/SecretsはEnvironmentスコープの不変`ConfigRevision` CRD＋K8s Secret（ミドルウェアなし、etcd暗号化必須）

- ~~Bucketの実体と作成主体・上書き不可の担保・SeaweedFS STSの呼び出し方式~~: **Storage Serviceの設計書へ移動**（2026-09-29、[storage-service-design.md](./storage-service-design.md) 9章。[ADR-0072](../adr/0072-bucket-as-independent-project-scoped-crd-decoupled-from-environment.md)・[ADR-0065](../adr/0065-bucket-creation-owned-by-environment-reconciler-versioning-for-overwrite-protection.md)・[ADR-0066](../adr/0066-storage-service-assumes-role-with-own-credentials-not-webidentity.md)で解決済み）
- ~~交換後access tokenの発行者~~: **[ADR-0067](../adr/0067-workload-identity-token-exchange-via-hydra-jwt-bearer-grant.md)で解決**。HydraのRFC 7523 JWT Bearer grant（trust relationship）経由で発行し、IAMは独自署名しない
- ~~Environment削除時の後始末~~: **[ADR-0068](../adr/0068-environment-deletion-via-hook-with-grace-period-bucket-purge.md)で解決**。`OnEnvironmentDeleted`フック、Namespaceは即時削除。バケットはEnvironmentと独立になったため対象外（2026-09-29、[ADR-0072](../adr/0072-bucket-as-independent-project-scoped-crd-decoupled-from-environment.md)。バケットは`DeleteBucket`の論理削除＋既定7日後パージ、`DeleteProject`は`OnProjectDeleted`フック）
- ~~Buildのpush資格情報の渡し方~~: **[ADR-0069](../adr/0069-build-push-credentials-isolated-in-separate-container.md)で解決**。ビルドコンテナとpushコンテナを分離し、push資格情報はpushコンテナにのみ渡す
- ~~Build実行環境のサンドボックス方式~~: **[ADR-0070](../adr/0070-build-execution-pod-sandbox-mandatory-gvisor.md)で解決**。gVisor(runsc)の`runtimeClassName`を必須指定し、フォールバックは設けない（未対応クラスタではPod作成をadmissionでfail-closedに拒否する）。Kanikoは`--force`、Buildpacksは`BP_DISABLE_PTY=true`が既知の必須ワークアラウンド
- ~~サービス有効化（[ADR-0030](../adr/0030-project-service-enablement.md)）の適用~~: **解決**。**[ADR-0076](../adr/0076-service-enablement-policy-core-always-on-workload-opt-in.md)で置き換え（2026-09-29）**。Application/Build/Release・Storage Service・Container Registryは、ユーザーのワークロード機能として`OPT_IN`（`EnableService`で有効化）とする。当初は「CaaS本体はProjectの中核機能」として常時有効としていたが、使わないProjectにも資源を持たせること、削除カスケードの宛先を導けないことから改めた。`depends_on`は、Application=なし、Build=Application・Registry、Release=Application・Build（[ADR-0075](../adr/0075-service-lifecycle-declaration-in-service-operator-contract.md)）
- ~~WorkloadIdentityBinding・`ExchangeWorkloadIdentityToken`の正確なRPC/スキーマ~~: 発行者問題は[ADR-0067](../adr/0067-workload-identity-token-exchange-via-hydra-jwt-bearer-grant.md)で解決。残るスキーマ詳細（フィールド名等）は通常の実装作業であり、設計判断のブロッカーではない

### 2026-09-28、設計ドキュメントで直接解決

- ~~Deployment世代の保持数・削除ポリシー~~: **[ADR-0071](../adr/0071-flagger-for-release-rollout-with-traefik-ingressroute.md)で無効化**。世代ごとのDeploymentを持たなくなったため保持数の概念自体が消える。Rollbackはpod templateの書き戻しで行い、復旧時間が延びる代わりに旧世代を保持するリソースが不要になる
- ~~CanaryとHPAの併用~~: **[ADR-0071](../adr/0071-flagger-for-release-rollout-with-traefik-ingressroute.md)で置き換え**。canary側のレプリカ数はOrchestratorが計算せず、FlaggerがprimaryのHPAを作って管理する。OrchestratorはDeploymentへのHPAとCanaryの`autoscalerRef`を生成するだけにする
- ~~ロールアウト実装方式（自前 vs Flagger）~~: **[ADR-0071](../adr/0071-flagger-for-release-rollout-with-traefik-ingressroute.md)で解決**。最初からFlaggerに委譲し、テナントIngressはTraefik `IngressRoute`、TraefikメトリクスはPrometheus形式でも公開する。実装前にFlaggerのTraefik provider対応範囲・`skipAnalysis`の順序・メトリクスラベル整合を確認する（ADR-0071 Risks）
- ~~レジストリのpull経路の分離~~: **[ADR-0073](../adr/0073-container-registry-as-independent-project-scoped-service-with-token-auth.md)で置き換え（2026-09-29）**。レジストリをユーザーに直接公開するため、全経路を認証必須にした。テナントNamespaceからzotへのegress遮断は廃止（`EnvironmentReconciler`はレジストリを知らない）。kubeletのpullはノードのcontainerdに置いたクラスタ共通の読み取り専用資格情報で行い、テナントNamespaceには置かない。この資格情報の配布・ローテーションはインフラ構築側の責務
- ~~Buildのpush先とApplicationの結合~~: **ADR-0073で解決**。`Build.spec.applicationRef`を任意にし、`spec.destination.repository`を追加した。pushコンテナの資格情報は、`build-controller`が標準のトークンエンドポイントから、当該Buildのリポジトリ1つ・`push`のみにscopeを絞って取得する
- ~~Buildログの格納先~~: Storage Serviceの内部システムバケット（テナントのBucketとは別）へ、`build-controller`がビルド完了後にPodログを退避する。`Build.status.logsRef`はこのオブジェクトを指す。監査ログアーカイブ（[ADR-0044](../adr/0044-audit-log-storage-strategy.md)）と同じ「Postgres/CRDには置かずオブジェクトストレージへ退避する」パターンを踏襲する

