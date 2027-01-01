# ADR-0062: コンテナレジストリは自前ホストのzotとし、blobストレージにStorage Serviceを流用する

**Date**: 2026-09-28
**Status**: accepted (Decision 2・3は[ADR-0073](0073-container-registry-as-independent-project-scoped-service-with-token-auth.md)で置き換え)
**Deciders**: lon9, Claude

## Context

[application-execution-design.md](../design/application-execution-design.md) §3.3（Build CRD）は`status.imageRef`をContainer Registryのイメージダイジェストとして扱う設計だが、レジストリの実体（どのソフトウェアを使うか、ホスト方式）は未選定だった。

候補としてHarbor、zot、クラウドマネージドレジストリ（GHCR/ECR/GAR等）を比較した。

- **Harbor**: UI・プロジェクト単位のRBAC・脆弱性スキャン（Trivy）・レプリケーションを持つフル機能レジストリ。core/portal/jobservice/registry/trivy/redis/postgresという多コンポーネント構成で、プロジェクトの省リソース方針（[control-plane-architecture.md](../architecture/control-plane-architecture.md) §9、ADR-0002/ADR-0060と同じ判断基準）と噛み合わない。またminervaは既に独自のIAM/RBACを持っており、Harbor自身のプロジェクト/RBAC機能は冗長になる
- **zot**: CNCF、OCI Distribution Spec準拠の単一Goバイナリ。DBを持たず、S3互換オブジェクトストレージをblobストレージバックエンドとして使える。GC・脆弱性スキャン連携（Trivy）もプラグイン的に持つが、Harborよりはるかに軽量
- **クラウドマネージドレジストリ**: 運用負荷はゼロだが、クラウドロックインと追加コストが生じ、単一〜少数クラスタ・セルフホスト前提（[control-plane-architecture.md](../architecture/control-plane-architecture.md) §9）の方針と合わない。OSS化の意向（将来）とも相性が悪い

[ADR-0061](0061-storage-service-self-hosted-seaweedfs.md)で自前のStorage Service（SeaweedFS）を採用したことで、レジストリ専用のストレージを別途持たずに済む選択肢が生まれた。

## Decision

**コンテナレジストリは自前ホストの`zot`とし、blobストレージバックエンドに[ADR-0061](0061-storage-service-self-hosted-seaweedfs.md)のStorage Service（SeaweedFS）を使う。**

1. zotをクラスタ内にDeploymentとして配置し、S3互換のstorage driverでStorage Serviceのバケットを指す。レジストリ専用のPVC/ストレージクラスタは持たない
2. **v1の認可モデルは単純化する**: エンドユーザーはレジストリに直接触れない。push権限は`build-controller`が起動するビルド実行Podのみに限定し、pull権限はクラスタ内ネットワーク（kubeletからのイメージpull）に限定する。zot自身のRBAC機能やminervaのIAMをレジストリ認可に統合する作業はv1では行わない（YAGNI。エンドユーザーが直接レジストリを操作するユースケースが出た時点で再検討する）
3. push/pull資格情報は静的なものを置かず、[ADR-0063](0063-workload-identity-federation-consolidated-in-iam.md)のWorkload Identity federationパターンに揃える方向で検討するが、v1実装時に静的credentialで簡略化してもよい（レジストリはBuild Controllerからのみ書き込まれる閉じた経路のため、他の外部公開APIほど厳密さを要求しない）

## Alternatives Considered

### Alternative 1: Harborを採用する
- **Pros**: UI・RBAC・脆弱性スキャン・レプリケーションが標準搭載
- **Cons**: Postgres/Redis/Clair/Portalを含む多コンポーネント構成。minerva自身のIAM/RBACと機能が重複する
- **Why not**: 省リソース方針に反し、機能の大半（UI・独自RBAC）を使わない

### Alternative 2: クラウドマネージドレジストリ（GHCR/ECR/GAR等）を使う
- **Pros**: 運用負荷ゼロ
- **Cons**: クラウドロックイン、追加コスト、セルフホスト前提のプロダクト方針と不整合
- **Why not**: 「単一〜少数のK8sクラスタを前提とし、セルフホストできる」という一貫した方針（[control-plane-architecture.md](../architecture/control-plane-architecture.md) §9）に反する

## Consequences

### Positive
- レジストリ専用のストレージインフラを追加で持たずに済む（Storage Serviceの流用）
- 単一バイナリ・DB不要で運用コストが低い
- v1の認可モデルを単純化することで実装コストを抑えられる

### Negative
- zot自身のRBAC/UIを使わないため、将来エンドユーザーへレジストリを直接公開する要件が出た場合は別途設計が必要
- HarborのTrivy統合ほど脆弱性スキャンが標準化されていない（zotのスキャン連携は別途設定が必要）

### Risks
- Build ControllerのみがpushするクローズドなモデルはSBOM/脆弱性スキャンの実施タイミングを別途設計する必要がある（本ADRのスコープ外）
- 実際にpushするビルド実行Podではテナントのコードが動く（Kanikoは`RUN`とpushを同じコンテナで行う）。Decision 3で静的credentialに簡略化する場合でも、全リポジトリへ書ける資格情報を実行Podに渡すと、テナントが他テナントのイメージを上書きできる。Build単位でリポジトリを限定した短命な資格情報にするか、ビルドとpushを別コンテナに分ける（[application-execution-design.md](../design/application-execution-design.md) 10章）
- kubeletのpullはノードのネットワークから行われるが、テナントPodがPodネットワークからzotへ到達できると他テナントのイメージをpullできる。EnvironmentReconcilerのNetworkPolicyでテナントNamespaceからzotへのegressを塞ぐ

## Related

- [ADR-0073](0073-container-registry-as-independent-project-scoped-service-with-token-auth.md): Decision 2・3を置き換える（エンドユーザーへの直接公開、IAM連携のトークン認証）
- [ADR-0061](0061-storage-service-self-hosted-seaweedfs.md): blobストレージバックエンドとして利用するStorage Service
- [ADR-0063](0063-workload-identity-federation-consolidated-in-iam.md): 将来のpush/pull資格情報のWorkload Identity化
- [application-execution-design.md](../design/application-execution-design.md) §3.3: Build CRDの`imageRef`
- [container-registry-design.md](../design/container-registry-design.md): 2026-09-29に分離した独立設計書
