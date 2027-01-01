# ADR-0061: テナント向けオブジェクトストレージは自前ホストのStorage Service（SeaweedFS）として提供する

**Date**: 2026-09-28
**Status**: accepted (Decision 2 は [ADR-0072](0072-bucket-as-independent-project-scoped-crd-decoupled-from-environment.md) で置き換え。バケットはEnvironmentとは独立したProjectスコープのBucket CRDとする)
**Deciders**: lon9, Claude

## Context

[application-execution-design.md](../design/application-execution-design.md) §10は、Build CRDの`tarballObjectRef`等が前提とする「外部オブジェクトストレージへの認証情報」を未決定事項としていた。当初はテナントが自分で用意した外部オブジェクトストレージ（S3/GCS等）へ、Config/Secrets Service経由で静的な資格情報を注入する方式（テナントの持ち込み方式）を想定していたが、以下の理由でプラットフォームが自前の管理型オブジェクトストレージサービスを提供する方針に変更する。

- テナントが管理型ストレージを持ち込まずに使い始められる方が、PaaSとしての価値が高い
- [ADR-0051](0051-audit-archive-uses-storage-write-role-not-dedicated-permission.md)は「プラットフォームのオブジェクトストレージサービス」の存在と、そこが定義する書き込み専用の事前定義ロールを前提にしており、監査ログアーカイブ層（[ADR-0044](0044-audit-log-storage-strategy.md)）の実装はこのサービスの構築を待っている
- バックエンド候補として最初にMinIOを検討したが、MinIOは2025年12月にmaintenance mode入り、2026年4月にリポジトリがarchive化され、実質的にコミュニティ版の開発が終了している（有償のAIStorへの移行が会社の方針）ため不採用とする

バックエンド候補としてMinIO（不採用）、SeaweedFS、Garage、Cephを比較した。

- **SeaweedFS**: Apache 2.0、12年の実績、数百人のコントリビュータ、Kubeflow PipelinesがデフォルトのオブジェクトストレージバックエンドとしてSeaweedFSを採用。S3互換API、K8s CSIドライバ、erasure coding、cloud tieringを持つ。STSの`AssumeRoleWithWebIdentity`（OIDC federationによる一時資格情報発行）をネイティブ実装しており、`weed/iam/sts`パッケージとして提供される。master/volume/filerという複数コンポーネントを持ち、単一ノード構成でもGarageよりは設定項目が多い
- **Garage**: Rust製、Deuxfleurs製。エッジ/小規模向けに依存が最も少なく、省リソースで動く。ただしIAM/STSの機能が薄く、動的なスコープ付き一時資格情報の発行という要件（本設計の中核）を満たさない
- **Ceph（Rook経由）**: 最も高機能だが、OSD/MON/MGR等の運用コストがプロジェクトの省リソース方針（[control-plane-architecture.md](../architecture/control-plane-architecture.md) §9、ADR-0002/ADR-0060と同じ判断基準）に見合わない

## Decision

**テナント向けオブジェクトストレージは、プラットフォームが自前ホストする`Storage Service`として提供する。バックエンドはSeaweedFSを採用する。**

1. **新サービス**: `storage-admin`（`services/storage`）を新設し、バケットのCRUD（管理系）を担う。実行環境定義への追加は[application-execution-design.md](../design/application-execution-design.md)側で行う（2026-09-29以降、Storage Serviceの設計は[storage-service-design.md](../design/storage-service-design.md)へ分離）
2. **バケットの実体管理**: [ADR-0003](0003-crd-based-state-management.md)（CRDが正）の一貫性に揃え、Environment CRDと1:1の関係を持つ`Bucket`概念として、OrchestratorのEnvironmentReconcilerが（Namespace/ResourceQuota/NetworkPolicyの払い出しと同様に）SeaweedFSの管理APIへバケット作成をreconcileする
3. **権限キーは書き込みと削除・上書きを分離する**（[ADR-0051](0051-audit-archive-uses-storage-write-role-not-dedicated-permission.md) Decision 3の要件を満たす）。バケット管理操作（作成・削除等）と、バケットへのデータアクセス許可（読み取り専用/書き込み専用/削除可）を別の権限キー・事前定義ロールとして分離する。具体的なキー名・スキーマは実装時に決定するが、「テナントが通常のロールとして付与できる」（テナント付与不可の属性を持たない）方針を踏襲する
4. **資格情報発行はブローカー方式**とする。詳細は[ADR-0063](0063-workload-identity-federation-consolidated-in-iam.md)を参照。アプリ・Audit Log Service等の書き込み元はSeaweedFSのSTSへ直接アクセスせず、MinervaのIAMを経由して一時資格情報を取得する
5. **データプレーンはS3互換**。SeaweedFSのSTSが返す一時資格情報はAWS STS標準形式（AccessKeyId/SecretAccessKey/SessionToken）であり、標準のS3 SDK（boto3、aws-sdk-go等）がそのまま使える。Minerva独自のSDKはデータプレーンには不要
6. **[ADR-0044](0044-audit-log-storage-strategy.md)との関係**: 本サービスは「テナントが自身のProjectに紐づくバケットとして使う」ものであり、ADR-0044が言う「テナント所有オブジェクトストレージ」の実体になりうる。ただしADR-0044は「各Projectが設定した外部オブジェクトストレージ（S3互換）」という表現を維持しており、テナントが真に外部（AWS/GCP等の他社クラウド）を指定するケースは引き続き別問題として残る（[control-plane-architecture.md](../architecture/control-plane-architecture.md) §10の外部認証情報保管方式は、その場合にのみ必要になる。本サービス自身へのアーカイブは本ADRの資格情報ブローカーで完結する）

## Alternatives Considered

### Alternative 1: MinIOを採用する
- **Why not**: 2026年にコミュニティ版が実質EOL。新規導入する基盤として選ぶべきではない

### Alternative 2: Garageを採用する
- **Pros**: 最も省リソース、設定がシンプル
- **Cons**: IAM/STSが薄く、Workload Identity federationによる動的スコープ付き資格情報発行ができない
- **Why not**: 本設計の中核要件（アプリ・監査ログアーカイブへの動的な一時資格情報発行）を満たさない

### Alternative 3: テナント持ち込み外部ストレージのみとし、管理型ストレージを提供しない
- **Pros**: プラットフォーム側の運用コストがゼロ
- **Cons**: PaaSとしての利便性が下がる。ADR-0051が前提とする「プラットフォームのオブジェクトストレージサービス」が存在しないままになり、監査ログアーカイブ層がブロックされ続ける
- **Why not**: 既存ADRの前提と矛盾し、アーカイブ層の実装を無期限にブロックする

## Consequences

### Positive
- 監査ログアーカイブ層（ADR-0044/0051）の実装ブロッカーが設計上解消する
- テナントは外部ストレージを用意せずにPaaSを使い始められる
- S3互換のため、既存エコシステム（S3 SDK・ツール）がそのまま使える

### Negative
- 新規サービス（storage-admin）とSeaweedFSクラスタの運用コストが増える
- SeaweedFSのmaster/volume/filerという複数コンポーネント構成は、Garageと比べ単一ノードでの初期セットアップがやや複雑

### Risks
- SeaweedFSは12年の実績があるが、MinIOほどのマインドシェアはない。今後のメンテナンス状況は継続的に確認する必要がある
- Decision 3の「書き込みと削除・上書きの分離」は、S3のポリシーだけでは実現できない（`s3:PutObject`は既存キーの上書きも許す）。バケットのバージョニングまたはObject Lockが前提になるため、SeaweedFSでの対応状況を実装前に確認する（[application-execution-design.md](../design/application-execution-design.md) 10章）
- Decision 1（`storage-admin`がバケットのCRUDを担う）とDecision 2（EnvironmentReconcilerがバケットを作る）で、バケットの作成主体が2つある。どちらに一本化するかは実装前に決める（同10章）

## Related

- [ADR-0003](0003-crd-based-state-management.md): CRDベースの状態管理
- [ADR-0044](0044-audit-log-storage-strategy.md): 監査ログアーカイブ層の前提
- [ADR-0051](0051-audit-archive-uses-storage-write-role-not-dedicated-permission.md): 本サービスが定義する権限キー・事前定義ロールに依存する
- [ADR-0062](0062-self-hosted-container-registry-zot-on-storage-service.md): コンテナレジストリのバックエンドとして本サービスを利用する
- [ADR-0063](0063-workload-identity-federation-consolidated-in-iam.md): 資格情報発行のブローカー方式・Workload Identity federation
- [application-execution-design.md](../design/application-execution-design.md)
- [storage-service-design.md](../design/storage-service-design.md): 2026-09-29に分離した独立設計書
