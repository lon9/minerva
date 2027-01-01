# ADR-0003: CRDベースの状態管理を正とする

**Date**: 2026-09-04
**Status**: accepted
**Deciders**: lon9

## Context

コントロールプレーンがApplication/Build/Release等のリソースの「望ましい状態」をどこに保持するかを決める必要があった。Kubernetesをデータプレーンとして採用しているため、K8s自体（etcd）を正とするか、独自DBを正としてK8sへは都度マニフェストをpushする命令的な方式にするかの選択肢があった。

## Decision

Application/Build/Release等はCRD（Custom Resource Definition）として定義し、K8s自体を状態のソースオブトゥルースにする（Crossplane/Knative方式）。ただしIAM（ユーザー/組織/認証情報）、課金・利用量の時系列データ、大量の監査ログはCRDに向かないため、Postgres等の別ストアで管理する。

## Alternatives Considered

### Alternative 1: 独自DB（Postgres）を正とする（案A）
- **Pros**: コントロールプレーンがメタデータを一元管理できる
- **Cons**: reconcile・watch・RBAC・楽観的並行制御を自前で実装する必要がある。K8sへは都度マニフェストをpushする命令的な方式になる
- **Why not**: 望ましい状態の保持だけのために別DBを運用する必要がなく、「Kubernetes上に構築」という前提決定（[ADR-0001](0001-go-as-control-plane-language.md)関連）と自然に整合しない

## Consequences

### Positive
- reconcile・watch・RBAC・楽観的並行制御をK8sの仕組みにそのまま乗せられる
- Knative, Crossplane, Cloud Foundry Korifi, Porter など実績のあるパターンに追従できる
- 望ましい状態の保持だけのために別DBを運用する必要がない

### Negative
- IAM/課金/監査等、CRDに向かないドメインは別ストア（Postgres・ログ基盤）を並行して運用する必要があり、状態管理が単一化されない

### Risks
- CRDとetcdの規模限界（大量リソース・大量watch）に将来直面する可能性がある。単一〜少数のK8sクラスタを前提とした軽量構成である現状は許容範囲内という前提に立っている。実行基盤の規模（10万Project）は1クラスタでは賄えないため、[ADR-0097](./0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)でワークロードクラスタを複数持つことにした（本ADRの方針は維持する）

## 更新（2026-11-20、DES-13。DOC-03）

「Databaseの台帳をPlatform側に残す」などの、CRDを正とする原則への例外は作らない。ワークロードクラスタ喪失からの復旧は、etcdスナップショットで同じクラスタを戻す方法に限る（[ADR-0140](0140-workload-cluster-loss-recovers-only-by-restoring-the-same-cluster.md)、バックアップの保存先とRPO/RTOは[ADR-0137](0137-per-store-rpo-rto-and-backup-destinations.md)）。
