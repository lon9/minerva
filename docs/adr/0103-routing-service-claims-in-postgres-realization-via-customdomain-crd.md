# ADR-0103: Routing Serviceはドメインの請求（claim）をPlatformのPostgresに持ち、実体化はワークロードクラスタの`CustomDomain` CRDとcontrollerに任せる

**Date**: 2026-10-09
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0080](0080-tenant-default-hostname-and-wildcard-tls-on-dedicated-entrypoint.md)は既定ホスト名とワイルドカードTLSだけを提供し、カスタムドメインを「Routing Service」に先送りした。Routing Serviceの設計では、次の制約が互いに引っ張り合う。

- 実行基盤は[ADR-0003](0003-crd-based-state-management.md)で「CRDが正」、[ADR-0097](0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)でマルチクラスタ（controllerは各ワークロードクラスタ、gRPC adminはPlatform）になった
- **カスタムドメインは全クラスタを通じて一意**でなければならない（同じ`www.example.com`を2つのProjectが取れてはならない）。CRDはクラスタごとのetcdに分かれており、クラスタ間の一意性を強制できない。既定ホスト名がクラスタ内の一意性で済むのは、名前にクラスタ名とハッシュが入っているから（ADR-0080）
- 所有権の検証（DNSのTXT/CNAME引き）は外部ネットワークへの問い合わせで、ワークロードクラスタのcontrollerに持たせる理由がない
- Orchestratorは単一レプリカのクラスタcontrollerで、既に責務が多い。証明書のライフサイクルまで足したくない
- Project単位のクォータはPostgres（`project_quotas`、ADR-0097）の前例がある

## Decision

### 1. 2プロセスに分ける

| プロセス | 置き場所 | 責務 |
|---|---|---|
| `routing-admin`（`services/routing`、`cmd/routing-admin`） | Platformクラスタ | gRPC CRUD、ドメインclaimの一意性管理（Postgres）、DNS検証ワーカー、`CustomDomain` CRDのワークロードクラスタへの書き込み、`ServiceOperatorService` |
| `routing-controller`（`cmd/routing-controller`） | 各ワークロードクラスタ | `CustomDomain` CRDをwatchし、cert-manager `Certificate`とTraefik `IngressRoute`を作る。CRDの`status`に結果を書く |

Storage（`storage-admin`/`storage-controller`）、Build（`build-admin`/`build-controller`）と同じ分け方。

### 2. 正の置き場所を二つに分け、境界を明示する

- **Postgres（`custom_domains`）**: ドメインの**請求**（どのProject/Applicationがどのホスト名を持つか）、所有権の検証状態、ライフサイクル状態。クラスタ横断の一意性はここ（部分一意インデックス）で強制する
- **`CustomDomain` CRD**: 検証済みのclaimの**実体化の指示**。`routing-admin`が検証通過後にだけ作る。`status`（証明書・ルートの状態）は`routing-controller`が書き、`routing-admin`が`Get/List`時に読んでマージする

ADR-0003の「CRDが正」は、ワークロードを実行するオブジェクトの話であり、請求の一意性のようなPlatform全体のメタデータには適用しない（`project_quotas`と同じ整理）。実体（Certificate/IngressRoute）の状態の正はCRDとK8sにある。

### 3. 実体化はOrchestratorではなく`routing-controller`が行い、バックエンドは`Application.status.route`で受け取る

`routing-controller`はApplicationの`IngressRoute`を触らず、ドメインごとに別の`IngressRoute`（`cd-<domain_id>`）を作る。バックエンド（Service/TraefikService、ポート）は、Orchestratorが`Application.status.route`（`{kind, name, port}`）に公開した値を使う。これはカナリアの有無（ADR-0071）に左右されず、Orchestratorに証明書の知識を持たせない。

### 4. `CustomDomain`のownerReferenceはApplicationにする

Application削除でCRDがカスケード削除される。Postgres側の行は`routing-admin`の掃除ワーカー（CRDが消えたらclaimを解放）と`OnProjectDeleted`（[ADR-0075](0075-service-lifecycle-declaration-in-service-operator-contract.md)）で解放する。

### 5. サービスの扱い

`OPT_IN`、`depends_on: [application]`、`handles_project_deletion: true`（[ADR-0076](0076-service-enablement-policy-core-always-on-workload-opt-in.md)）。

## Alternatives Considered

### Alternative 1: CRDだけを正にし、一意性はAdmission Webhook/Platformクラスタの代表CRDで取る
- **Pros**: ADR-0003と一貫する
- **Cons**: 全クラスタ共通の一意性には、結局どこか1か所の直列化点が要る。Platformクラスタに全ドメインの代表CRDを置くと、クラスタを分けた意味（etcd容量の分散）が薄れ、検証ワーカーの状態もCRDのstatusに押し込むことになる
- **Why not**: 一意性と検証の状態遷移はリレーショナルな制約のほうが素直に書ける

### Alternative 2: Orchestratorに`Application.spec.customDomains`を足し、IngressRouteとCertificateも作らせる
- **Pros**: 新サービスが不要
- **Cons**: クラスタ横断の一意性・所有権検証が置き場を失う。Orchestratorの責務が肥大し、証明書の再試行が全Applicationのreconcileに影響する
- **Why not**: 責務の分離（ADR-0072/0073の方針）に反する

### Alternative 3: Postgresだけを正にし、`routing-admin`が直接IngressRoute/Certificateをapplyする
- **Pros**: CRDが不要
- **Cons**: Platformから各ワークロードクラスタの`IngressRoute`/`Certificate`を直接書くと、失敗時の再試行・ドリフト修復を自前で作ることになる。controller-runtimeのreconcileの利点を失う
- **Why not**: 他サービスのパターン（admin→CRD→controller）から外れる

## Consequences

### Positive
- クラスタを増やしてもドメインの一意性が保たれる
- 証明書・ルートの障害がクラスタ内に閉じ、Orchestratorに波及しない
- 既存のadmin/controllerのパターン（Storage等）をそのまま使える

### Negative
- 正が二か所（Postgres=請求、CRD=実体）になり、不整合（CRDだけ残る、行だけ残る）の掃除が要る
- Orchestratorに`status.route`を公開する小さな変更が入る

### Risks
- 掃除ワーカーが誤って有効なclaimを解放すると、他者が同じホスト名を取れる。解放は「CRDが`NotFound`かつApplicationも存在しない」ことを確認してから行い、所有権検証（ADR-0104）が引き続き防御線になる

## Related

- [routing-service-design.md](../design/routing-service-design.md)
- [ADR-0003](0003-crd-based-state-management.md)、[ADR-0080](0080-tenant-default-hostname-and-wildcard-tls-on-dedicated-entrypoint.md)、[ADR-0097](0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)
- [ADR-0104](0104-custom-domain-ownership-by-txt-token-and-routing-target-dns-check.md)、[ADR-0105](0105-custom-domain-tls-per-domain-cert-manager-http01.md)
