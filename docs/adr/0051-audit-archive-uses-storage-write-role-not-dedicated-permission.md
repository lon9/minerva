# ADR-0051: 監査ログのアーカイブ書き込みは、専用の権限キーを設けず、ストレージサービスの書き込み専用の事前定義ロールで認可する

**Date**: 2026-09-21
**Status**: accepted
**Deciders**: lon9, Claude
**Amends**: [ADR-0025](0025-trusted-system-service-role-binding-registry.md)のDecision 4・6（`audit.archive.write`という権限キーと`audit.archiver`ロールの部分のみ。信頼済みSAレジストリと`CreateTrustedRoleBinding`の決定は変えない）

## Context

[ADR-0025](0025-trusted-system-service-role-binding-registry.md)と[audit-log-design.md](../design/audit-log-design.md) 3.3節は、Audit Log Serviceがテナントのオブジェクトストレージへアーカイブを書き込むための権限として、`audit.archive.write`という権限キーを定義し、これだけを含む`audit.archiver`という事前定義ロールを、Audit Log Service自身に`CreateTrustedRoleBinding`で付与する設計にしていた。

この設計には、テナントが使わない権限が、テナントにも付与できる形で存在してしまう問題がある（2026-09-21に確認）。

- `IamAdminService.CreateRoleBinding`は、`role_binding.create`権限があれば、Project内の任意のロール（グローバルな事前定義ロールを含む）を任意のprincipalにバインドできる。`audit.archiver`もこれに含まれる
- `CustomRoleService.Create`は、カタログに登録された権限キーなら何でも受け付ける。`audit.archive.write`を含むカスタムロールを作れる
- 「基本ロールのティアに含めない」（3.3節）ことで防げるのは自動付与だけで、手動の付与は防げない

この問題を防ぐには、権限キーまたはロールに「テナント付与不可」の属性を持たせ、`CreateRoleBinding`・`CreateCustomRole`・`ListPermissions`などで参照させる方法がある。ただしRBACモデルとカタログ登録のスキーマに恒久的な複雑さが増える。

なお、プラットフォームのオブジェクトストレージサービスは未構築であり、ストレージ側の権限キーも未定義である。

## Decision

1. **`audit.archive.write`という権限キーと、`audit.archiver`という事前定義ロールを設けない**。Audit Log Serviceのアーカイブ書き込みは、ストレージサービスが定義する書き込み専用の事前定義ロールを、`CreateTrustedRoleBinding`で自分自身に付与して認可する
2. そのロールは、ストレージサービス側の`PredefinedRoleSpecs`として登録する。Audit Log Service専用ではなく、テナントも通常のロールとして使える形にする。「テナント付与不可」の属性は導入しない。テナントがバインドできても、自分のバケットへ書き込めるだけであり、権限の逸脱にはならない
3. ロールの権限は書き込みのみとし、削除・上書きの権限は含めない（[ADR-0044](0044-audit-log-storage-strategy.md) 方針2を維持する）。ストレージサービスは、書き込みと、削除・上書きを別の権限キーに分けて設計する
4. ロールに`audit.event.read`は含めない。アーカイブジョブはClickHouseから内部で直接読み出すため、IAMの認可を経由しない
5. アーカイブ書き込みの認可は、ストレージサービスが書き込みリクエストごとに行う。Audit Log Service側の書き込み前の自己`CheckPermission`（ADR-0025 Decision 6）は行わない

## Alternatives Considered

### Alternative 1: `audit.archive.write`と`audit.archiver`を維持し、テナント付与不可の属性を導入する
- **Pros**: 監査ログ専用の権限として意味が明確
- **Cons**: 権限キー・ロールの属性という、RBACモデルとカタログ登録スキーマの複雑さが恒久的に増える。`CreateRoleBinding`・`CreateCustomRole`・`ListPermissions`・Consoleのロール編集画面のすべてに、属性の判定を足す必要がある
- **Why not**: 複雑性が、今回の問題の大きさに見合わない

### Alternative 2: `audit.archive.write`を維持し、`audit.archiver`にストレージ書き込み権限も含める
- **Pros**: 既存の設計からの変更が小さい
- **Cons**: 2つの権限が重複する。かつ、テナントが付与できる状態のまま、ストレージ書き込み権限も含まれる。`audit.archive.write`は、Audit Log Service自身の自己ゲートにしかならず、意味がない
- **Why not**: 問題が残り、権限が重複する

## Consequences

### Positive
- RBACモデルに、属性を足さずに済む
- テナントが使わない権限が、カタログに存在しなくなる
- 認可がストレージサービス側の1箇所に集約される

### Negative
- ストレージサービスの設計（権限キーの分割、事前定義ロール）に依存する。アーカイブ層の実装は、ストレージサービスの構築後になる（もとから外部クレデンシャル保管方式の決定待ちでブロックされていた）
- テナントが、Audit Log Serviceに付与されたロールバインドを削除できる。ただし自分のバケットへの書き込みを止める操作であり、テナントの管轄である

### Risks
- ストレージサービスが、書き込みと、削除・上書きの権限を分けずに設計されると、Audit Log Serviceの権限が過大になる。ストレージサービスの設計時に、[ADR-0044](0044-audit-log-storage-strategy.md) 方針2を要件として確認する

## Related

- [ADR-0025](0025-trusted-system-service-role-binding-registry.md): `CreateTrustedRoleBinding`の決定。本ADRは付与するロールの中身のみを変える
- [ADR-0044](0044-audit-log-storage-strategy.md): アーカイブ層の方針。書き込みのみの権限とする方針を維持する
- [ADR-0061](0061-storage-service-self-hosted-seaweedfs.md): 本ADRが前提としていた「プラットフォームのオブジェクトストレージサービス」の設計（2026-09-28）。書き込み/削除・上書きの権限キー分離（Decision 3）はADR-0061 Decision 3で引き継いでいる。ストレージサービスは2026-10-01に実装済みで、`storage.data.writer`（`storage.data.write`のみ）が`PredefinedRoleSpecs`に登録されている。Decision 4・5は、`archive`サブコマンドの実装時に確認する。2026-10-03に`accepted`とした
- [audit-log-design.md](../design/audit-log-design.md) 3.3節
