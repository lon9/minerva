# ADR-0066: Storage ServiceはSeaweedFSのSTSへ自身の資格情報でAssumeRoleし、AssumeRoleWithWebIdentityは使わない

**Date**: 2026-09-28
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0063](0063-workload-identity-federation-consolidated-in-iam.md)は、`GetStorageCredentials`がSeaweedFSのSTSを呼ぶ際に「呼び出し元のMinerva access tokenをそのままSeaweedFSに渡すのか、Storage Service自身の資格情報でAssumeRoleするのか」を実装前に決める未確定事項として残していた。

調査の結果、SeaweedFSはAWS IRSA/GCP Workload Identityと同型の`AssumeRoleWithWebIdentity`をネイティブ実装しており、K8sワークロード向けの即時利用を想定した機能であることを確認した。一方で、`AssumeRoleWithWebIdentity`が発行する一時資格情報（セッショントークン）をAWS SDKのSignature V4検証フローが正しく扱えない（`X-Amz-Security-Token`ヘッダの扱いに起因）既知の不具合が報告されている（seaweedfs/seaweedfs#7941）。

加えて、`AssumeRoleWithWebIdentity`を使う場合、SeaweedFS自身がMinerva/K8sのOIDCトークンを検証できるよう、HydraまたはK8s APIサーバーのissuerをSeaweedFS側に信頼させる設定が必要になる。これは[ADR-0063](0063-workload-identity-federation-consolidated-in-iam.md)が「ブローカー方式でMinerva IAMを唯一の許可判断点にする」として避けようとした、検証経路の複数化と同種の問題を持ち込む。

## Decision

**Storage Serviceは自身のSeaweedFS管理者/STS資格情報（長命、Storage Serviceプロセスのみが保持しローテーション対象）を持ち、`GetStorageCredentials`の呼び出し元が提示したMinerva access tokenでのCheckPermissionをStorage Service自身が行った後、SeaweedFSの通常の`AssumeRole`（WebIdentityではない）をこの管理者資格情報で呼び出す。** 発行する一時資格情報には、リクエストされたBucket（同一Project内、[ADR-0072](0072-bucket-as-independent-project-scoped-crd-decoupled-from-environment.md)）と許可された操作（read/write/delete）に限定したセッションポリシーを付与する。SeaweedFSはMinerva/K8sのトークン形式を一切認識しない。

## Alternatives Considered

### Alternative 1: `AssumeRoleWithWebIdentity`で呼び出し元のMinerva access tokenを直接SeaweedFSに渡す
- **Pros**: SeaweedFS自身がトークンを検証するため、Storage Service側の実装が薄くなるように見える
- **Cons**: 既知のAWS SDK SigV4互換性バグがある。SeaweedFSがHydra/K8s issuerを信頼する設定が別途必要になり、トークン検証経路がStorage Service（CheckPermission）とSeaweedFS（OIDC検証）の2箇所に分かれる
- **Why not**: [ADR-0063](0063-workload-identity-federation-consolidated-in-iam.md)が一貫して避けている「検証経路の複数化」をここでも避ける。既知の互換性バグも踏まない

### Alternative 2: Storage Service自身がSTSを介さずテナントごとの静的S3資格情報を発行・管理する
- **Pros**: STSの呼び出し方式を検討する必要がなくなる
- **Cons**: 静的資格情報は失効・ローテーションを手動管理する必要があり、[ADR-0063](0063-workload-identity-federation-consolidated-in-iam.md)が避けようとした「長命secretがワークロードに残る」問題を再発させる
- **Why not**: SeaweedFSが標準のSTS（一時資格情報・セッションポリシー）を提供している以上、それを使わない理由がない

## Consequences

### Positive
- トークン検証経路がStorage Service + Hydra（`pkg/authz`のCheckPermission経路）の1つに保たれる
- 既知の`AssumeRoleWithWebIdentity`互換性バグを回避できる
- SeaweedFS側にMinerva/K8s issuerの信頼設定を追加する必要がなく、SeaweedFSの設定をStorage Serviceの実装に閉じ込められる

### Negative
- Storage Serviceが「SeaweedFSの管理者資格情報」という新しい機微情報を保持する。ローテーション運用（プロセス起動時の読み込み、定期更新）が必要

### Risks
- セッションポリシーの生成ロジックにバグがあると、他テナントのバケットや許可外の操作（read権限しかないのにwriteを許可する等）にアクセスできてしまう。これはテナント分離の境界であるため、TDDで網羅する（他テナントのバケット・許可外の操作が拒否されるケースを含む）

## Related

- [ADR-0061](0061-storage-service-self-hosted-seaweedfs.md): Storage Serviceの採用元
- [ADR-0063](0063-workload-identity-federation-consolidated-in-iam.md): 本ADRが解決する未確定事項の出所、ブローカー方式の全体設計
- [ADR-0065](0065-bucket-creation-owned-by-environment-reconciler-versioning-for-overwrite-protection.md): セッションポリシーが対象とするバケット・操作境界
