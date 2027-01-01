# ADR-0030: プロジェクト単位のサービス有効化/無効化と、有効化時の自己申告的RoleBinding付与

**Date**: 2026-09-10
**Status**: accepted
**Deciders**: lon9, Claude

## Context

Google CloudのAPI有効化に相当する、プロジェクトごとにサービスを有効化/無効化する概念が存在しない。ユーザーは、有効化のタイミングで対象サービスのTrusted Service AccountへProject内の適切なRoleBindingが付与されることを求めている。

## Decision

1. Project Serviceに`project_service_enablements(project_id, service_name, enabled_at, enabled_by)`テーブルと`EnableService`/`DisableService`/`ListEnabledServices` RPCを追加する。
2. `ServiceOperatorService`(ADR-0029)に`OnProjectServiceEnabled(project_id)`を追加する。`EnableService`は (1) enablementレコードをinsert (2) IAMの`GetTrustedSystemServiceByName`で対象サービスの`operator_endpoint`を解決 (3) 対象サービスの`OnProjectServiceEnabled(project_id)`を直接呼ぶ (4) 失敗したら(1)を補償削除する——`project_service.go`のCreateProject/OwnerRoleGranterと同じ「直後実行・失敗時ロールバック」パターン。
3. **対象サービス自身が**、`OnProjectServiceEnabled`ハンドラの中で(`pkg/opguard`でCallerがTrusted System Serviceであることを確認した上で)自分のTrusted ServiceAccountのために`CreateTrustedRoleBinding(project_id, principal=自分自身, role_id=自分が処理に必要な固定ロール)`を呼ぶ。IAM側やProject Service側に「どのサービスにどのロールを渡すか」を集中管理するカタログは持たない——ADR-0025が元々想定していた「対象サービス自身が能動的に取得しに行く」形に忠実。
4. `DisableService`は`project_service_enablements`行を削除するだけで、付与済みRoleBindingは**自動剥奪しない**(ユーザー確認済み。Google Cloud自身もAPI無効化時にIAMバインディングを遡及削除しない)。`OnProjectServiceEnabled`に対応する無効化フックは作らない(YAGNI、剥奪しない設計と整合)。

## Alternatives Considered

### Alternative 1: IAM側に「サービス→デフォルトロール」の集中カタログを持たせ、Project ServiceがそのロールをまとめてCreateTrustedRoleBindingする
- **Pros**: 有効化されるサービス自身が`OnProjectServiceEnabled`を実装しなくて済む
- **Cons**: ADR-0025の「対象サービス自身が能動的に取得しに行く」設計思想と逆行し、Project Serviceが他サービスの権限要件を代理で知る必要が生まれる
- **Why not**: ユーザーとの合意により、対象サービス自身が自己申告する設計を採用

## Consequences

### Positive
- プロジェクトのサービス有効化が、Google Cloudと同様の「有効化するだけで必要な権限が自動的に整う」体験になる
- 有効化可能なサービスが増えても、Project Service・IAM側のコードは変更不要(新サービスは自分の`OnProjectServiceEnabled`実装を持つだけでよい)

### Negative
- 本リポジトリには現時点でIAM/Project Service以外の実サービスが存在しないため、`OnProjectServiceEnabled`の実装例・エンドツーエンド手動検証は将来サービス追加時まで持ち越しになる(fakeを使った単体テストのみ)

### Risks
- 無効化時にRoleBindingが残り続けるため、運用上「無効化したのに権限が残っている」と誤解される可能性がある。Operator Console/ドキュメントでの明示が必要

## Related

ADR-0025(信頼済みSAレジストリ)の自己申告パターンをそのまま踏襲する。ADR-0029の`ServiceOperatorService`/`pkg/opguard`に依存する。
