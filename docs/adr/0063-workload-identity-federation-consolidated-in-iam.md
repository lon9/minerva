# ADR-0063: テナントワークロードのWorkload IdentityはK8sネイティブOIDC federationとし、IAMに統合する

**Date**: 2026-09-28
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0061](0061-storage-service-self-hosted-seaweedfs.md)でStorage Serviceを自前ホストすることにしたが、デプロイされたテナントアプリケーション（Application CRDが生成するPod）が、次の2種類のAPIをどう認証・認可して呼ぶかが未決定だった。

1. Storage Service（SeaweedFS）への直接アクセス（バケットのGet/Put）
2. minerva自身のテナント向けRPC（Notification送信等）

既存の非対話的認証手段は[cli-sdk-design.md](../design/cli-sdk-design.md) §4のClient Credentialsグラント（`minerva auth login --service-account-key=`、静的なHydra client_id/client_secretをServiceAccountとして発行）のみである。これをそのままアプリのPodに注入する案（案A）は実装コストゼロだが、静的で長命なsecretがPod内に残り続ける弱点がある。

内部サービス間の認証手段としては[control-plane-architecture.md](../architecture/control-plane-architecture.md) §10で「サービスメッシュ導入の要否（Istio/Linkerd vs 自前mTLS）」がSPIFFE/SPIRE等とともに未決定のまま残っている。今回の要件（テナントワークロードからのAPI呼び出し）はこれとは別の問題だが、同じ「ワークロードに検証可能な身元を持たせる」という性質を持つため、SPIFFE/SPIREを流用する案も検討した。

調査の結果、SeaweedFSは STSの`AssumeRoleWithWebIdentity`（OIDC IDトークンを検証し一時資格情報を発行する、AWS IRSA/GCP Workload Identityと同型の仕組み）をネイティブ実装していることが判明した。K8sは標準機能として、各Podに短命（既定TTL、自動ローテーション）なProjected ServiceAccountTokenを発行でき、APIサーバー自身が`--service-account-issuer`/`--service-account-jwks-uri`でOIDC互換のdiscovery/JWKSエンドポイントを持てる。これは追加インフラなしでAssumeRoleWithWebIdentityの検証対象になりうる。

## Decision

**テナントワークロードのWorkload Identityは、K8sネイティブのProjected ServiceAccountToken + OIDC federationとする。SPIFFE/SPIREは導入しない。この仕組みをIAM Serviceに統合し、Storage Service向け・minerva RPC向けの両方を1つのfederationで扱う。**

### 1. SPIFFE/SPIREを導入しない理由

- K8s APIサーバーのOIDC issuerを流用すれば追加コンポーネント（SPIRE Server/Agent DaemonSet、trust domain管理）なしで同等の効果が得られる
- SPIFFE/SPIREは内部サービス間mTLSメッシュ・将来のマルチクラスタ対応という、[control-plane-architecture.md](../architecture/control-plane-architecture.md) §10で既に保留されているもっと大きい決定に紐づく。テナントワークロードのAPI呼び出しという1機能のためだけに先取りして導入すると、後でメッシュ全体の決定をする際に重複・手戻りが生じる
- 省リソース方針（ADR-0002/ADR-0060と同じ判断基準）に照らし、必要になるまで導入しない

### 2. ブローカー方式（単一audience）

アプリはSeaweedFSのSTSへ直接アクセスしない。**MinervaのIAMを唯一の許可判断・トークン発行点とし、Storage Serviceへの資格情報発行もIAM経由のブローカー方式にする。**

- IAMに`ExchangeWorkloadIdentityToken`（仮称）を新設する。アプリの投影済みServiceAccountToken（`aud`はMinerva platform向けの単一値）を検証し、対応するWorkloadIdentityBindingの紐付け先ServiceAccountとしての短命なMinerva access tokenを発行する。以降のminerva RPC呼び出しはこのトークンをBearerとして使い、既存の`pkg/authz`のCheckPermission経路にそのまま乗る
- Storage Serviceのデータアクセスが必要な場合、アプリはこのMinerva access tokenで`StorageService.GetStorageCredentials`を呼ぶ。Storage ServiceはMinerva IAMの権限チェックの後、内部的にSeaweedFSのSTSを呼び（STSへ渡すトークンと、一時資格情報を当該Environmentのバケット・許可された操作に絞るセッションポリシーは実装前に決める。[application-execution-design.md](../design/application-execution-design.md) 10章）、得られた一時資格情報（AccessKeyId/SecretAccessKey/SessionToken、AWS STS標準形式）をアプリへ返す
- データプレーン（GetObject/PutObject自体）はMinervaを経由せず、アプリが標準のS3 SDKで直接SeaweedFSのS3ゲートウェイへアクセスする
- この構成により、アプリ側が用意するaudienceは1つ（Minerva platform向け）のみでよく、SeaweedFS向け・Minerva向けでaudienceを分離する必要がなくなる。将来ストレージバックエンドを差し替える場合も、影響はStorage Serviceのブローカー実装に閉じ込められる

### 3. 汎用WorkloadIdentityBinding（ストレージに限定しない）

バインディングと交換RPCはストレージ専用に作らず、**任意のMinerva principal向けの汎用プリミティブ**として設計する。

- スキーマ: `issuer`（検証対象のOIDC発行者）、`subject`（期待するK8s ServiceAccountTokenの`sub`、例: `system:serviceaccount:env-<environment_id>:<application-id>`）、`audience`、紐付け先のServiceAccount（交換後にMinerva上で誰として扱うか）
- ロールはバインディングに持たせない。紐付け先ServiceAccountへの通常のRoleBindingで与え、RoleBindingとバインディングという2つの権限源を作らない
- 将来Queue Service・Database Service等の新しい連携が出てきても、各サービスは自分の権限キーを定義するだけでよく、IAM側にバインディング機構を追加する必要はない。これにより「連携が増えるたびに個別の身元連携機構が増殖する」事態を防ぐ

### 4. ServiceAccount（principal）とHydra/WorkloadIdentityの認証バインディングを分離する

現行の[iam-service-design.md](../design/iam-service-design.md) §7は、ServiceAccount作成時に必ずHydra OAuth2 Client（client_credentials）を1つ作成する1:1の実装になっている。これをやめ、次のように分離する。

- **ServiceAccount（principal）**: 権限が紐付く識別子。RoleBinding・監査ログの`principal_id`・IAM Consoleの一覧はこれを参照する。この部分は変更しない
- **認証バインディング**: ServiceAccountにぶら下がる、認証方式ごとの別レコード
  - `HydraClientCredentialsBinding`（既存、client_id/client_secret）
  - `WorkloadIdentityBinding`（新規、issuer/subject/audience、secretを持たない）
- 1つのServiceAccountが複数の認証バインディングを同時に持てるようにし、静的secret運用からWorkload Identityへの無停止移行を可能にする

この分離は、GCPのService Account（1つのアカウントにキーベース認証とWorkload Identity Federationの両方を後付けできる）の実際のモデルと同型であり、`ServiceAccount`という既存の呼称・概念を変えずに済む。

### 5. Application PodへのServiceAccount自動払い出し

FunctionとJob（[ADR-0085](0085-worker-application-kind-and-job-crd-on-native-batch.md)）にも同じ仕組みで払い出す。以下の「Application」は、これらのワークロード全般に読み替える。

OrchestratorがApplicationごとにK8s ServiceAccountを自動生成し、生成するDeploymentのPodSpecにそれを指定してProjected ServiceAccountTokenをマウントする。**既定は無権限（fail-closed）**とし、Project管理者が明示的にWorkloadIdentityBindingとロールを紐付けない限り、そのApplicationはStorage/RPCいずれにもアクセスできない（[ADR-0012](0012-fail-closed-authz-with-node-agent-fallback.md)のfail-closed方針）。サービス自身がRoleBindingを自己申告で得る[ADR-0030](0030-project-service-enablement.md)・[ADR-0055](0055-notification-fanout-role-binding-instead-of-platform-admin-bypass.md)とは異なり、テナントのワークロードには自動付与しない。

## Alternatives Considered

### Alternative 1: SPIFFE/SPIREを導入する
- **Pros**: マルチクラスタ・マルチクラウドに対しても同一の身元連携が可能。業界標準
- **Cons**: SPIRE Server・Agent DaemonSet・trust domain管理という運用コストが増える
- **Why not**: 現時点で単一〜少数クラスタが前提であり、K8sネイティブのOIDC federationで要件を満たせる。マルチクラスタ対応の時期・方式は[control-plane-architecture.md](../architecture/control-plane-architecture.md) §10で別途保留されており、そちらの決定と合わせて再検討する

### Alternative 2: アプリがSeaweedFSのSTSへ直接アクセスする
- **Pros**: Minerva側の実装が最小で済む
- **Cons**: audienceをMinerva向け・SeaweedFS向けで分離する必要があり、取り違えリスクが残る。将来バックエンド差し替え時にアプリのランタイムコードが影響を受ける
- **Why not**: ブローカー方式の追加コストが小さく、上記のリスクを避けられる

### Alternative 3: 静的Client Credentials（案A）のみを維持する
- **Pros**: 実装コストゼロ、既存のcli-sdk-design.md §4をそのまま使える
- **Cons**: 長命なsecretがPod内に残り、ローテーション漏れのリスクがある。Storage Service側だけsecretlessでRPC呼び出し側だけ静的secret、という非対称が運用上の混乱を招く
- **Why not**: 一貫性を優先する。ただし人手が絡む一時的な用途（デバッグ）向けのフォールバックとしては残す

## Consequences

### Positive
- 静的な長命secretをApplication Podに置く必要が原則なくなる
- ストレージ・minerva RPCの両方が同じfederation機構に乗り、audienceが1つで済む
- 将来の連携追加（Queue Service等）がIAM側の変更なしで可能になる
- ServiceAccountとHydra固有情報の分離により、認証方式の追加・移行がPrincipal/RoleBindingのスキーマに影響しない

### Negative
- IAMに新RPC（WorkloadIdentity交換）とバインディングのCRUD・スキーマ拡張が必要
- Orchestratorのreconcilerに、ServiceAccount自動生成・Projected Token投影の責務が増える
- `CreateServiceAccount`のHydra 1:1実装（iam-service-design.md §7）を変更する必要がある

### Risks
- 交換後のaccess tokenはGateway・各サービスが検証できる発行者（現状Hydra）から出す必要がある。IAMが独自に署名すると検証経路が2つになるため、HydraのJWT Bearer grant（RFC 7523、trust relationship）でK8s APIサーバーの発行者を信頼させる案を第一候補として実装前に検証する
- WorkloadIdentity交換RPCの実装バグが直接テナントワークロードの認可に影響する。単体テストでissuer/subject/audienceの検証ロジックを網羅する必要がある（実装時のTDD対象として明記）

## Related

- [ADR-0012](0012-fail-closed-authz-with-node-agent-fallback.md): fail-closed方針
- [ADR-0030](0030-project-service-enablement.md), [ADR-0055](0055-notification-fanout-role-binding-instead-of-platform-admin-bypass.md): 自己申告的RoleBindingの既存パターン
- [ADR-0061](0061-storage-service-self-hosted-seaweedfs.md): 本ADRのブローカー対象
- [cli-sdk-design.md](../design/cli-sdk-design.md) §4: 既存のClient Credentials認証（フォールバックとして残る）
- [iam-service-design.md](../design/iam-service-design.md) §7: ServiceAccount/Hydraの現行1:1実装（変更対象）
