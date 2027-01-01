# コントロールプレーン アーキテクチャ設計

## 1. 前提・決定事項

| 項目 | 決定 |
|---|---|
| 実装言語 | Go |
| データプレーン | Kubernetes（ユーザーワークロードの実行基盤） |
| サービス間通信 | gRPC |
| フェーズ | 実装中。IAM/Project/Organization/Audit/Notification/Storage/Container Registry/CLI・SDK/Web Console/MCP Adapterと、Application実行基盤のApplication/Build/Release/Orchestrator（CaaS本体）とConfig/Secrets・Workload Observabilityは実装済み。Routing Service（カスタムドメイン、Helm・本番展開を除く）・PubSub Service・Function Service（FaaS、Helmの実インストールを除く）は実装済み、AI Service（サーバー側AI、BYOK、Phase 7までのサーバー・SDK・CLI・Console・Helm chart、実クラスタ・負荷確認を除く）は実装済み、Database Service（マネージドPostgreSQL、CloudNativePG。Helm chartはあるが実クラスタへの`helm install`・本番相当ノードでの容量実測を除く）・Metering Service（利用量の収集・保存・参照、Helmの実クラスタ展開を除く）・KV Service（Valkey、`kv-admin`。Helmの実クラスタ展開・複数ノードでの容量実測を除く）も実装済み、Billingは未着手（8章参照） |

本ドキュメントは、Kubernetes をデータプレーンとして利用する PaaS 基盤のコントロールプレーンを、Go + gRPC のマイクロサービスとして設計するための土台となる。

## 2. 全体レイヤー構成

```
┌─────────────────────────────────────────────┐
│ Client Layer:  CLI / SDK / Web Console       │  ← Web Console（Tenant Console / Operator Console、[ADR-0017](../adr/0017-operator-authority-separated-from-tenant-rbac.md)）の設計は [web-console-design.md](../design/web-console-design.md)。CLI/SDKの設計は [cli-sdk-design.md](../design/cli-sdk-design.md)。テナント/オペレータ向けのSDK/CLI/MCP利用ガイド・リファレンスをprotoから自動生成し各Web Consoleで配信する仕組みは [docs-portal-design.md](../design/docs-portal-design.md)
└───────────────────┬───────────────────────────┘
                    │ gRPC / gRPC-Web / Connect(ADR-0014)
┌───────────────────▼───────────────────────────┐
│ Edge Layer:    API Gateway                    │
│  - AuthN (OIDC/JWT検証) / TLS終端 / rate limit │
└───────────────────┬───────────────────────────┘
                    │ gRPC (現状は平文)
┌───────────────────▼───────────────────────────┐
│ Control Plane Services (Go, 各々1 gRPCサービス) │
│  IAM / Project / Organization / Application /  │
│  Build / Release / Orchestrator / Storage /    │
│  Registry / Audit / Notification / Routing /   │
│  PubSub / Function / Config / WorkloadObs / AI │
│  Database / KV / Metering / Manifest           │
│  (計画: Billing)                                │
└───────────────────┬───────────────────────────┘
                    │ K8s API (CRD書き込み/watch)
┌───────────────────▼───────────────────────────┐
│ Data Plane:    Kubernetes Cluster(s)          │
│  - Namespace = Project/Environment            │
│  - Deployment/Service/Ingress/HPA等            │
└─────────────────────────────────────────────┘
```

### 2.1 サービス粒度の詳細図（実装状況付き）

実線＝実装済みの主経路、破線＝「フォールバック/動的解決の二次経路」（凡例は各図の直後に明記）。経路は2026-10-07時点（`manifest-admin`は2026-12-23時点）のコード（各`cmd/*/config.go`・`main.go`・`deploy/helm/traefik/dynamic/`の実ファイル）で照合している。IAM/Project/Audit/Notificationの内部プロセス分割やConsole経路分離（[ADR-0017](../adr/0017-operator-authority-separated-from-tenant-rbac.md) / [ADR-0022](../adr/0022-iam-platform-admin-network-boundary.md)）は本図の通りだが、**内部呼び出しの詳細は関心事ごとに図を分けている**：認証基盤（Hydra/Google）は[2.2](#22-認証基盤hydragoogleへの経路)、`pkg/authz`・`IamPlatformAdminService`・`OrganizationPlatformAdminService`・`ServiceOperatorService`等の内部サービス呼び出し（Traefik経由と直接gRPCが混在）は[2.3](#23-内部信頼サービス呼び出しメッシュ)、監査ログ・通知のingestパイプライン（ブローカーなし、[ADR-0048](../adr/0048-audit-log-ingest-without-broker.md) / [ADR-0053](../adr/0053-notification-ingest-without-broker.md)）は[2.4](#24-イベントingestパイプライン監査ログ通知)、データストア接続は[2.5](#25-データストア接続)を参照。

```mermaid
flowchart TB
    subgraph client["Client Layer"]
        tenantweb["Tenant Console"]
        operatorweb["Operator Console<br/>(ADR-0017)"]
        cli["CLI / SDK<br/>(minerva / minerva-operator)"]
    end

    subgraph edge["Edge Layer — Traefik (ADR-0002)"]
        traefikpub["Traefik: public entryPoint<br/>TLS終端 / AuthN / rate limit"]
        traefikint["Traefik: internal entryPoint<br/>VPN/内部網限定 (ADR-0022)"]
    end

    subgraph cp["Control Plane Services (Go + gRPC)"]
        iamadmin["IAM Admin<br/>(IamAdminService)"]
        platformadmin["IAM Platform Admin<br/>(IamPlatformAdminService,<br/>cmd/iam-adminの第2ポート, ADR-0022)"]
        iamauthz["IAM Authz"]
        projectadmin["Project Admin"]
        orgadmin["Organization Admin<br/>(OrganizationService /<br/>OrganizationPlatformAdminService)"]
        app["Application Service"]
        build["Build Service"]
        release["Release Service"]
        orch["Orchestrator<br/>(K8s Controller)"]
        storage["Storage Service<br/>(StorageService /<br/>StoragePlatformAdminService)"]
        registry["Container Registry<br/>(registry-admin + zot)"]
        routing["Routing Service"]
        pubsub["PubSub Service<br/>(pubsub-admin)"]
        fnsvc["Function Service<br/>(function-admin /<br/>workload-auth)"]
        dbsvc["Database Service<br/>(database-admin)"]
        kvsvc["KV Service<br/>(kv-admin)"]
        wssvc["Workspace Service<br/>(workspace-admin)"]
        secretsvc["Secret Service<br/>(secret-admin)"]
        config["Config/Secrets Service<br/>(config-admin)"]
        workloadobs["Workload Observability<br/>(workloadobs-admin)"]
        aisvc["AI Service<br/>(ai-admin)"]
        metering["Metering Service<br/>(metering-admin)"]
        manifestsvc["Manifest Service<br/>(manifest-admin)"]
        auditadmin["Audit Admin<br/>(AuditService,<br/>AuditPlatformAdminService,<br/>RetentionService)"]
        notifadmin["Notification Admin<br/>(NotificationService,<br/>NotificationPlatformAdminService)"]
        notifworker["Notification Worker<br/>(ingest/fan-out,<br/>ServiceOperatorService)"]
        mcp["MCP Adapter"]
    end

    subgraph data["Data Plane"]
        k8s["Kubernetes Cluster<br/>Namespace = Project/Env"]
    end

    tenantweb --> traefikpub
    cli --> traefikpub
    operatorweb --> traefikint

    traefikpub -- "ForwardAuth: JWT検証" --> iamauthz
    traefikpub --> iamadmin
    traefikpub --> projectadmin
    traefikpub --> orgadmin
    traefikpub --> notifadmin
    traefikpub --> auditadmin
    traefikpub --> mcp
    traefikpub --> app
    traefikpub --> build
    traefikpub --> release
    traefikpub --> storage
    traefikpub --> registry
    traefikpub --> routing
    traefikpub --> pubsub
    traefikpub --> fnsvc
    traefikpub --> kvsvc
    traefikpub --> wssvc
    traefikpub --> secretsvc
    config -- "AccessSecretVersion<br/>(呼び出し元のトークン)" --> traefikpub
    traefikpub --> dbsvc
    traefikpub --> config
    traefikpub --> workloadobs
    traefikpub --> aisvc
    traefikpub --> metering
    traefikpub --> manifestsvc
    manifestsvc -- "リソースの読み書き<br/>(呼び出し元のトークン)" --> traefikpub

    mcp -- "SDKクライアント (Tenant)" --> traefikpub
    mcp -- "SDKクライアント (Operator)" --> traefikint

    traefikint -- "ForwardAuth: JWT検証のみ<br/>CheckPermissionなし" --> iamauthz
    traefikint --> platformadmin
    traefikint --> auditadmin
    traefikint --> projectadmin
    traefikint --> notifadmin
    traefikint --> notifworker
    traefikint --> app
    traefikint --> build
    traefikint --> release
    traefikint --> storage
    traefikint --> registry
    traefikint --> routing
    traefikint --> pubsub
    traefikint --> fnsvc
    traefikint --> kvsvc
    traefikint --> wssvc
    traefikint --> secretsvc
    traefikint --> config
    traefikint --> workloadobs
    traefikint --> dbsvc
    traefikint --> metering
    traefikint --> manifestsvc
    traefikint --> aisvc
    traefikint --> mcp

    orch -- "CRD reconcile" --> k8s
    registry -- "システムバケット<br/>(sys-registry-blobs)" --> storage

    classDef done fill:#1f8a5a,stroke:#166944,color:#ffffff
    classDef edgeNode fill:#3652c9,stroke:#243a94,color:#ffffff

    class tenantweb,operatorweb,cli,iamadmin,platformadmin,iamauthz,projectadmin,orgadmin,auditadmin,notifadmin,notifworker,mcp,app,build,release,orch,storage,registry,routing,pubsub,fnsvc,config,workloadobs,aisvc,dbsvc,kvsvc,wssvc,secretsvc,metering,manifestsvc,k8s done
    class traefikpub,traefikint edgeNode
```

凡例: 緑＝実装済み、青＝Edge層。破線は凡例を各図の直後に記載（現在、2.1の図に未実装サービスは無い。Billingは未設計のため図に描かない）。

**注意**: `mcp --> traefikpub`/`mcp --> traefikint`、`config --> traefikpub`、`manifestsvc --> traefikpub`は、Control Plane層からEdge層へ戻る接続で、1章冒頭のレイヤー図が示すClient→Edge→Control Plane→Data Planeの一方向構成に対する例外。MCP Adapterは薄い変換層に徹し、Gateway経由で他のControl Plane Servicesへ通常のgRPCクライアントとしてアクセスする設計（4章参照）のため、意図的な接続であり実装漏れではない。`config-admin`は、呼び出し元のトークンのまま値を読むためにGatewayを通る（[ADR-0153](../adr/0153-secret-service-postgres-secretbox-versioned-secrets-read-via-workload-identity.md)）。`manifest-admin`も同じで、マニフェストの適用を本人の権限で認可・監査させるためにGatewayを通る（[ADR-0179](../adr/0179-web-console-provisioning-through-a-manifest-service-with-registered-templates.md)）。

**Traefikルーター一覧（実ファイルで検証済み）**

*public entryPoint*（ForwardAuthはJWT検証のみ。RPCごとのCheckPermissionは各サービス内部）:
- `web-console-iam-admin-api` → IAM Admin（`deploy/helm/traefik/dynamic/routers.yml`／`local/routers.yml`）
- `web-console-project-admin-api` → Project Admin（`routers.yml`／`local/routers.yml`）
- `web-console-organization-admin-api` → Organization Admin（`routers.yml`／`local/routers.yml`）
- `web-console-notification-admin-api` → Notification Admin（`routers.yml`／`local/routers.yml`）
- `web-console-audit-api` → Audit Admin（`routers.yml`／`local/routers.yml`。2026-09-25、prod未反映だった既知のデプロイギャップを解消）
- `workload-identity-exchange-api` → IAM Admin（`ExchangeWorkloadIdentityToken`。テナントのワークロードが呼ぶため`web` entryPoint、`workload-identity-routers.yml`）
- `web-console-application-admin-api` / `web-console-application-admin-jobs-api` / `web-console-build-admin-api` / `web-console-release-admin-api` / `web-console-storage-admin-api` / `web-console-registry-admin-api` → 各サービスのadmin（`routers.yml`。procedureパスのprefixで振り分け）
- `web-console-config-admin-api` / `web-console-workloadobs-admin-api` → Config/Secrets・Workload Observabilityのadmin（`routers.yml`。procedureパスのprefixで振り分け）
- `web-console-database-admin-api` → Database Admin（`DatabaseService`、`routers.yml`）
- `web-console-secret-admin-api` → Secret Admin（`SecretService`、`routers.yml`／`local/routers.yml`。値を読むワークロードと`config-admin`もここを通る）
- `web-console-metering-admin-api` → Metering Admin（`MeteringService`、`routers.yml`）
- `web-console-manifest-admin-api` → Manifest Admin（`ManifestService`、`routers.yml`）
- `storage-s3` → SeaweedFS S3ゲートウェイ（`storage-s3-ingress-routers.yml`、[ADR-0101](../adr/0101-web-console-browses-buckets-as-an-s3-client-with-per-access-credentials.md)。Web Console/CLI/SDKがSTS資格情報でS3へ直接アクセスする。SigV4認証のためForwardAuthなし、バッファリングなし、Hostは無加工で転送）
- `application-webhook` → `application-webhook`（`webhook-ingress-routers.yml`、`/webhooks/git/`。ForwardAuthなし、Git署名/トークンで認証、[ADR-0084](../adr/0084-git-source-credentials-webhook-autobuild-and-registry-build-cache.md)）
- `registry-token` / `registry-zot` → Container Registryのトークンエンドポイントとzot（`registry-ingress-routers.yml`。ForwardAuthなし、トークン認証）
- `mcp-adapter-api` → MCP Adapter（`mcp-adapter-routers.yml`。ForwardAuth無し、MCP Adapter自身がOAuth2.1 Resource Server）
- `web-console-static`（catch-all）→ 静的アセット（`routers.yml`、prodのみ）

*internal entryPoint*（VPN/内部網限定。ForwardAuthはJWT検証のみで、CheckPermissionの代わりに各RPCがtrusted-service claim等で判定）:
- `iam-platform-admin-api` → IAM Admin platformadminリスナー（`platform-admin-routers.yml`）
- `project-platform-api` → Project Admin（`project-platform-routers.yml`）
- `audit-platform-api` → Audit Admin（`audit-platform-routers.yml`）
- `notification-platform-api` → Notification Admin（`notification-platform-routers.yml`、`WatchNotifications`ストリーミング含む）
- `service-operator-project-api` → Project Admin（`service-operator-routers.yml`）
- `service-operator-audit-api` → Audit Admin（`service-operator-routers.yml`）
- `service-operator-notification-api` → Notification Worker（`service-operator-routers.yml`）
- `storage-platform-api` → Storage Admin platformリスナー（`storage-platform-routers.yml`）
- `service-operator-{application,build,release,storage,registry,config,workloadobs,iam}-api` → 各サービスの`ServiceOperatorService`（`service-operator-routers.yml`）
- `service-operator-manifest-api` → Manifest Adminの`ServiceOperatorService`（`service-operator-routers.yml`）
- `secret-operator`のHostルール → Secret Adminの`ServiceOperatorService`（`service-operator-routers.yml`）
- `database-platform-api`系 → Database Admin Operator専用リスナー（`database-platform-routers.yml`）
- `metering-platform-api`系 → Metering Admin Operator専用リスナー（`metering-platform-routers.yml`）
- `manifest-platform-api`系 → Manifest Admin内部リスナー（`manifest-platform-routers.yml`）
- `service-operator-{database,metering}-api` → 各サービスの`ServiceOperatorService`（`service-operator-routers.yml`）
- `*-usage` → 各サービスの`UsageSourceService`（`usage-source-routers.yml`。Metering Adminが使用量を取りに行くための経路）
- `mcp-adapter-operator-api` → MCP Adapter Operatorリスナー（`mcp-adapter-operator-routers.yml`。ForwardAuth無し）

**注意**: Organization Adminの内部限定リスナー（`PlatformHTTPAddr`、`OrganizationPlatformAdminService`）はTraefikのどちらのentryPointからもルーティングされない。到達経路はProject Admin/IAM Admin/AI Admin/Metering Admin/Manifest Adminからの直接gRPC dialのみ（[2.3](#23-内部信頼サービス呼び出しメッシュ)参照）。

### 2.2 認証基盤（Hydra/Google）への経路

これまでこの図に一度も描かれていなかった実在の外部依存。ORY Hydra（OAuth2/OIDCプロバイダ）は複数のサービスが直接ネットワーク越しに参照しており、単なる「OIDC/JWT検証」という抽象論では済まない具体的な通信経路を持つ。

```mermaid
flowchart LR
    subgraph idp["外部ID基盤"]
        hydra["Hydra<br/>(ORY, OAuth2/OIDCプロバイダ)"]
        google["Google<br/>(OIDC IdP, ログイン連携)"]
    end

    iamadmin["IAM Admin"]
    iamauthz["IAM Authz"]
    projectadmin["Project Admin"]
    orgadmin["Organization Admin"]
    auditwriter["Audit Writer"]
    notifworker["Notification Worker"]
    mcp["MCP Adapter"]
    appsvc["Application / Build / Release /<br/>Config / Workload Observability /<br/>Storage Admin"]
    registryadmin["Registry Admin"]
    buildctl["Build Controller"]
    aiadmin["AI Admin"]
    manifestadmin["Manifest Admin"]

    iamadmin -- "Admin API: OAuth2クライアント登録<br/>(Web/Operator Console, MCP, CLI, ADR-0019)" --> hydra
    iamadmin -- "Client Credentials Grant<br/>(自身のtrusted SAとして)" --> hydra
    iamadmin -- "ID token検証 (ログイン連携)" --> google
    iamauthz -- "JWKS取得 (ForwardAuthのJWT検証用)" --> hydra
    orgadmin -- "JWKS取得<br/>(PlatformAdminリスナー認証)" --> hydra
    auditwriter -- "JWKS取得<br/>(ingest送信者のトークン検証)" --> hydra
    notifworker -- "JWKS取得 + Client Credentials Grant<br/>(ingest検証 / 自身の送信)" --> hydra
    mcp -- "OAuth2.1 Resource Server<br/>(JWKS取得)" --> hydra
    projectadmin -- "Client Credentials Grant<br/>(監査/通知ingest送信用トークン取得)" --> hydra
    manifestadmin -- "JWKS取得 (内部リスナーのJWT再検証) +<br/>Client Credentials Grant (Organization/Project Platform呼び出し、監査ingest)" --> hydra
    iamadmin -- "RFC 7523 JWT Bearer grant<br/>(ExchangeWorkloadIdentityToken, ADR-0067)" --> hydra
    appsvc -- "Client Credentials Grant<br/>(trusted SAとして内部サービス呼び出し)" --> hydra
    registryadmin -- "JWKS取得 + Client Credentials Grant<br/>(レジストリトークン検証 / Storage Platform呼び出し)" --> hydra
    buildctl -- "Client Credentials Grant<br/>(レジストリpush資格情報, ADR-0069)" --> hydra
    aiadmin -- "Client Credentials Grant<br/>(Organization/Project Platform呼び出し、監査ingest送信用トークン取得)" --> hydra

    classDef done fill:#1f8a5a,stroke:#166944,color:#ffffff
    classDef external fill:#7a4fbf,stroke:#5a3690,color:#ffffff

    class iamadmin,iamauthz,projectadmin,orgadmin,auditwriter,notifworker,mcp,appsvc,registryadmin,buildctl,aiadmin,manifestadmin done
    class hydra,google external
```

IAM Adminは単なるJWKS参照だけでなくHydra Admin APIのクライアントでもあり、Web/Operator Console・MCP Adapter・CLIのOAuth2クライアント登録を起動のたびに行う（`cmd/iam-admin/config.go`、`services/iam/admin/hydralogin/`）。organization-admin・audit-writer・notification-workerは自分宛のBearerトークンをJWKS経由で自前検証する（Traefikを経由しないためForwardAuthが効かない、`services/organization/platform_auth.go:33-47`のコメント参照）。

### 2.3 内部信頼サービス呼び出しメッシュ

このメッシュの呼び出しはアドレス・経路が混在する（宛先は各`cmd/*/config.go`の環境変数、`.env.example`・`deploy/helm/*/values.yaml`で確認）。**Traefikを経由しない直接gRPC**: `pkg/authz`（UDS→フォールバックでIAM Authzの直接gRPC）、`OrganizationPlatformAdminService`（Traefikにルーターが無い）、監査ログ・通知のingest（`pkg/auditlog`・`pkg/platformevents`が`*_AUDIT_WRITER_ADDR`・`*_NOTIFICATION_WORKER_ADDR`へ）。**Traefikのinternal entryPoint（:8001相当）経由**: `IamPlatformAdminService`・`ProjectPlatformAdminService`・`StoragePlatformAdminService`・`ApplicationPlatformService`。**Traefikのpublic entryPoint（:8000相当）経由**: `ProjectService`・`IamAdminService`（テナント公開APIを信頼済みSAのトークンで呼ぶ）。`ServiceOperatorService`はIAMのサービスカタログに登録された`operator_endpoint`（Traefikのinternal entryPointのHostルーター、`service-operator-routers.yml`）を動的にdialし、呼び出し元はHydra発行のBearerトークンを付ける（ForwardAuthがtrusted-service系ヘッダーを付与するため、サービスの生リスナーは直接叩かない）。図中の「固定addr」は環境変数で固定される宛先を指し、直接gRPCとは限らない。

```mermaid
flowchart TB
    subgraph authzmesh["pkg/authz: CheckPermission (UDS優先、フォールバック直接gRPC、ADR-0012)"]
        nodeagent["IAM Node Agent"]
    end

    iamadmin["IAM Admin"]
    iamauthz["IAM Authz"]
    projectadmin["Project Admin"]
    auditadmin["Audit Admin"]
    notifadmin["Notification Admin"]
    notifworker["Notification Worker"]
    appadmin["Application Admin"]
    buildadmin["Build Admin"]
    releaseadmin["Release Admin"]
    storageadmin["Storage Admin"]
    registryadmin["Registry Admin"]
    configadmin["Config Admin"]
    workloadobsadmin["Workload Observability Admin"]
    buildctl["Build Controller"]
    aiadmin["AI Admin"]
    dbadmin["Database Admin"]
    meteringadmin["Metering Admin"]
    mcp["MCP Adapter"]
    manifestadmin["Manifest Admin"]
    orgadmin["Organization Admin<br/>(pkg/authzクライアント無し、ADR-0058)"]
    platformadmin["IAM Platform Admin<br/>(IamPlatformAdminService)"]

    iamadmin -- UDS --> nodeagent
    projectadmin -- UDS --> nodeagent
    auditadmin -- UDS --> nodeagent
    notifadmin -- UDS --> nodeagent
    notifworker -- UDS --> nodeagent
    appadmin -- UDS --> nodeagent
    buildadmin -- UDS --> nodeagent
    releaseadmin -- UDS --> nodeagent
    storageadmin -- UDS --> nodeagent
    registryadmin -- UDS --> nodeagent
    configadmin -- UDS --> nodeagent
    workloadobsadmin -- UDS --> nodeagent
    aiadmin -- UDS --> nodeagent
    dbadmin -- UDS --> nodeagent
    meteringadmin -- UDS --> nodeagent
    manifestadmin -- UDS --> nodeagent
    nodeagent -- gRPC --> iamauthz
    iamadmin -. "フォールバック: 直接gRPC" .-> iamauthz
    projectadmin -. "フォールバック: 直接gRPC" .-> iamauthz
    auditadmin -. "フォールバック: 直接gRPC" .-> iamauthz
    notifadmin -. "フォールバック: 直接gRPC" .-> iamauthz
    notifworker -. "フォールバック: 直接gRPC" .-> iamauthz
    appadmin -. "フォールバック: 直接gRPC" .-> iamauthz
    buildadmin -. "フォールバック: 直接gRPC" .-> iamauthz
    releaseadmin -. "フォールバック: 直接gRPC" .-> iamauthz
    storageadmin -. "フォールバック: 直接gRPC" .-> iamauthz
    registryadmin -. "フォールバック: 直接gRPC" .-> iamauthz
    configadmin -. "フォールバック: 直接gRPC" .-> iamauthz
    workloadobsadmin -. "フォールバック: 直接gRPC" .-> iamauthz
    aiadmin -. "フォールバック: 直接gRPC" .-> iamauthz
    dbadmin -. "フォールバック: 直接gRPC" .-> iamauthz
    meteringadmin -. "フォールバック: 直接gRPC" .-> iamauthz
    manifestadmin -. "フォールバック: 直接gRPC" .-> iamauthz

    projectadmin -- "IamPlatformAdminService<br/>(固定addr, ADR-0025/0031)" --> platformadmin
    projectadmin -- "OrganizationPlatformAdminService<br/>(固定addr)" --> orgadmin
    iamadmin -- "OrganizationPlatformAdminService<br/>(固定addr, bootstrap membership)" --> orgadmin
    notifworker -- "IamPlatformAdminService<br/>(固定addr, opt-in fan-out)" --> platformadmin
    notifworker -- "IamAdminService<br/>(固定addr, 公開route/自身のSAスコープ)" --> iamadmin
    appadmin -- "IamPlatformAdminService<br/>(固定addr, ロール自己付与)" --> platformadmin
    buildadmin -- "IamPlatformAdminService<br/>(固定addr)" --> platformadmin
    releaseadmin -- "IamPlatformAdminService<br/>(固定addr, ロール自己付与)" --> platformadmin
    configadmin -- "IamPlatformAdminService<br/>(固定addr, ロール自己付与)" --> platformadmin
    workloadobsadmin -- "IamPlatformAdminService<br/>(固定addr, ロール自己付与)" --> platformadmin
    buildadmin -- "ProjectService.GetEnvironment<br/>(固定addr)" --> projectadmin
    releaseadmin -- "ProjectService.GetEnvironment<br/>(固定addr)" --> projectadmin
    configadmin -- "ProjectService.GetEnvironment<br/>(固定addr)" --> projectadmin
    workloadobsadmin -- "ProjectService.GetEnvironment<br/>(固定addr)" --> projectadmin
    buildadmin -- "StoragePlatformAdminService<br/>(固定addr, ビルドログ用システムバケット)" --> storageadmin
    buildctl -- "StoragePlatformAdminService<br/>(固定addr, システムバケット)" --> storageadmin
    buildctl -- "RegistryService<br/>(固定addr, push資格情報)" --> registryadmin
    registryadmin -- "ProjectPlatformAdminService<br/>(固定addr)" --> projectadmin
    iamadmin -- "ApplicationPlatformService<br/>(固定addr, Workload Identity Binding所有確認)" --> appadmin
    appadmin -- "ProjectService.GetEnvironment /<br/>ProjectPlatformAdminService.FindMissingResources<br/>(固定addr)" --> projectadmin
    registryadmin -- "StoragePlatformAdminService<br/>(固定addr, システムバケット)" --> storageadmin
    aiadmin -- "OrganizationPlatformAdminService.CheckMembership<br/>(固定addr, 組織キーのowner確認)" --> orgadmin
    aiadmin -- "ProjectPlatformAdminService<br/>(固定addr, organization_id解決)" --> projectadmin
    dbadmin -- "IamPlatformAdminService<br/>(固定addr, ロール自己付与)" --> platformadmin
    dbadmin -- "ProjectService.GetEnvironment /<br/>ProjectPlatformAdminService<br/>(固定addr)" --> projectadmin
    dbadmin -- "StoragePlatformAdminService<br/>(固定addr, sys-database-backupsの期限切れ掃除)" --> storageadmin
    meteringadmin -- "ProjectPlatformAdminService<br/>(固定addr, Project→Organization解決)" --> projectadmin
    meteringadmin -. "UsageSourceService (動的dial)" .-> workloadobsadmin
    meteringadmin -. "UsageSourceService (動的dial)" .-> buildadmin
    meteringadmin -. "UsageSourceService (動的dial)" .-> registryadmin
    meteringadmin -. "UsageSourceService (動的dial)" .-> storageadmin
    meteringadmin -. "UsageSourceService (動的dial)" .-> dbadmin
    manifestadmin -- "OrganizationPlatformAdminService.CheckMembership<br/>(固定addr, テンプレートの公開・取り消し)" --> orgadmin
    manifestadmin -- "ProjectPlatformAdminService<br/>(固定addr, organization_id・Project状態)" --> projectadmin
    aiadmin -- "MCP (利用者本人のトークンを転送、読み取りツールの許可リストのみ)" --> mcp

    iamadmin -. "ServiceOperatorService (カタログ登録, 動的dial)" .-> projectadmin
    iamadmin -. "ServiceOperatorService (動的dial)" .-> auditadmin
    iamadmin -. "ServiceOperatorService (動的dial)" .-> notifworker
    iamadmin -. "ServiceOperatorService (動的dial)" .-> appadmin
    iamadmin -. "ServiceOperatorService (動的dial)" .-> storageadmin
    iamadmin -. "ServiceOperatorService (動的dial)" .-> buildadmin
    iamadmin -. "ServiceOperatorService (動的dial)" .-> releaseadmin
    iamadmin -. "ServiceOperatorService (動的dial)" .-> registryadmin
    iamadmin -. "ServiceOperatorService (動的dial)" .-> configadmin
    iamadmin -. "ServiceOperatorService (動的dial)" .-> workloadobsadmin
    iamadmin -. "ServiceOperatorService (動的dial)" .-> aiadmin
    iamadmin -. "ServiceOperatorService (動的dial)" .-> dbadmin
    iamadmin -. "ServiceOperatorService (動的dial)" .-> meteringadmin
    iamadmin -. "ServiceOperatorService (動的dial)" .-> manifestadmin
    projectadmin -. "ServiceOperatorService (EnableService fan-out, 動的dial)" .-> auditadmin
    projectadmin -. "ServiceOperatorService (動的dial)" .-> notifworker
    projectadmin -. "ServiceOperatorService (OnProjectServiceEnabled等, 動的dial)" .-> appadmin
    projectadmin -. "ServiceOperatorService (動的dial)" .-> buildadmin
    projectadmin -. "ServiceOperatorService (動的dial)" .-> releaseadmin
    projectadmin -. "ServiceOperatorService (動的dial)" .-> storageadmin
    projectadmin -. "ServiceOperatorService (動的dial)" .-> registryadmin
    projectadmin -. "ServiceOperatorService (動的dial)" .-> configadmin
    projectadmin -. "ServiceOperatorService (動的dial)" .-> workloadobsadmin
    projectadmin -. "ServiceOperatorService (動的dial)" .-> aiadmin
    projectadmin -. "ServiceOperatorService (動的dial)" .-> dbadmin
    projectadmin -. "ServiceOperatorService (動的dial)" .-> meteringadmin
    projectadmin -. "ServiceOperatorService (OnProjectDeleted, 動的dial)" .-> manifestadmin

    classDef done fill:#1f8a5a,stroke:#166944,color:#ffffff
    class nodeagent,iamadmin,iamauthz,projectadmin,auditadmin,notifadmin,notifworker,orgadmin,platformadmin,appadmin,buildadmin,releaseadmin,storageadmin,registryadmin,configadmin,workloadobsadmin,buildctl,aiadmin,dbadmin,meteringadmin,manifestadmin,mcp done
```

凡例: 破線＝フォールバック経路または動的に解決されるアドレス（いずれも実装済み。「未実装」を意味しない）。Organization Adminだけがこのメッシュに参加しない — 認可判断を`organization_members`テーブルの自己参照のみで完結させる設計（[ADR-0058](../adr/0058-organization-service-membership-and-mandatory-project-scope.md)）のため。

### 2.4 イベントingestパイプライン（監査ログ・通知）

```mermaid
flowchart LR
    iamadmin["IAM Admin"]
    projectadmin["Project Admin"]
    orgadmin["Organization Admin"]
    notifadmin["Notification Admin"]
    storageadmin["Storage Admin"]
    buildctl["Build Controller"]
    newsvc["Application / Build / Release /<br/>Config / Storage / Registry Admin,<br/>Application Webhook"]
    orch["Orchestrator"]
    auditwriter["Audit Writer<br/>(AuditIngestService)"]
    notifworker["Notification Worker<br/>(ingest)"]
    aiadmin["AI Admin"]
    manifestadmin["Manifest Admin"]
    ch[("ClickHouse<br/>(監査ログホット層)")]
    pgnotif[("Postgres<br/>(notification_recipients)")]
    tenantweb["Tenant Console"]
    operatorweb["Operator Console"]

    iamadmin -- "pkg/auditlog (ADR-0048, ブローカーなし)" --> auditwriter
    projectadmin -- "pkg/auditlog" --> auditwriter
    orgadmin -- "pkg/auditlog" --> auditwriter
    newsvc -- "pkg/auditlog" --> auditwriter
    aiadmin -- "pkg/auditlog<br/>(資格情報の変更・検証失敗、AI実行)" --> auditwriter
    manifestadmin -- "pkg/auditlog<br/>(テンプレートの変更・公開、拒否)" --> auditwriter
    auditwriter --> ch

    iamadmin -- "pkg/platformevents (ADR-0053, ブローカーなし)" --> notifworker
    projectadmin -- "pkg/platformevents" --> notifworker
    orgadmin -- "pkg/platformevents" --> notifworker
    storageadmin -- "pkg/platformevents<br/>(バケット通知イベント)" --> notifworker
    orch -- "pkg/platformevents<br/>(デプロイ完了・失敗)" --> notifworker
    buildctl -- "pkg/platformevents<br/>(ビルド成功・失敗)" --> notifworker
    notifadmin -- "pkg/platformevents<br/>(SendNotification Operator RPCの転送)" --> notifworker
    notifworker --> pgnotif
    pgnotif -- "LISTEN/NOTIFY (gRPCではなくDB経由の非同期連携)" --> notifadmin
    notifadmin -- "WatchNotifications (server-streaming)" --> tenantweb
    notifadmin -- "WatchNotifications (server-streaming)" --> operatorweb

    classDef done fill:#1f8a5a,stroke:#166944,color:#ffffff
    classDef store fill:#b3541e,stroke:#8a3f14,color:#ffffff
    class iamadmin,projectadmin,orgadmin,notifadmin,newsvc,aiadmin,manifestadmin,storageadmin,buildctl,orch,auditwriter,notifworker,tenantweb,operatorweb done
    class ch,pgnotif store
```

Notification WorkerとNotification Adminの連携はgRPCではなくPostgresの`LISTEN`/`NOTIFY`を介する点に注意（`services/notification/broker.go`）。Notification AdminとWorkerは同一のPostgresスキーマ（`db/notificationrepo`）を共有する意図的なサービスペアで、他サービスの「サービスごとにDBを分ける」原則の例外（正本は`notification_events`で、NOTIFYは取りこぼしても再クエリで回復する起こし信号にすぎない、ADR-0054）。Webhook/Slack/Email配信（Phase 2）はコード上未実装（`Webhook|Slack|SMTP|SendEmail`の grep 結果ゼロ件）。

**データプレーン直結の経路（Traefikのgateway層を通らない）**: Web Console・CLI・SDKはバケットのオブジェクト操作で、`GetStorageCredentials`が発行したSTS資格情報を使い、Traefikの`storage-s3`ルーター経由でSeaweedFSのS3ゲートウェイへ直接アクセスする（認証はSigV4、[ADR-0101](../adr/0101-web-console-browses-buckets-as-an-s3-client-with-per-access-credentials.md)）。Storage Adminはオブジェクトのバイト列を中継しない。

### 2.5 データストア接続

```mermaid
flowchart LR
    iamadmin["IAM Admin"]
    iamauthz["IAM Authz"]
    projectadmin["Project Admin"]
    orgadmin["Organization Admin"]
    notifadmin["Notification Admin"]
    notifworker["Notification Worker"]
    auditadmin["Audit Admin"]
    auditwriter["Audit Writer"]
    aiadmin["AI Admin"]
    manifestadmin["Manifest Admin"]
    crdsvc["Application / Build / Release / Config /<br/>Workload Observability / Storage Admin・Controller,<br/>Application Webhook, Orchestrator"]

    pg[("Postgres")]
    ch[("ClickHouse")]
    valkey[("Valkey/Redis")]
    nats[("NATS JetStream<br/>(ADR-0090)")]
    k8sapi[("Kubernetes API<br/>(CRD = 状態の正, ADR-0003)")]

    iamadmin -- "db/repo (IAMスキーマ)" --> pg
    iamauthz -- "db/repo (IAMスキーマ)" --> pg
    projectadmin -- "db/project, db/projectrepo<br/>(専用インスタンス)" --> pg
    orgadmin -- "db/organization, db/organizationrepo<br/>(専用インスタンス)" --> pg
    notifadmin -- "db/notification, db/notificationrepo" --> pg
    notifworker -- "db/notificationrepo" --> pg
    aiadmin -- "db/ai, db/airepo<br/>(資格情報は暗号化して保存)" --> pg
    manifestadmin -- "db/manifest, db/manifestrepo<br/>(テンプレートのみ)" --> pg
    auditadmin -- "db/audit<br/>(保持ポリシー等メタデータのみ)" --> pg
    auditadmin -- "db/auditch, db/auditchrepo, db/auditrepo" --> ch
    auditwriter -- "db/auditch, db/auditchrepo, db/auditrepo<br/>(ホットパス書き込みのみ)" --> ch
    iamadmin -- "db/cache (デバイス認可フロー状態)" --> valkey
    iamauthz -- "db/cache" --> valkey
    projectadmin -- "pkg/eventbus<br/>(Project状態・サービス有効化イベント発行)" --> nats
    iamadmin -- "pkg/eventbus<br/>(Project状態・有効化サービスの認可反映, ADR-0100)" --> nats
    crdsvc -- "controller-runtime / client-go" --> k8sapi

    classDef done fill:#1f8a5a,stroke:#166944,color:#ffffff
    classDef store fill:#b3541e,stroke:#8a3f14,color:#ffffff
    class iamadmin,iamauthz,projectadmin,orgadmin,notifadmin,notifworker,auditadmin,auditwriter,aiadmin,manifestadmin,crdsvc done
    class pg,ch,valkey,nats,k8sapi store
```

Application/Build/Release/Storage/Registry関連はPostgresを持たず、CRD（K8s API）と、Storage Service（SeaweedFS）上のシステムバケットを状態の置き場とする（Registry Adminもblobはzot経由でS3、メタデータ用DBなし）。MCP AdapterとIAM Node Agentはどちらもステートレスで、DBへの直接接続を持たない（MCP Adapterは純粋なHTTPリバースプロキシ、Node AgentはUDS↔gRPCの薄いプロキシ）。

### 2.6 クラスタ構成（シングル／マルチ）

どのK8sクラスタに何を置き、クラスタ間でどの向きに通信するか（Platformクラスタとワークロードクラスタ、本番とdevの差）は [cluster-topology-design.md](./cluster-topology-design.md) にまとめている。

### 2.7 RPC単位のシーケンス図

2.1〜2.5のフローチャートは「誰が誰を呼ぶか」を示す。個々のRPCで呼び出しがどの順に起き、失敗時にどう補償されるかは [service-interactions/](./service-interactions/README.md) にシーケンス図でまとめている（認証・認可・監査/通知の共通フローと、サービス別の主要RPC）。

## 3. サービス分解

| サービス | 責務 |
|---|---|
| **API Gateway** | 外部からの唯一のエントリポイント。認証・TLS終端・内部gRPCへのルーティング |
| **IAM Service** | ユーザー/Organization/ServiceAccount、RBAC、トークン発行・検証。認可チェックが高頻度ホットパスであるため、内部的には管理系（IAM Admin）と認可チェック専用（IAM Authz）の2プロセスに分離する（詳細は [iam-service-design.md](../design/iam-service-design.md) 2章）。Platform Operator権限はこのRBACとは別の独立した仕組みで管理する（同10章、[ADR-0017](../adr/0017-operator-authority-separated-from-tenant-rbac.md)） |
| **Project Service** | Project → Environment のテナント管理（低頻度CRUD）。作業単位 **Task** も持つ（期限かCloseTaskで、所有するEnvironmentと各サービスの資源を片付ける。[ADR-0157](../adr/0157-tasks-are-project-service-resources-and-clean-up-what-they-own.md)） |
| **Organization Service** | 複数Projectをまとめる組織単位・請求統合の管理。Phase1では未実装（[ADR-0004](../adr/0004-flat-user-project-no-organization.md)）、Project Serviceとは独立したサービスとして実装する（[ADR-0021](../adr/0021-organization-as-separate-service.md)）。認可モデル（自己完結型メンバーシップ）とProject必須所属化は[ADR-0058](../adr/0058-organization-service-membership-and-mandatory-project-scope.md)で決定。`organization-admin`として実装済み（`DeleteOrganization`・Project再配置などPhase 7を除く、詳細は[organization-service-design.md](../design/organization-service-design.md)） |
| **Application Service** | Application（アプリの望ましい状態：名前・env・スケーリングポリシー等）の管理。**Volume**（Environmentの永続ボリューム。ApplicationとJobに、RWXならWorkspaceにもマウントする。Taskが所有できる。[ADR-0176](../adr/0176-volumes-are-environment-resources-owned-by-tasks-and-mounted-into-applications-and-workspaces.md)）も扱う。詳細設計は[application-execution-design.md](../design/application-execution-design.md) |
| **Build Service** | ソース(Git/tarball/既存イメージ)を受け取りビルド（Cloud Native Buildpacks / rootless BuildKit、[ADR-0091](../adr/0091-buildkit-rootless-replaces-kaniko-and-env-namespaces-enforce-baseline.md)。gVisor必須の実行Pod、[ADR-0070](../adr/0070-build-execution-pod-sandbox-mandatory-gvisor.md)）してコンテナイメージを生成、レジストリへ格納。詳細設計は[application-execution-design.md](../design/application-execution-design.md) |
| **Release Service** | Build + Config から Release を作成し、ロールアウト戦略（RollingUpdate / Canary。Canaryの進行と分析はFlaggerに委譲、[ADR-0071](../adr/0071-flagger-for-release-rollout-with-traefik-ingressroute.md)）を決定。詳細設計は[application-execution-design.md](../design/application-execution-design.md)（ロールアウト方式は[ADR-0060](../adr/0060-plain-k8s-rollout-strategy-over-argo-rollouts.md)） |
| **Orchestrator (K8s Controller)** | コントロールプレーンの望ましい状態を K8s CRD として実クラスタに反映し、reconcile する。controller-runtime で実装。詳細設計は[application-execution-design.md](../design/application-execution-design.md)（Namespace払い出しは[ADR-0059](../adr/0059-environment-crd-for-namespace-bootstrap.md)） |
| **Storage Service** | テナント向け管理型オブジェクトストレージ（自前ホストのSeaweedFS）。バケットCUDと、Workload Identity federation経由の一時資格情報ブローカー。Application実行基盤から独立して単体で利用できる。詳細設計は[storage-service-design.md](../design/storage-service-design.md)（実装計画は[storage-service-implementation-todo.md](../todo/storage-service-implementation-todo.md)、[ADR-0061](../adr/0061-storage-service-self-hosted-seaweedfs.md)、[ADR-0063](../adr/0063-workload-identity-federation-consolidated-in-iam.md)） |
| **Container Registry** | 自前ホストのzot。blobストレージはStorage Serviceを流用（[ADR-0062](../adr/0062-self-hosted-container-registry-zot-on-storage-service.md)）。Application実行基盤から独立したProjectスコープの汎用レジストリで、IAM連携のトークン認証によりユーザーが`docker push`/`pull`で直接使える（[ADR-0073](../adr/0073-container-registry-as-independent-project-scoped-service-with-token-auth.md)）。詳細設計は[container-registry-design.md](../design/container-registry-design.md)（実装計画は[container-registry-implementation-todo.md](../todo/container-registry-implementation-todo.md)） |
| **Routing Service** | カスタムドメイン、TLS証明書（cert-manager連携）、Ingress/Routeルール管理。設計は[routing-service-design.md](../design/routing-service-design.md)（`routing-admin`＋`routing-controller`、ADR-0103〜0105。実装済み・本番Helmは未着手、実在のLet's Encryptでの確認も未実施） |
| **Function Service** | テナント向けFaaS。`function-admin`（Platformに1組、CRUD・認可・クォータ）が`Function`/`FunctionVersion` CRDをワークロードクラスタに書き、`orchestrator`の`FunctionReconciler`がKnative `Configuration`（`Service`は使わない）とTraefik `IngressRoute`を自前生成する。呼び出し認証は`workload-auth`（ForwardAuth）、PubSubトリガーは`function-trigger-dispatcher`。設計は[function-design.md](../design/function-design.md)（実装計画は[function-implementation-todo.md](../todo/function-implementation-todo.md)、[ADR-0108](../adr/0108-faas-runtime-knative-configuration-with-self-generated-ingressroute.md)〜[ADR-0111](../adr/0111-function-invocation-auth-iam-default-via-forwardauth.md)） |
| **Database Service** | テナント向けマネージドPostgreSQL。`database-admin`（Platformに1組、CRUD・認可・クォータ）が`Database` CRDをワークロードクラスタに書き、`orchestrator`の`DatabaseReconciler`がCloudNativePGの`Cluster`へ展開する。1 Database = 専用インスタンス、停止（hibernation）・日次バックアップ＋PITR・Secret参照での資格情報注入。**実装済み**（Phase 0〜6。Kindスタックでの通し確認済み。残りは外部接続（[ADR-0119](../adr/0119-database-external-access-opt-in-sni-passthrough-with-ip-allowlist.md)、proposed）の実装、実クラスタへの`helm install`、本番相当ノードでの容量実測）。設計は[database-service-design.md](../design/database-service-design.md)（[ADR-0116](../adr/0116-database-service-cloudnativepg-dedicated-postgres-per-database-crd.md)〜[0118](../adr/0118-database-backup-pitr-via-barman-cloud-plugin-to-storage-system-bucket.md)、accepted）、進捗は[database-service-implementation-todo.md](../todo/database-service-implementation-todo.md) |
| **Config/Secrets Service** | 環境変数の管理。EnvironmentスコープのConfigRevision CRD＋K8s Secret（[ADR-0078](../adr/0078-pod-template-in-release-spec-and-environment-scoped-config-crd.md)）。シークレットの値はSecret Serviceの版を`secretRefs`で参照し、作成時に呼び出し元のトークンで読んで展開する |
| **Secret Service** | Projectスコープのシークレット管理。`secret-admin`が版つきの値を専用の鍵（`secretbox`）で暗号化して自前のPostgresに保存し、値は監査・レート制限つきの`AccessSecretVersion`だけが返す。ワークロードはWorkload IdentityでSDKから読む。ライフサイクルは`OPT_IN`、依存は`iam`（HARD）。設計は[secret-service-design.md](../design/secret-service-design.md)（ADR-0153）、進捗は[secret-service-implementation-todo.md](../todo/secret-service-implementation-todo.md)。Kindスタックでの通し確認は未了 |
| **Workload Observability Service** | テナントのワークロード（Application、将来Function）のランタイムログ（VictoriaLogs）・メトリクス（固定クエリ）の参照。詳細設計は[workload-observability-design.md](../design/workload-observability-design.md)、[ADR-0079](../adr/0079-workload-observability-service-victorialogs-and-fixed-metrics.md) |
| **PubSub Service** | テナント向けPubSub（Topic/Subscription）。管理系はgRPC、データ系はNATS JetStreamへ短命user JWTで直接接続（[ADR-0046](../adr/0046-tenant-pubsub-hybrid-exposure.md)）。`pubsub-admin`が正本（Postgres）からTenantクラスタのNATSへ収束させる。設計は[pubsub-service-design.md](../design/pubsub-service-design.md)（[ADR-0106](../adr/0106-pubsub-service-postgres-claims-nats-account-per-project-and-scoped-user-jwt.md)）。実装済み（Phase 0〜6、`services/pubsub`・`cmd/pubsub-admin`、実在のTenantクラスタでの通し確認は除く） |
| **AI Service** | テナント向けのサーバー側AI（デプロイ失敗の原因分析`AnalyzeFailure`、読み取り専用チャット`Chat`）。`ai-admin`が、組織／プロジェクト／運営者が持ち込んだLLMのキー（BYOK、`secretbox`でAAD付き暗号化）を保存し、自前のツール使用ループ（`pkg/llm`、`anthropic`／`openai_compatible`）で、`mcp-adapter`と同じ定義の読み取りツールを自分のプロセス内で動かし、利用者本人のトークンで呼ぶ。書き込み系の操作は任せない。使用量の日次上限・マスク・監査を持つ。ライフサイクルは`OPT_IN`、依存は`iam`（HARD）。設計は[ai-service-design.md](../design/ai-service-design.md)（[ADR-0128](../adr/0128-ai-credentials-byok-in-dedicated-ai-service.md)、accepted）、進捗は[ai-service-implementation-todo.md](../todo/ai-service-implementation-todo.md) |
| **KV Service** | テナント向けのマネージドKV（Valkey）。`KVStore` CRDごとに専用のValkeyを1つ立てる（Deployment、永続化・HAなし、`persistence`はNONEのみ）。`kv-admin`がgRPC・認可・クォータ・監査を持ち、`KVStoreReconciler`（Orchestrator）がワークロードクラスタのPodへ収束させる。接続用のSecret（パスワード・ACL・TLS）は`kv-admin`が作り（`pkg/kvsecret`）、ApplicationやFunctionへ`kvRefs`で注入する。ライフサイクルは`OPT_IN`、依存は`application`。設計は[kv-service-design.md](../design/kv-service-design.md)（[ADR-0154](../adr/0154-kv-service-dedicated-valkey-per-kvstore-crd-no-persistence-in-v1.md)、accepted）、進捗は[kv-service-implementation-todo.md](../todo/kv-service-implementation-todo.md) |
| **Workspace Service** | エージェントがコマンドを実行し、ファイルを出し入れする隔離環境。`Workspace` CRDごとにgVisorのPodを1つ立て、`workspace-admin`がKubernetesのexecで操作する（DBなし）。通信は既定で全て拒否し、作成時に選べば公開インターネットとDNSだけ、または同じEnvironmentの指定したApplicationのポートだけを許可する（それぞれ別権限。[ADR-0174](../adr/0174-workspace-reaches-only-named-application-ports-in-its-environment.md)）。ファイルは残さず、期限で削除する。共有が要るときだけ、RWXのVolumeを見せられる（別権限。[ADR-0176](../adr/0176-volumes-are-environment-resources-owned-by-tasks-and-mounted-into-applications-and-workspaces.md)）。ライフサイクルは`OPT_IN`。設計は[workspace-design.md](../design/workspace-design.md)（[ADR-0161](../adr/0161-workspaces-are-gvisor-pods-run-over-kube-exec-with-no-network.md)、accepted） |
| **Metering Service** | 利用量の収集・長期保存・参照（テナントのProject単位の使用量表示、Operator向けの集計）。`metering-admin`が各サービスの`UsageSourceService`から1時間単位で導き、専用Postgresに確定保存する。**課金・プランは含めない**（別ADR）。クォータの強制は含めず、`project_quotas`と各サービスが行う（ADR-0097）。**実装済み**（Phase 0〜7、CLI/SDK/MCP/Console・Helm chart・RUNBOOKを含む。残りは実クラスタへのデプロイ）。設計は[metering-service-design.md](../design/metering-service-design.md)（[ADR-0123](../adr/0123-metering-service-hourly-usage-records-in-postgres-from-existing-metrics.md)、accepted。元データの経路は[ADR-0087](../adr/0087-supply-chain-scan-sbom-and-usage-signals-without-metering-service.md)）、進捗は[metering-service-implementation-todo.md](../todo/metering-service-implementation-todo.md) |
| **Billing Service** | 課金・プラン・請求（将来・未着手。Meteringの`usage_hourly`/`usage_daily`を読む。未設計） |
| **Audit Service** | 監査ログの集約・照会・保持ポリシー管理。ingestの高頻度ホットパスを他サービスと分離するため、内部的には`audit-writer`（`AuditIngestService`、送信元の`pkg/auditlog`からブローカーを介さず直接gRPCで受ける、[ADR-0048](../adr/0048-audit-log-ingest-without-broker.md)）と`audit-admin`（`AuditService`/`AuditPlatformAdminService`/保持ポリシー管理/`ServiceOperatorService`）の2プロセスに分離する（詳細は [audit-log-design.md](../design/audit-log-design.md)、永続化方式は[ADR-0044](../adr/0044-audit-log-storage-strategy.md)） |
| **Notification Service** | 内部イベントの集約とテナント/Operatorへの配信（Phase1: アプリ内通知センター＋SDK/CLI、Phase2: Webhook/Slack/Email）。設計は[notification-service-design.md](../design/notification-service-design.md)、ingestはブローカーを使わずgRPC直送（[ADR-0053](../adr/0053-notification-ingest-without-broker.md)） |
| **Manifest Service** | Web ConsoleとMCPから宣言的マニフェストを適用し、テンプレート（共通・組織内・Project内）を管理する。`manifest-admin`が呼び出し元のトークンを公開Gatewayへ転送して読み書きするため、認可と監査は各サービスが本人に対して行う。保存するのはテンプレートだけ（専用Postgres）。ライフサイクルは`ALWAYS_ON`、依存は`iam`（HARD）。設計は[manifest-service-design.md](../design/manifest-service-design.md)（[ADR-0179](../adr/0179-web-console-provisioning-through-a-manifest-service-with-registered-templates.md)、[ADR-0180](../adr/0180-manifests-declare-iam-resources-bound-only-within-the-same-manifest.md)）、進捗は[web-provisioning-implementation-todo.md](../todo/web-provisioning-implementation-todo.md) |
| **MCP Adapter** | LLMクライアント（Claude等）向けにMCP（Model Context Protocol）でControl Plane APIを公開する薄い変換層。既存API Gatewayとは別エンドポイントとして提供し、Gateway経由でControl Plane Servicesへ通常のgRPCクライアントとしてアクセスする。破壊的操作はdry-run→ユーザー確認→実行の2段階を基本とする。proto定義に付与したannotationからツールをランタイムreflectionで自動生成する（[ADR-0035](../adr/0035-mcp-tools-generated-from-proto-via-runtime-reflection.md)、詳細は [mcp-adapter-design.md](../design/mcp-adapter-design.md)） |

## 4. 通信パターン

- **外部 → Gateway**: gRPC / gRPC-Web / Connect Protocol（ブラウザ向け、[ADR-0014](../adr/0014-connect-rpc-for-browser-api-access.md)）。grpc-gateway によるREST公開は採用しておらず未実装（`go.mod`でもindirect依存のみ）
- **Gateway → 内部サービス**: gRPC。アプリケーション層は平文だが、ノード間はCiliumの透過暗号化（WireGuard）で暗号化する。到達制限はNetworkPolicy、認証はTraefikのForwardAuthによる。mTLSはworkload entryPointの一部（ワークロードクラスタ→Platform）にだけある。サービスメッシュと内部CAのmTLSは採用しない。地位に関わるリスナーはJWTを下流で再検証する（[ADR-0141](../adr/0141-in-cluster-traffic-is-encrypted-by-cilium-wireguard-and-status-listeners-reverify-the-jwt.md)）
- **サービス間同期呼び出し**: gRPC（リクエスト/レスポンス型の操作）
- **サービス間非同期通知**: ビルド完了・デプロイ状態変化等のイベントは、Notification Serviceが集約しテナント/Operatorへ配信する（設計は[notification-service-design.md](../design/notification-service-design.md)、実装済み）。監査ログのingestと同様、ブローカーは置かず送信元プロセス内キュー（`pkg/platformevents`）から`notification-worker`へ直接gRPCで送る方式に決定した（[ADR-0053](../adr/0053-notification-ingest-without-broker.md)。監査ログの[ADR-0048](../adr/0048-audit-log-ingest-without-broker.md)と同型の理由）。メッセージブローカー（NATS JetStream、[ADR-0045](../adr/0045-nats-jetstream-as-platform-message-broker.md)）はテナント向けPubSub Service専用に適用範囲が絞られている（10章参照）
- **コントロールプレーン → データプレーン**: Orchestrator が CRD を通じて K8s API server に望ましい状態を書き込み、コントローラが reconcile してDeployment/Service/Ingress等の実オブジェクトを生成
- **LLMクライアント → MCP Adapter**: MCP（stdio または Streamable HTTP+SSE）。Adapterは薄い変換層に徹し、認可判断はGatewayではなく各Control Plane ServiceおよびIAM Authzに委譲する

## 4.1 Edge Gateway実装の選定

API Gatewayの実装には **Traefik**（Kubernetes Gateway API / IngressRoute CRD）を採用する。

**決定理由**
- Gatewayの責務はAuthN（OIDC/JWT検証）・TLS終端・rate limitに限定し、AuthZは各Control Plane Service側で個別に判断する方針（各サービスがIAM Authzへ問い合わせる）のため、Gateway自体は薄くてよい
- CRD（IngressRoute/Middleware）による宣言的設定で運用コストが低い
- gRPC/gRPC-Web/HTTP2をネイティブサポートし、既存の通信パターン設計とそのまま整合する
- SSE/Streamable HTTPのようなストリーミング応答を素通しできるため、MCP Adapterのエンドポイントも同じTraefikインスタンスに別ルートとして収容できる
- サービスメッシュ導入（Istio/Linkerd。ADR-0141で採用しないと決定）を入れなくても支障がない。後から導入してもTraefikはエッジに立ち続けるだけで、内部トラフィックがサイドカー化されるのみで大きな作り直しは不要

**注意点**
- OSS版TraefikにはJWT検証のネイティブミドルウェアがないため、`ForwardAuth`ミドルウェアからOIDC/JWTを検証するだけの小さなHTTPエンドポイントに委譲する。配置は**IAM Authz**（IAM Adminではない）。理由・検証方式の詳細は[iam-service-design.md](../design/iam-service-design.md) 2章・3章を参照

**却下した選択肢**
- Kong: プラグインは豊富だが、AuthN+TLS+rate limitのみという薄い要件に対して管理DB/Admin APIの運用面が過剰
- Envoy直書き: 最も柔軟だがxDS設定コストが高く、低運用コスト優先の方針と逆行。メッシュ導入を決めた時点で再検討する
- grpc-gatewayによる自前実装: 依存を増やさない利点はあるが、TLS証明書更新・rate limit・HTTP/2アップグレード処理を自作することになり、運用負荷がむしろ増える

## 5. 状態管理・データストア戦略

2つの選択肢を比較：

- **案A: 独自DB（Postgres）を正とする** — コントロールプレーンがメタデータを一元管理し、K8sへは都度マニフェストをpushする命令的な方式。
- **案B: CRDを正とする（Crossplane/Knative方式）** — Application/Build/Release等をCRDとして定義し、K8s自体（etcd）を状態のソースオブトゥルースにする。reconcile・watch・RBAC・楽観的並行制御をK8sの仕組みにそのまま乗せられる。

**推奨: 案B（CRDベース）**。理由：
- 「Kubernetes上に構築」という決定と自然に整合する
- 望ましい状態の保持だけのために別DBを運用する必要がない
- Knative, Crossplane, Cloud Foundry Korifi, Porter など実績のあるパターン

ただし以下はCRDに向かないため別ストアが必要：
- ユーザー/組織/認証情報（IAM） → Postgres
- 課金・利用量の時系列データ → Postgres/時系列DB
- 大量の監査ログ → ClickHouse（ホット層）+ テナント所有オブジェクトストレージ（アーカイブ層）の2層構成。保持ポリシー等の低頻度メタデータはPostgres。スケーラビリティを最優先する決定（[ADR-0044](../adr/0044-audit-log-storage-strategy.md)）。アーカイブ層はStorage Service（[ADR-0051](../adr/0051-audit-archive-uses-storage-write-role-not-dedicated-permission.md)）上に実装済み（2026-10-08、[audit-log-implementation-todo.md](../todo/audit-log-implementation-todo.md) Phase 7、10章参照）

## 6. リポジトリ/Proto構成（案）

```
/proto/                  # .protoファイル。ドメインごとにバージョニング (paas.iam.v1 等)
/services/               # 各サービスのハンドラ実装
  /iam/                  # IAM Admin / Authz / Node Agent
  /project/              # Project Admin
  /manifest/             # Manifest Admin（plan / apply、テンプレート）
  /audit/                # Audit Admin / Writer
  /mcp-adapter/          # MCP(Model Context Protocol)によるControl Plane API公開層
  /gateway/              # (計画中、現状はTraefik+CRDで代替)
  /organization/         # Organization Admin
  /notification/         # Notification Admin / Worker
  /application/          # Application Admin
  /build/                # Build Admin / Build Controller
  /release/              # Release Admin
  /orchestrator/         # K8sコントローラ (Environment/Application reconciler)
  /storage/              # Storage Admin / Controller
  /registry/             # Registry Admin / S3資格情報サイドカー
  /routing/              # Routing Admin / Controller
  /pubsub/               # PubSub Admin（Topic/Subscription、NATS収束）
  /kv/                   # KV Admin（KVStore、資格情報、クォータ返却）
  /workspace/            # Workspace Admin（Workspace CRD、exec、ファイル転送）
  /function/             # Function Admin / Auth / Invoker / Trigger Dispatcher
  /config/               # Config/Secrets Service（services/config、cmd/config-admin）
  /webhook/              # Git webhook受信による自動ビルド（cmd/application-webhook）
  /workloadobs/          # Workload Observability Service（cmd/workloadobs-admin）
  /database/             # Database Service（cmd/database-admin, database-backup-credentials）
  /metering/             # Metering Service（cmd/metering-admin）
  /ai/                   # AI Service（cmd/ai-admin）
  /workloadauth/         # Function呼び出し認証 ForwardAuth（cmd/workload-auth）
/cmd/                    # 各サービスのエントリポイント (iam-admin, iam-authz, iam-nodeagent,
                          #  project-admin, organization-admin, audit-admin, audit-writer, notification-admin,
                          #  notification-worker, application-admin, build-admin, build-controller,
                          #  release-admin, orchestrator, storage-admin, storage-controller,
                          #  registry-admin, registry-s3-credentials, config-admin, workloadobs-admin,
                          #  routing-admin, routing-controller, pubsub-admin, function-admin, workload-auth,
                          #  function-invoker, function-trigger-dispatcher,
                          #  database-admin, kv-admin, workspace-admin, database-backup-credentials, metering-admin, ai-admin, secret-admin, manifest-admin,
                          #  registry-credential-provider,
                          #  application-webhook, mcp-adapter 等)
/db/                     # マイグレーション・repo層 (Postgres, ClickHouse (auditch), Redis/Valkeyキャッシュ)
/pkg/                    # 共通ライブラリ (pkg/authz, pkg/auditlog, pkg/tokenverify,
                          #  pkg/observability, pkg/httpserve 等)
/sdk/go/                 # Go SDK。テナント向け(gcloud的なCLIが利用する薄いクライアントライブラリ)と
                          #  sdk/go/operator (Operator CLI向け) に分かれる。詳細は cli-sdk-design.md / operator-cli-sdk-design.md
/cli/                    # テナント向けCLI (minervaバイナリ、SDKの上に構築。詳細は cli-sdk-design.md)
/cli-operator/           # Operator向けCLI (minerva-operatorバイナリ。詳細は operator-cli-sdk-design.md)
/web/                    # Web Console (console = Tenant Console, operator-console = Operator Console,
                          #  packages = 共有パッケージ。詳細は web-console-design.md)。共有パッケージには
                          #  protoから自動生成したSDK/CLI/MCPリファレンスを置く docs-content も含む（docs-portal-design.md）
/deploy/                 # コントロールプレーン自体のHelm chart(deploy/helm/)と一部の生マニフェスト
/docs/
```

- `buf` で proto の lint / breaking-change検知 / コード生成（サーバースタブ・クライアントスタブ・TypeScript向けConnectクライアント）を統一管理
- CLI/SDK/MCP Adapterはいずれも同じprotoから生成する（実装済み）

## 7. 横断的関心事

- **Observability**: gRPCインターセプタでOpenTelemetryトレーシング、Prometheusメトリクス、構造化ログ（slog/zap）。詳細設計は[observability-design.md](../design/observability-design.md)
- **AuthN/AuthZ**: 内部サービス間はノード間をCilium WireGuardで暗号化し、NetworkPolicyで到達を制限（ADR-0141。メッシュ・内部CAのmTLSは採用しない）、外部はOIDC、認可は自前のビットマスクRBAC（[ADR-0008](../adr/0008-custom-bitmask-rbac-over-opa.md)、`pkg/authz`／`pkg/rbac`）
- **マルチテナント分離**: Project/Environment単位でNamespace分離、NetworkPolicy、ResourceQuota
- **APIバージョニング**: K8s API規約に準拠し `v1alpha1` → `v1beta1` → `v1` と成熟させる

## 8. フェーズ分割（今後の実装ステップの目安）

1. **Phase 1**: IAM + Project Service + Gateway の骨格（認証が通しで動く）
2. **Phase 2**: Application CRD + Orchestrator（既存コンテナイメージをK8sにデプロイできる最小構成）
3. **Phase 3**: Build Service（ソース → イメージ）
4. **Phase 4**: Routing/Domains, Config/Secrets
5. **Phase 5**: Billing/Metering, Audit, マルチクラスタ対応

**現状（2026-11-12時点）**: 上記の順序どおりには進まず、Audit/Notification/Organizationが先に実装され、その後にApplication実行基盤が実装された。実装済み: IAM（Admin/Authz/Node Agent、Web Console/CLI/SDK/MCP Adapter含む全RPC公開層、Workload Identity federationの`ExchangeWorkloadIdentityToken`）、Project Service（[ADR-0074](../adr/0074-project-lifecycle-soft-delete-and-async-cascade.md)の論理削除・非同期カスケード、[ADR-0075](../adr/0075-service-lifecycle-declaration-in-service-operator-contract.md)のサービス依存グラフを含む）、Organization Service（Phase 7を除く、[organization-service-implementation-todo.md](../todo/organization-service-implementation-todo.md)）、Audit Service（`audit-admin`/`audit-writer`、ホット層のClickHouseに加え、署名付きマニフェストによるアーカイブ層とパーティションのプルーニング（`audit-admin archive`/`prune`、2026-10-08）まで。Helm chartは追加済み（archive/pruneのCronJob含む）、残りは計装等、[audit-log-implementation-todo.md](../todo/audit-log-implementation-todo.md)）、Notification Service（全Phase完了）、**Storage Service**（`storage-admin`/`storage-controller`、SeaweedFS、システムバケット、[storage-service-implementation-todo.md](../todo/storage-service-implementation-todo.md)）、**Container Registry**（`registry-admin`＋zot＋`registry-s3-credentials`サイドカー、[container-registry-implementation-todo.md](../todo/container-registry-implementation-todo.md)）、**Application実行基盤のCaaS本体**（`application-admin`/`build-admin`/`build-controller`/`release-admin`/`orchestrator`。Environment/Application reconciler、Buildpacks/BuildKitによるビルド、Flagger＋Traefikによるカナリア、停止・再開、CLI/SDK/Web Consoleまで。マルチクラスタ配置（[ADR-0097](../adr/0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)）、Job CRD、git認証情報の実装は進んだが、実クラスタでの運用整備・ワークロードクラスタ向けHelm展開などは未完で、進捗は[application-execution-implementation-todo.md](../todo/application-execution-implementation-todo.md)を正とする）、CLI/SDK、Web Console、MCP Adapter、Observability基盤（本番Helm展開のみ残）。全サービスに共通する通信経路の詳細は2章2.1〜2.5を参照。**Config/Secrets Service**（`config-admin`、[ADR-0078](../adr/0078-pod-template-in-release-spec-and-environment-scoped-config-crd.md)、`ConfigRevision`。[application-execution-implementation-todo.md](../todo/application-execution-implementation-todo.md) Phase 7b）、**Workload Observability Service**（`workloadobs-admin`、VictoriaLogs＋固定PromQL、[workload-observability-implementation-todo.md](../todo/workload-observability-implementation-todo.md)。Prometheus本番展開は残）、`application-webhook`による自動ビルド、プロジェクトのサービス有効化を認可へ反映する仕組み（[ADR-0100](../adr/0100-service-enablement-masks-effective-permissions-with-distinct-deny-reason.md)）も実装済み。**PubSub Service**（`pubsub-admin`、[pubsub-service-implementation-todo.md](../todo/pubsub-service-implementation-todo.md)。NATS JetStreamのAccount/Stream/Consumerへ収束、短命user JWTの発行）、**Function Service**（`function-admin`/`workload-auth`/`function-trigger-dispatcher`、[function-implementation-todo.md](../todo/function-implementation-todo.md)。Helmの実インストールは残）も実装済み。**Database Service**（`database-admin`＋CloudNativePG、[database-service-design.md](../design/database-service-design.md)、[database-service-implementation-todo.md](../todo/database-service-implementation-todo.md)。Phase 0のスパイク結果は[database-service-spike-results.md](../spikes/database-service-spike-results.md)）も実装済み（Phase 0〜6、CLI/SDK/MCP/Console、Helm chart、Kindスタックでの通し確認まで。残りは外部接続の実装、実クラスタへの`helm install`、容量の実測）。**AI Service**（`ai-admin`、[ai-service-design.md](../design/ai-service-design.md)、[ai-service-implementation-todo.md](../todo/ai-service-implementation-todo.md)。BYOKの資格情報、`AnalyzeFailure`・`Chat`、SDK/CLI/MCP/Web・Operator Console、Helm chart、Kindスタックへの導入まで。実LLM（Gemini）とmcp-adapter経由の結合確認済み。残りは`anthropic`アダプタの実キー確認、失敗Build/Releaseでの分析、負荷・規模の確認）も実装済み。**Metering Service**（`metering-admin`、[metering-service-design.md](../design/metering-service-design.md)、[metering-service-implementation-todo.md](../todo/metering-service-implementation-todo.md)。[ADR-0123](../adr/0123-metering-service-hourly-usage-records-in-postgres-from-existing-metrics.md)で[ADR-0087](../adr/0087-supply-chain-scan-sbom-and-usage-signals-without-metering-service.md)の「専用サービスは作らない」を置き換えた。Phase 0〜7（収集・ロールアップ・`MeteringService`・CLI/SDK/MCP/Console・Operator向け・Helm chart・アラート）実装済み（2026-10-23）。残りは実クラスタへのデプロイと`promtool test rules`の実行）。未着手: Billing（課金・プラン、Meteringの後続）。マルチクラスタ構成のHelm展開と、クラスタをまたぐサービス間アクセスは[multi-cluster-helm-implementation-todo.md](../todo/multi-cluster-helm-implementation-todo.md)・[cluster-topology-design.md](./cluster-topology-design.md)を参照。コア制御プレーンのHelm chartは`deploy/helm/`に追加済み（[helm-core-services-implementation-todo.md](../todo/helm-core-services-implementation-todo.md)）で、実クラスタへのデプロイ検証が残る。設計と決定の経緯は[application-execution-design.md](../design/application-execution-design.md)、[ADR-0059](../adr/0059-environment-crd-for-namespace-bootstrap.md)〜[ADR-0094](../adr/0094-registry-token-denied-audit-attribution-and-subject-claim.md)を参照。

## 9. Google Cloudとの違い（前回議論の補足）

- GCPは Spanner のようなグローバル分散ストアと Borg/GKE を基盤にした超大規模構成だが、本プロダクトは単一〜少数のK8sクラスタを前提とし、状態管理もCRDベースで軽量に保つ。
- gRPCの採用自体はGoogle社内のStubby（gRPCの前身）の思想を踏襲しており、内部通信方式としての方向性は近い。
- CLI/SDKはprotoから生成する点で `gcloud` 的なアプローチを踏襲できる（`/cli` ディレクトリで実装済み、詳細は6章）。

## 10. 未決定・要検討事項

- メッセージブローカーの選定（NATS vs Kafka）。監査ログのingestは[ADR-0048](../adr/0048-audit-log-ingest-without-broker.md)でブローカーなしに決定・実装済み（4章参照）。Notification Serviceのingestも同様に[ADR-0053](../adr/0053-notification-ingest-without-broker.md)でブローカーなしに決定・実装済み。NATS JetStream（[ADR-0045](../adr/0045-nats-jetstream-as-platform-message-broker.md)）は、Platformクラスタのサービス間状態イベント（Project状態の認可反映）として[ADR-0090](../adr/0090-nats-jetstream-for-platform-state-events-and-project-state-authz.md)で導入済み。**テナント向けPubSub Service**（[ADR-0046](../adr/0046-tenant-pubsub-hybrid-exposure.md)）は[ADR-0106](../adr/0106-pubsub-service-postgres-claims-nats-account-per-project-and-scoped-user-jwt.md)で方式を決定し実装済み
- マルチクラスタ対応の方式（Cluster APIの利用可否、配置の単位・配置情報の持ち場所）。実行基盤の規模を賄うためにワークロードクラスタを複数持つことは[ADR-0097](../adr/0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)で決定済み
- プラットフォームがユーザー所有の外部リソース（例: 監査ログアーカイブをユーザー自身のオブジェクトストレージへ保存する場合など）へアクセスするための外部認証情報の保管・利用方式（Workload Identity連携やサービスアカウントキー相当の仕組みが必要）。**2026-09-28、プラットフォームが自前ホストするStorage Service（SeaweedFS）をテナントが使うケースについては[ADR-0061](../adr/0061-storage-service-self-hosted-seaweedfs.md)・[ADR-0063](../adr/0063-workload-identity-federation-consolidated-in-iam.md)で設計解決**（K8sネイティブのProjected ServiceAccountToken + OIDC federationをIAMに統合し、Storage Serviceがブローカーとして一時資格情報を発行する）。テナントが真に外部（AWS/GCP等の他社クラウド）のオブジェクトストレージを指定するケースは、minervaのOIDC発行者をその外部クラウド側に信頼させる設定がテナント側に必要になるため、引き続き別問題として残る。監査ログアーカイブは前者（自前Storage Service）で実装ブロックが解消し、実装済み（5章、[audit-log-implementation-todo.md](../todo/audit-log-implementation-todo.md) Phase 7、[ADR-0051](../adr/0051-audit-archive-uses-storage-write-role-not-dedicated-permission.md)）。関連して、プラットフォーム側システムサービスが自己申告でRoleBindingを得る仕組み（テナント外部ストレージへのアクセスそのものではない）は[ADR-0025](../adr/0025-trusted-system-service-role-binding-registry.md)で別途決定済み
