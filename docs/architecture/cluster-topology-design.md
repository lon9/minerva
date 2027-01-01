# クラスタ構成設計（シングルクラスタ / マルチクラスタ）

どのK8sクラスタに何をデプロイし、クラスタ間でどの向きに通信するかをまとめる。サービスの論理構成は [control-plane-architecture.md](./control-plane-architecture.md)、決定の経緯は [ADR-0097](../adr/0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)、進捗と実機確認の記録は [multi-cluster-helm-implementation-todo.md](../todo/multi-cluster-helm-implementation-todo.md)、スケール方式は [scalability-design.md](./scalability-design.md) を正とする。本書はそれらを横断して「配置」と「通信方向」を一覧にする。

> 作成時点（2026-11-08）の整理。dev の値は `deploy/dev/cluster/` と `stack-values/`、本番の公開経路は `deploy/helm/traefik` を一次情報とした。食い違いを見つけたらコード側を正として本書を直す。

## 1. 用語

| 用語 | 意味 |
|---|---|
| Platformクラスタ | コントロールプレーン（gRPCのadmin系、IAM、Hydra、データストア、zot、Traefik）を載せるK8sクラスタ |
| ワークロードクラスタ | テナントのApplication・Build・Release等のCRDとワークロードを載せるK8sクラスタ。規模に応じて複数持つ（ADR-0097、1クラスタ50,000 Applicationを目標） |
| 兼用構成 | PlatformとワークロードのK8sクラスタを1つで兼ねる最小構成。クラスタ一覧（project-admin）に自分自身を1件だけ登録する |
| Storageクラスタ | SeaweedFSとその入り口・監視だけを載せる、Platformとは別のK8sクラスタ（任意）。ワークロードクラスタではなく、クラスタ一覧（project-admin）には登録しない。設計は [storage-cluster-separation-design.md](../design/storage-cluster-separation-design.md) |

## 2. シングルクラスタ（兼用構成）

小規模・開発向け。クラスタが1つなので、クラスタ間の通信は存在しない。controllerもadmin系も同じクラスタにいて、クラスタ一覧の `default` 1件を引く。

```mermaid
flowchart LR
  user([ユーザー / CLI / SDK])
  tenant([エンドユーザー<br/>テナントのアプリ利用者])
  subgraph K["K8sクラスタ（default）"]
    direction TB
    traefik["Traefik<br/>(AuthN / TLS / レート制限)"]
    subgraph CP["コントロールプレーン"]
      admin["各 *-admin<br/>(gRPC)"]
      iam["IAM<br/>(authz / admin / nodeagent)"]
      hydra["Hydra"]
    end
    subgraph WL["ワークロード側"]
      ctrl["orchestrator / build-controller<br/>/ routing-controller"]
      crd[("CRD<br/>(etcd)")]
      apps["テナントの Pod"]
    end
    data[("Postgres / Valkey / NATS<br/>ClickHouse / Storage")]
    zot["zot（レジストリ）"]
  end
  user --> traefik --> admin
  tenant -- "<slug>-<hash>.default.apps.<domain>" --> traefik
  traefik --> apps
  admin --> iam
  admin --> data
  admin -- "CRD読み書き<br/>(kubeclient)" --> crd
  ctrl -- watch --> crd
  ctrl --> apps
  ctrl -- "token取得 / 通知" --> hydra
  ctrl -- "build push" --> zot
```

- admin系は `kubeclient` でCRDを読み書きし、controllerが同じapiserverをwatchする。接続先は `default` の1件。
- エンドユーザーがテナントのアプリを開く経路は、同じTraefikからテナントのPodへ直接届く。マルチクラスタの `tenant → w1tr → w1apps` と同じ型で、違いはTraefikがPlatformと共用になる点だけ（公開名はADR-0080）。
- `kubeClusters` に複数のクラスタを書かなければ、この構成のまま動く（チャート側の受け口は共通）。

## 3. マルチクラスタ

Platformクラスタ1つとワークロードクラスタN個。Projectは作成時に1つのワークロードクラスタに固定され（`projects.cluster_id`、fill-first）、以後移らない。

```mermaid
flowchart TB
  user([ユーザー / CLI / SDK])
  tenant([エンドユーザー<br/>テナントのアプリ])

  subgraph P["Platformクラスタ（小さなK8s）"]
    direction TB
    ptraefik["Traefik<br/>web / internal / workload / tenantnats"]
    padmin["application-admin / build-admin /<br/>release-admin / config-admin /<br/>database-admin / routing-admin ほか"]
    piam["IAM / Hydra / project-admin<br/>（clusters 一覧・cluster_id）"]
    pdata[("Postgres / Valkey / NATS<br/>ClickHouse / Storage(S3)※")]
    pzot["zot（レジストリ 1つ）"]
    pnats["tenant NATS"]
    potel["otel-collector"]
  end

  subgraph W1["ワークロードクラスタ A"]
    direction TB
    w1tr["Traefik + Flagger"]
    w1ctrl["orchestrator / build-controller /<br/>routing-controller"]
    w1na["iam-nodeagent"]
    w1auth["workload-auth"]
    w1crd[("CRD / etcd")]
    w1apps["テナントの Pod"]
    w1obs["Prometheus / VictoriaLogs /<br/>log-collector"]
  end

  subgraph W2["ワークロードクラスタ B（Aと同じリリース構成）"]
    w2["…"]
  end

  user --> ptraefik --> padmin
  padmin --> piam
  padmin --> pdata

  padmin == "①CRD読み書き<br/>kubeconfig(tokenFile)<br/>PlatformのissuerをOIDC信頼" ==> w1crd
  padmin -. "同様" .-> W2

  w1ctrl -- "②Hydra token(client_credentials)<br/>notification / storage / registry 等" --> ptraefik
  w1na -- "③mTLS gRPC<br/>iam-authz" --> ptraefik
  w1apps -- "④S3 / CNPGバックアップ" --> ptraefik
  w1apps -- "⑤tenant NATS (SNI passthrough)" --> ptraefik
  ptraefik --> pnats
  w1ctrl -- "⑥build push" --> ptraefik
  w1apps -- "⑥kubelet pull<br/>(ノードのcontainerd)" --> ptraefik
  ptraefik --> pzot
  w1auth -- "②Hydra JWKS取得<br/>(Application tokenの検証)" --> ptraefik
  w1tr -. "⑧トレース OTLP/gRPC<br/>mTLS" .-> ptraefik
  ptraefik -.-> potel
  w1apps -- "⑨Workload Identity交換<br/>(web entryPoint、ForwardAuthなし)" --> ptraefik

  w1ctrl -- watch --> w1crd
  w1ctrl --> w1apps
  w1auth --> w1na
  piam -. "⑦JWKS取得<br/>(クラスタ別issuer)" .-> w1crd
  tenant --> w1tr --> w1apps
```

※ Storage（SeaweedFS）は既定ではPlatformと同居する。専用のStorageクラスタに置く選択肢もある（3.5）。

### 3.1 クラスタ間の通信方向

| # | 向き | 用途 | 認証・保護 | 本番の経路 | 出典 |
|---|---|---|---|---|---|
| ① | Platform → ワークロード | admin系がCRDを読み書き（Projectの `cluster_id` で接続先を選ぶ）。workloadobs-admin（とそれを使うmetering）が、ワークロード側のPrometheus・VictoriaLogsをapiserverのservice proxy経由で引くのも同じ経路（ADR-0099） | kubeconfigの `tokenFile`（Platform Pod自身のprojected token）。ワークロード側apiserverがPlatformのissuerをOIDCで信頼（AuthenticationConfiguration） | ワークロードのapiserverへ直接 | todo「クラスタ間の配線」3、ADR-0097 |
| ② | ワークロード → Platform | controllerのHydraトークン取得、notification ingest、storage-platform、application-platform、registry token。workload-authによるHydra JWKS取得（Application tokenの検証、`/.well-known/jwks.json` のみ・認証なし） | クラスタ別のHydra client（クライアントIDから送信元クラスタを識別）、ForwardAuth、送信元IP単位のレート制限 | Traefik workload entryPoint（`hydra.` の `/oauth2/token` とJWKS、Host無しのPlatform RPC） | todo Phase 4 |
| ③ | ワークロード → Platform | iam-nodeagentの上流（iam-authz） | mTLS（クライアント証明書はクラスタごと、TLS 1.3） | workload entryPointの `iam-authz.` + `/paas.iam.v1.IamAuthzService/CheckPermission` と `.../CheckPermissions` の完全一致のみ（IMP-10） | todo Phase 4 |
| ④ | ワークロード → Platform | orchestratorのobjectStore、CNPGバックアップ（Storage S3） | S3認証 + レート制限 | workload entryPointの `s3.` | 同上 |
| ⑤ | ワークロード → Platform | 利用側PodのtenantNATS（4222） | NATSの `.creds`（アカウント分離）。経路は暗号化と到達性のみ | Traefik TCP entryPoint `tenantnats`（`HostSNI(nats.…)`、TLS passthrough） | 同上、ADR-0046 |
| ⑥ | ワークロード → Platform | イメージのpush（build-controller）とpull（ノードのcontainerd） | `registry-kubelet-<cluster>` の資格情報。そのクラスタ配置のProjectのイメージだけpull可（ADR-0073 8） | web entryPointの `registry.`（`/token` は優先度200） | todo 5、Phase 4 |
| ⑦ | Platform → ワークロード | IAMがWorkload Identityのトークン検証に使うJWKSを取得 | 認証不要の公開OIDC discovery（`iss` から対応JWKSを引き、`(issuer, subject)` でBindingを引く） | ワークロードのapiserver（devでは `k8s-oidc-proxy-workload` 経由） | ADR-0097 |
| ⑧ | ワークロード → Platform | ワークロード側Traefikのトレース（controllerはスパンを作らないため対象外、ADR-0131）。ワークロード側にcollectorは置かず、Platformのotel-collectorへ直接OTLP/gRPCで送る | クラスタごとのクライアント証明書によるmTLS、送信元IP単位のレート制限。クラスタIDをリソース属性に付ける | workload entryPointの `otlp.` + `TraceService`（iam-authzと同じ型）。Platform側のルートとmTLSは実装済み（`workload-otlp`、未コミット）。送信側はチャートの `otlpEndpoint`（既定は空）があるだけで、クライアント証明書の配線は確認できていない | ADR-0131（accepted） |
| ⑨ | ワークロード → Platform | ワークロードのPodがprojected ServiceAccountトークンをIAMに渡して最初のBearerトークンを得る（`ExchangeWorkloadIdentityToken`） | リクエスト本文のトークンをIAM Admin自身が検証（署名・alg・iss/aud/exp・Binding）。ForwardAuthなし、送信元IP単位のレート制限と同時実行数制限 | **web** entryPointの単一手続きパス（workload entryPointではない） | ADR-0063 / 0067、`workload-identity-routers.yml` |

ワークロードクラスタ同士が直接通信する経路はない（「各クラスタのcontroller → Platform（ハブ）」に限る）。SPIFFE/SPIREは導入しない（ADR-0097）。

### 3.2 リリースの配置

| 置き場所 | リリース | 備考 |
|---|---|---|
| Platformのみ | hydra, iam-admin/authz, project-admin, organization-admin, notification-*, audit-*, storage-*, registry-admin, zot, config-admin, application-admin, application-webhook, release-admin, build-admin, workloadobs-admin, database-admin, kv-admin, workspace-admin, metering-admin, ai-admin, secret-admin, manifest-admin, pubsub-admin, function（admin）, routing-admin, web-console, mcp-adapter, postgres, valkey, nats, nats-tenant, clickhouse | `kubeClusters`（複数クラスタのkubeconfig）を受けるのはadmin系。`project-admin` は `clusters`（id / arch / api_server_url / oidc_issuer / jwks_url / 各線の初期値。状態と線はDBが正で、Operator向けRPCで変える。ADR-0146） |
| ワークロード側のみ | orchestrator, build-controller, routing-controller, workload-auth, log-collector, database-backup-credentials, flagger, victorialogs, prometheus, kube-state-metrics | controllerは「クラスタごとに1リリース」。HAは `replicas: 2`（leader electionが自動で有効） |
| 両方 | iam-nodeagent, traefik, paas-crds, workload-rbac | `paas-crds` / `workload-rbac` は全ワークロードクラスタに入れる。Platformクラスタに必要なのは、ワークロードを兼ねる場合（兼用構成、devの `minerva-dev`）だけ。CRDを持たない純粋なPlatformには要らない |
| 機能依存（4列目） | cloudnative-pg, plugin-barman-cloud, database-backup-credentials（`database`） | `WORKLOAD_FEATURES=database` で有効化。機能は `database` だけ。Knative は機能依存ではなく、orchestrator の pre-install フック（`deploy/cluster/knative/apply.sh`）が常に入れる |

4列目は dev の軽量化用。本番は Project の配置が機能を見ないため、新しい Project を受け入れる全ワークロードクラスタに knative / cloudnative-pg 系 / flagger を入れる（orchestrator は `knativeEnabled` / `flaggerEnabled` を true にする）。

dev の定義は `deploy/dev/cluster/stack-values/releases.tsv`（Platform）と `releases-workload.tsv`（ワークロード。Platformの部分集合で、同じ順序であることがテストで固定されている）。クラスタ固有の値は `stack-values/clusters/<id>/`。

### 3.3 配置の決定（要約）

- 配置の単位はProject。1つのProjectのEnvironment・Applicationは同じクラスタに置く。
- 割り当てはCreateProject時のfill-first。容量は実Application数ではなく、Projectが確保したクォータの合計（単位）で数える。
- クラスタごとに、新しいProjectの配置を止める線と、予約を拒否する線を分けて持つ（単位の合計と、Functionの数。ADR-0146）。
- クラスタの追加は当面、設定による手作業（Helmリリース群と `clusters` の登録）。Cluster APIは使わない。
- テナントのアプリの公開名は `<slug>-<hash>.<cluster>.apps.<domain>`。DNSはクラスタごとのワイルドカードで、各クラスタのTraefikに向ける（ADR-0080）。

### 3.4 Platformのentry point

Platformの外部入口は用途別に分かれる（`deploy/helm/traefik`）。

| entryPoint | 用途 | 到達元 |
|---|---|---|
| web | Console、テナントAPI、CLI、registry（⑥）、Hydra public、Workload Identity交換（⑨） | ユーザー、ワークロードクラスタ（⑥⑨）。HydraのトークンとJWKSをワークロードが引く経路は下のworkload側（②） |
| internal | Operator向け・サービス間（ADR-0096） | クラスタ内の許可された対向のみ（NetworkPolicy） |
| workload | ワークロードクラスタ → Platformの送信（②③④⑧） | ワークロードクラスタ（mTLS / ForwardAuth / レート制限） |
| tenantnats | tenant NATS（⑤、TCP + SNI passthrough） | ワークロードクラスタの利用側Pod |
| metrics | Prometheusのscrape | Prometheusのみ |

### 3.5 共有サービスの配置とProject間の共有

- Storage（SeaweedFS）の置き場所は、構築者がデプロイ時に選ぶ。既定はPlatformと同居で、データ面の隔離や独立したスケールが要るときは専用のStorageクラスタに置く（設計: [storage-cluster-separation-design.md](../design/storage-cluster-separation-design.md)、実装は [storage-cluster-separation-implementation-todo.md](../todo/storage-cluster-separation-implementation-todo.md)、2026-12-05時点で、Storageクラスタ用の values・入り口・監視・filerのスナップショットは追加済みで、Storageクラスタ側はKindで確認済み。Platformのポッドから別クラスタの入り口へTLSで届く通しは未了。セルの骨格は実装済み）。いずれもPlatform全体で1か所で、ワークロードクラスタごとには置かない。公開名（`s3.`）は変わらず、Traefikのupstreamだけが変わる。総量を増やす複数SeaweedFS（セル化）は[ADR-0148](../adr/0148-storage-cells-assign-each-bucket-to-one-of-several-seaweedfs.md)。
- PubSub（tenant NATS）の置き場所も、構築者がデプロイ時に選ぶ。既定はPlatformと同居で、メモリ・ディスク・障害を切り離したいときは専用のNATSクラスタに置く（設計: [tenant-nats-cluster-separation-design.md](../design/tenant-nats-cluster-separation-design.md)、[ADR-0150](../adr/0150-dedicated-tenant-nats-cluster-behind-a-load-balancer-without-traefik.md)、2026-12-05時点で決定済み（ADR-0150）、kindでのスパイクまで）。入り口はLoadBalancer直で、公開名（`nats.`）は変えずDNSだけを向け直す。
- zot（Registry）はPlatform側に集約し、ワークロードクラスタごとには置かない。PubSub（tenant NATS）も、ワークロードクラスタごとには置かない（専用のNATSクラスタに分けても、Platform全体で1か所であることは変わらない）。Project間でイメージ・データ・メッセージを共有できる余地を残すためで、集約していれば接続先がProjectの所属クラスタで変わらず、共有は認可だけの問題になる。クラスタごとに分けると、別クラスタのProjectが持つリソースへの接続先と公開経路が、クラスタの数だけ増える。
- Registryのpull帯域が問題になった場合は、zotを移さず、各ワークロードクラスタにpull-throughキャッシュを置く（ADR-0097、scalability-design.md。未実装）。
- Project間で共有するのはRegistry、Storage、PubSubだけで、Organizationの内外を問わずIAMの権限（他Projectの主体へのRoleBinding）で制御する。他Projectの主体への付与は、別クラスタに置いた2つのProjectで検証済み（2026-11-09〜11、[multi-cluster-helm-implementation-todo.md](../todo/multi-cluster-helm-implementation-todo.md)の「Project間連携の検証」）。
  - 付与は、他ProjectのServiceAccount・Groupを`principal`にしたRoleBindingで効く。付与元のProjectに対する権限は付かず、削除すると5秒以内（Node AgentのL1 TTL）に失効する。`CreateRoleBinding`は、principalとroleの存在、カスタムロールの所属Project、呼び出し元がそのロールの全権限を持つことを検証する（権限昇格の防止）。principalの所属Projectは意図的に検証しない（他Projectへの共有のため）。
  - PubSubは種類別の権限（`pubsub.publisher` / `pubsub.subscriber`）で資格情報の発行を絞る。Storageはアクセス種別（read / write / delete）ごとに権限を見る。いずれも付与前は拒否される。
  - Registryは静的なkubelet資格情報をやめ、Podのトークンから導出するProject agentで判定する（[ADR-0132](../adr/0132-derive-project-agent-principal-from-pod-token-for-kubelet-image-pull.md)）。共有は持ち主のProjectが相手のProject agentに読み取りを付ける。
  - 未確認: Userを`principal`にした付与、クラスタをまたぐWorkload Identityの交換結果とRoleBindingの一致、A側クラスタのPodからのNATS・S3の実接続、アプリ間連携（ADR-0122）。拒否を対象Projectの監査ログに`denied`で残す対応は、IAM・Project・Registryのトークン発行を除き未実装。
- DatabaseとApplicationは共有しない。アプリ間は公開エンドポイントとAPIで連携する（ADR-0122、ADR-0113）。DBはEnvironment内の接続のみ（ADR-0117）。
- GitHub Appのインストールは1つのProjectにだけ紐づける（ADR-0121）。複数Projectで共有する場合は、Projectごとのリポジトリ許可リストなどを備えた別ADRで緩める。

## 4. 本番とdevの構成差

| 項目 | 本番 | Kindスタック（マルチ） | ホスト実行（goreman） |
|---|---|---|---|
| Platform | 小さなK8s（k3s等）。Helm | `minerva-dev`（kind、Helm） | ホスト上のプロセス（Procfile）。インフラは `docker-compose.yml`（Postgres、Valkey、NATS、tenant NATS、Hydra、ClickHouse、otel-collector、Jaeger、Prometheus） |
| ワークロード | ワークロードクラスタ（Helm） | `minerva-dev-wl2` 等（kind、`stack.sh workload`）。単一構成では同一クラスタで兼用 | kindのワークロードクラスタを併用（11/7の通し確認の構成） |
| ワークロード → Platformの経路 | Traefik（workload / web / tenantnats）、LB経由 | `platform-expose.yaml` のNodePort（web 30800 / workload 30802 / S3 30833 / zot 30500 / registry token 30103 / Hydra 30444 / iam-authz 30095 / tenant NATS 30422）。docker network上の `minerva-dev-control-plane:<port>` | localhost上のポート |
| ワークロード → Platformの保護 | mTLS、ForwardAuth、レート制限 | NodePort + `platform-expose-policy.yaml`（CiliumNetworkPolicy）。iam-authzのmTLSはwl2で再現 | なし |
| Platform → ワークロード | OIDC信頼のtokenFile | projected token（`tokenFile`。`kube-clusters.sh`）。長寿命SAトークンはJWKSプロキシだけが使う | 同左 |
| ホストからのアクセス | LB | port-forward（8000 web / 8001 operator / 4444 Hydra） | 直接 |
| ドメイン | 実ドメイン | `localtest.me` | `localtest.me` |
| replica | 冗長 | 1 | 1 |

- Kindスタックとホスト実行は、同じクラスタで両方は動かさない（zot等の同名オブジェクトが衝突する）。手順は [RUNBOOK.md](../guides/RUNBOOK.md)、設計は [kind-stack-design.md](../design/kind-stack-design.md)。
- 本番でDocker Compose運用は採らない（デプロイ定義がK8s前提のため、ADR-0097）。Composeは開発のインフラ起動に限る。

### 4.1 ホスト実行（docker-compose + goreman）の構成図

日常の開発で使う構成（`make dev-up` → `make dev`）。K8sは使わず、インフラは `docker-compose.yml`、サービスは goreman（`Procfile`、各Goサービスは air でホットリロード）がホストのプロセスとして動かす。サービス同士は localhost のポートで話す。

```mermaid
flowchart LR
  user([ブラウザ / CLI])

  subgraph H["ホスト（WSL2）"]
    direction TB
    subgraph GM["goreman（make dev）"]
      direction TB
      tr["traefik<br/>:8000 web / :8001 internal / :8002 workload"]
      svc["iam-authz :9095 / iam-admin :8081 /<br/>project-admin / notification-* /<br/>organization-admin / mcp-adapter"]
      web["web-console / operator-console<br/>(Vite)"]
      opt["opt-in: audit-* / pubsub-admin /<br/>application-admin / orchestrator ほか<br/>(FEATURES=…)"]
    end
    subgraph DC["docker-compose（make dev-up）"]
      direction TB
      pg[("Postgres :5432")]
      vk[("Valkey :6379")]
      nats["NATS :4222<br/>tenant NATS :4223"]
      hydra["Hydra :4444 public / :4445 admin"]
      ch[("ClickHouse :9000<br/>FEATURES=audit")]
      o11y["otel-collector :4317 / Jaeger :16686 /<br/>Prometheus :9090<br/>FEATURES=o11y"]
    end
  end

  user --> tr --> svc
  user --> web
  svc --> pg & vk & nats & hydra
  opt --> ch
  svc & opt -. "OTLP" .-> o11y
```

- 固定の組は「goreman = サービスのプロセス」「docker-compose = ステートフルなインフラ」。`make dev-up` を先に実行する。
- 常時起動するのは `DEV_PROCS`（iam-authz、iam-nodeagent、iam-admin、project-admin、notification-worker/admin、organization-admin、mcp-adapter、両Console、traefik）。それ以外は `FEATURES` で追加するオプトインで、K8sを要するもの（application-admin、orchestrator など）は `KUBECONFIG` が必要。
- 本番のTraefikと違い、K8s上のNetworkPolicy、mTLS、LoadBalancerは存在しない。

#### マルチクラスタ確認時（ホスト実行 + kind）

ワークロードクラスタだけをkind（`mc-a`、`mc-b`、または `minerva-dev-wl2`）で動かし、Platform側はホストのプロセスのまま使う。2026-11-07に通し確認した構成。

```mermaid
flowchart LR
  subgraph H["ホスト"]
    direction TB
    plat["Platform側のプロセス<br/>(goreman: project-admin / application-admin /<br/>iam-authz / iam-admin ほか)"]
    orchA["orchestrator A<br/>(KUBECONFIG=A、別プロセス)"]
    orchB["orchestrator B<br/>(KUBECONFIG=B、別プロセス)"]
    oidc["kubectl proxy :8118 / :8119<br/>(JWKS匿名公開)"]
    dc[("docker-compose<br/>Postgres / Hydra ほか")]
  end
  subgraph KA["kind クラスタ A"]
    crdA[("CRD / etcd")]
    podA["Pod"]
  end
  subgraph KB["kind クラスタ B"]
    crdB[("CRD / etcd")]
    podB["Pod"]
  end
  plat -- "CRD読み書き<br/>(kubeconfig、cluster_idで選択)" --> crdA & crdB
  orchA -- watch --> crdA
  orchB -- watch --> crdB
  oidc -. "JWKS" .-> KA & KB
  plat -. "issuerごとにJWKSを引く" .-> oidc
  podA & podB -. "Workload Identity交換<br/>ホストIP:8081(IAM)" .-> plat
  plat --> dc
```

- Platform → ワークロード: ホストのサービスが、クラスタごとのkubeconfigでCRDを読み書きする。Projectの `cluster_id` で接続先を選ぶ。
- ワークロード → Platform: kind内のPodがホストのIP（IAMは `:8081`）に到達して、Workload Identityの交換が成功することを確認した。
- Workload IdentityのJWKSは `kubectl proxy`（8118、8119）で匿名公開し、`PROJECT_ADMIN_CLUSTERS` の `jwks_url` に入れる。kindは `service-account-issuer` をクラスタごとに変える（既定は全クラスタ同一で、`(issuer, subject)` が区別できない）。
- 各クラスタのorchestratorは、`KUBECONFIG` と `ORCHESTRATOR_METRICS_ADDR` を変えた別プロセス。
- 確認できたのはfill-first配置、所属クラスタだけへのCRD作成、クラスタごとのreconcile、issuer別のトークン交換。ApplicationのPod実起動（Build、Release、zot、BuildKit、gVisor）はこの構成では未確認で、Kindスタック側（wl2）で確認した。
- 再現手順と罠は [application-execution-implementation-todo.md](../todo/application-execution-implementation-todo.md) の「マルチクラスタ」節を参照。

## 5. 未決・未着手

未決・未着手の項目は [multi-cluster-helm-implementation-todo.md](../todo/multi-cluster-helm-implementation-todo.md) の「構成図（cluster-topology-design）由来の未決・未着手」に移した。
