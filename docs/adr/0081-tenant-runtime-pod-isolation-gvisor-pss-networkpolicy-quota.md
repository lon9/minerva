# ADR-0081: テナントの実行PodはgVisor必須・PSS restricted、NamespaceはNetworkPolicy既定拒否とEnvironmentごとのQuotaで隔離する

**Date**: 2026-09-29
**Status**: accepted（PSSのenforceは`restricted`ではなく`baseline`＋VAPで`restricted`相当を補う形に変更: [ADR-0091](0091-buildkit-rootless-replaces-kaniko-and-env-namespaces-enforce-baseline.md)）
**Deciders**: lon9, Claude

## Context

[ADR-0070](0070-build-execution-pod-sandbox-mandatory-gvisor.md)は、ビルド実行PodのサンドボックスをgVisor必須（fail-closed）と決めたが、テナントのコードを実際に動かす**実行Pod**の隔離は未決だった。設計書はEnvironmentReconcilerがNamespace・ResourceQuota・NetworkPolicyを生成すると書くだけで、その中身（通信の許可範囲、Quotaの値、Podのセキュリティ水準）を定義していない。

前提は次の通り。

- 本番のCNIはCiliumを採用する（2026-09-29、ユーザー決定）。ただしNetworkPolicyは、CNIに依存しない標準の`networking.k8s.io/v1`を基礎にする
- テナントは同じクラスタとカーネルを共有するマルチテナント構成で、任意のコードが動く
- アプリはWorkload Identity（[ADR-0063](0063-workload-identity-federation-consolidated-in-iam.md)）で得た一時資格情報で、SeaweedFSのS3へ直接接続する（[ADR-0066](0066-storage-service-assumes-role-with-own-credentials-not-webidentity.md)）
- テナントはK8s APIへ到達しない。Podのsecuritycontextはテナントが指定できず、Orchestratorが生成する（[ADR-0078](0078-pod-template-in-release-spec-and-environment-scoped-config-crd.md)の`Release.spec.container`にsecurityContextはない）
- ロールアウトはFlaggerで行い、canary実行中はprimaryとcanaryのPodが同時に存在する（[ADR-0071](0071-flagger-for-release-rollout-with-traefik-ingressroute.md)）
- 省リソース優先

## Decision

### 1. 実行PodにもgVisorの`runtimeClassName`を必須とする

`ApplicationReconciler`が生成するDeploymentのPod templateに、ADR-0070と同じgVisor（runsc）の`runtimeClassName`を必ず指定する。`env-*` Namespaceでは、ADR-0070と同じadmission機構で、`runtimeClassName`がgVisorでないPodの作成をfail-closedに拒否する。フォールバックは設けない。Flaggerが複製する`<application-id>-primary`もPod templateを引き継ぐので同じ扱いになる。

### 2. Pod Security Standardsの`restricted`をenforceし、securityContextはOrchestratorが固定する

- `env-*` Namespaceのラベルに`pod-security.kubernetes.io/enforce=restricted`（併せてaudit/warn）を付ける。バージョンは固定する
- Orchestratorが生成するPodは、`runAsNonRoot: true`・`allowPrivilegeEscalation: false`・`capabilities.drop: [ALL]`・`seccompProfile: RuntimeDefault`を持つ。テナントはこれらを変更できない
- UIDの上書きはしない。rootで動くイメージ（例: `USER`未指定のDockerfile）はコンテナ起動に失敗するので、Orchestratorはその状態を`Release.status`のconditionに理由（`NonRootRequired`）付きで写像し、ユーザーに見えるようにする
- `automountServiceAccountToken: false`を、ServiceAccountとPodの両方に指定する。マウントするのはWorkload Identityのaudience限定projected tokenだけとする（ADR-0063）。K8s APIへのトークンは渡さない

### 3. NetworkPolicyは標準APIで既定全拒否とし、必要な通信だけを許可する

`EnvironmentReconciler`が、各`env-*` Namespaceに次のNetworkPolicyを生成する。

| ポリシー | 内容 |
|---|---|
| `default-deny` | `podSelector: {}`に対しingress・egressを全拒否 |
| `allow-ingress-from-traefik` | Traefik（設定`PLATFORM_TRAEFIK_NAMESPACE`）のPodから、ワークロードのPodへのingressのみ許可 |
| `allow-same-namespace` | 同じNamespace（＝同じEnvironment）内のPod間のingress・egressを許可。Environmentを跨ぐ通信、Projectを跨ぐ通信は許可しない。**Build Pod（`paas.dev/build-id`ラベル）は対象外**で、送受信とも同じNamespaceのPodに届かない（ADR-0070）。`allow-ingress-from-traefik`と`allow-egress-storage`も同様 |
| `allow-egress-dns` | kube-dnsへの53番（UDP/TCP）のみ |
| `allow-egress-internet` | `0.0.0.0/0`（IPv6は`::/0`）から、プライベート範囲・リンクローカル（`169.254.0.0/16`、クラウドのメタデータを含む）・共有アドレス（`100.64.0.0/10`）・IPv6のULA/リンクローカル・設定`PLATFORM_EGRESS_DENY_CIDRS`（Pod/Service/ノードのCIDR）を`except`に指定して許可 |
| `allow-egress-port-limited` | 設定`PLATFORM_EGRESS_PORT_LIMITS`（CIDRと許可するTCPポートの組、任意）の宛先へ、そのポートだけを許可する。同じCIDRは`allow-egress-internet`の`except`にも入る。テナントに公開するポートと、公開してはいけないポート（kube-apiserver、workload entryPoint）が同じ公開IPにある構成で使う（2026-11-28追加、SEC-018）。NetworkPolicyの許可は足し合わせになるので、拒否帯と重なる指定と、指定どうしの重なりは起動時に拒否する。Reconcilerはポリシーを削除しないので、設定が無いときもルール0件（何も許可しない）で生成し、以前の許可を上書きする |
| `allow-egress-storage` | SeaweedFSのS3エンドポイントのService・ポートのみ（ADR-0066の直接接続のため） |
| `allow-egress-minerva-gateway` | Traefikの公開entryPointのポートのみ（Workload Identityのトークン交換・Minervaの公開API呼び出しが、LBのアドレスによらず到達できるように） |
| `allow-egress-apps` | TraefikのPodの`apps`（9443）・`appshttp`（9080）ポートのみ。テナントのワークロードが、自クラスタの公開名（`*.<id>.apps.`・カスタムドメイン）を呼べるようにする。公開IPがノードのインターフェースに付く構成では、CNIが宛先をTraefikのPodへ変換するので、公開アドレスの`ipBlock`に一致しない（2026-12-12追加、Vultrの窓で発見）。開くのはインターネットから443・80で届くのと同じ入り口。**Build Podは対象外** |

コントロールプレーンの各サービス、Postgres・Redis、K8s API、kubelet、Traefikの`internal` entryPointには到達できない。FQDNベースのegress制御などCilium固有の機能は使わない（後から追加できる拡張として扱う）。

### 4. ResourceQuotaとLimitRangeをEnvironmentごとに生成する

- `EnvironmentReconciler`は、`ResourceQuota`（`tenant-quota`）と`LimitRange`（`tenant-defaults`）を生成する
- Quotaの既定値はプラットフォーム設定（Helm values）で持ち、`Environment.spec.quota`（任意）で運用者が上書きできる。テナント向けのAPIは設けない。プラン・課金と連動させるのはMetering/Billingの範囲でありv1では扱わない
- 出発点となる既定値（実装時にクラスタ規模に合わせて調整する）: `requests.cpu: 4`、`requests.memory: 8Gi`、`limits.cpu: 8`、`limits.memory: 16Gi`、`pods: 50`、`services: 40`（当初20。カスタムドメインのHTTP-01 solverが1ドメインにつきServiceを1つ消費するため、ADR-0105で引き上げ）、`secrets: 100`、`configmaps: 50`、`requests.ephemeral-storage: 20Gi`、`limits.ephemeral-storage: 40Gi`（2026-10-24追加。requestsだけでは、Podが要求より多くノードのディスクを使えてしまうため。LimitRangeがコンテナ既定値 request 128Mi / limit 1Gi を入れる）、`persistentvolumeclaims: 0`（v1は永続ボリュームなし）
- `secrets`を制限するのは、ConfigRevisionごとにSecretが1つ増えるため（ADR-0078）
- `LimitRange`は、`requests`を省略したPodがQuotaで弾かれないよう、コンテナの既定のrequests/limitsを与える
- canary実行中はprimaryとcanaryのPodが同時に存在する。Quota不足でrolloutが進まない場合は、`Release.status`のconditionに理由（`QuotaExceeded`）を写像する

### 5. NetworkPolicyが強制されていることをデプロイ後に検証する

標準NetworkPolicyは、強制するCNIがないと黙って無効になる。デプロイ後の検査（Helm testまたは同等のジョブ）で、テナント役のPodから次を確かめる。

- 到達できる: インターネット、DNS、同じNamespaceのPod、SeaweedFSのS3、Traefikの公開entryPoint
- 到達できない: 別EnvironmentのPod、K8s API、kubelet、クラウドのメタデータ、Postgres・Redis、Traefikの`internal` entryPoint

## Alternatives Considered

### Alternative 1: 実行Podは通常のrunc、gVisorはオプトイン
- **Pros**: 性能・互換性が良い
- **Cons**: テナント間でホストカーネルを共有するリスクが既定で残る
- **Why not**: 任意コードを動かすマルチテナント基盤であり、ADR-0070との一貫性を優先する

### Alternative 2: Cilium固有のCiliumNetworkPolicyを使う
- **Pros**: FQDNベースのegress制御など表現力が高い
- **Cons**: CNIに強く結合し、移行やローカル検証が難しくなる
- **Why not**: 標準NetworkPolicyで要件を満たせる。固有機能は必要になった時点で追加する

### Alternative 3: 同じEnvironment内の通信も拒否する
- **Pros**: Application間を完全に分離できる
- **Cons**: 内部呼び出しが公開ホスト名経由になり、マイクロサービス構成が作りにくい
- **Why not**: 同じEnvironmentは同じテナントであり、内部通信を許可する方が自然

### Alternative 4: Quotaをプラン・課金と連動させる
- **Pros**: 課金モデルと整合する
- **Cons**: Metering/Billing Serviceが未設計で、v1の要件に対して過剰
- **Why not**: 固定の既定値＋運用者による上書きで足りる

## Consequences

### Positive
- 実行Podとビルドで同じ隔離水準になり、テナント間でホストカーネルを共有しない
- 既定拒否のため、許可していない経路はコントロールプレーンやクラスタ内部へ到達できない
- 標準APIのため、CNIの差し替えやローカル検証で挙動が変わりにくい
- Quotaによりテナントがクラスタの資源を占有できない

### Negative
- gVisorのため、syscallが多いワークロードで性能が低下し、一部の機能が使えない
- rootで動くイメージ（`USER`未指定のDockerfile等）は動かない。ユーザーはnon-rootでビルドし直す必要がある
- canaryの一時的なPod増加分のQuota余裕が要る
- Projectに閉じない範囲（インターネット）へは自由に出られる。FQDN単位の制限はv1では行わない

### Risks
- CNIによって`ipBlock`の意味が異なりうる。例えばCiliumでは、CIDRのルールはクラスタ内部のエンドポイントに適用されない。そのためCiliumの実バージョンで、5.の到達可否の検査が通ることを確認する
- gVisorとCiliumの組み合わせの互換性は、実機で検証した（2026-09-30、[スパイク計画](../spikes/application-execution-spike-plan.md)の項目3・4）。標準NetworkPolicy（`ipBlock`の`except`を含む）はCilium 1.20.2でgVisor・通常のPodの両方で意図通りに強制された。ただし**Ciliumは`socketLB.hostNamespaceOnly=true`で構成することが必須**である。既定（`Socket LB Coverage: Full`）ではgVisorのPodがClusterIP（Service・kube-dns・K8s API）に到達できず、NetworkPolicyの以前に通信が成立しない
- ローカル開発（WSL2等）ではgVisorもNetworkPolicyの強制も使えない。この扱いは[ADR-0089](0089-dev-cluster-meets-sandbox-requirements-instead-of-code-level-switch.md)で決めた（コードに無効化スイッチを設けず、開発クラスタ（kind+Cilium+runsc）を本番の要件に合わせる）
- Quotaの既定値はクラスタ規模に依存する。過小だと正常なアプリのrolloutが止まり、過大だと資源を占有される
- `PLATFORM_TRAEFIK_NAMESPACE`・`PLATFORM_EGRESS_DENY_CIDRS`・S3のService情報が設定と実環境でずれると、通信が遮断される、または過剰に許可される。起動時の必須設定検証と5.の検査で検出する

## 更新（2026-12-01）: 自分のクラスタが公開する80と443への許可（SEC-018）

Ciliumの既定では、`ipBlock`はクラスタ自身のノードに一致しない。そのため、公開アドレスがノードに付いた構成では、テナントは自分のクラスタの公開URLに届かない。Kindで、`egressPortLimits`の形の許可では、`hostPort`もホストのプロセスも拒否になることを確かめた（[設計書6.3](../design/cluster-autoscaling-design.md)）。

**決定（利用者が選択）:** `workload-rbac`のchartに、`CiliumClusterwideNetworkPolicy` `tenant-public-ingress-egress`を足す。**既定は無効**（`tenantPublicIngress.enabled`）。標準の`NetworkPolicy`は変えない。

- テナントのNamespace（ラベル`paas.dev/project-id`）のPodに、次の2つだけを足す。`enableDefaultDeny`は無効で、Podの通信を新しく拒否しない。
  - `toEntities: [host, remote-node]`のTCPの80と443
  - TraefikのPod（`traefikNamespace`の`app.kubernetes.io/name: traefik`）の、コンテナのポート9443と9080。接続元と同じノードの`hostPort`は、ノードではなくこのPodに対して評価されるためである。
- この2つのポートに限る。TraefikのPodの受信ポリシーは、ほかのポート（`web`の8000、`tenantnats`の9422、指定しなければ`workload`の8002）も接続元を問わず通すので、テナント側の送信の許可が防御になる。

**開く範囲:** クラスタの全ノードのTCPの80と443が開く。プライベートのアドレス、コントロールプレーン、`publicAddresses`に書いていないノードも含む。有効にできるのは、どのノードでも80と443で待ち受けるのが公開の入口だけの場合である。kube-apiserverが443で待ち受ける構成では、有効にしない。クラウドのファイアウォールで公開の80と443の接続元を絞っていても、クラスタの中からの通信には効かないと考えられる（未確認）。

**退けた案:**

- 変えない: 開く範囲が最も狭く、安全である。同じクラスタのApplicationを公開URLで呼べないままになる。
- `policyCIDRMatchMode=nodes`: 開くアドレスは、許可に書いたものに限られる。ベータで、全クラスタのCiliumの設定が前提になる。ノードを含む範囲の許可がノードに効くようになり、ポートの指定の無い`/24`の許可では10250と6443も開いた。同じノードの`hostPort`には、やはりコントローラへの許可が要る。
- コントローラへの許可だけ: ノードは開かない。接続元と同じノードの`hostPort`にしか届かないので、複数ノードでは足りない。

