# ADR-0020: Project Service経由の初期Owner付与は、CheckPermissionを経由しないIAM Admin側の限定的バイパスで実現する

**Date**: 2026-09-07
**Status**: superseded by [ADR-0025](0025-trusted-system-service-role-binding-registry.md)
**Deciders**: lon9, Claude

## Context

[project-service-design.md](../design/project-service-design.md) 3章の通り、Project作成時には作成者に自動でOwnerロールのRoleBindingが付与される。この付与はProject Service自身がIAM Adminの`CreateRoleBinding`をサービス間呼び出しで叩くことで実現するが、この呼び出しには他のRBAC操作にはない特有の問題がある。

- 通常の`CheckPermission`は、呼び出し元Principalが対象`project_id`に対して`iam.rolebinding.create`を持つ既存の`RoleBinding`を持っていることを要求する
- しかし新規作成されたProjectの`project_id`には、この最初のOwner RoleBindingを付与する時点で**RoleBindingが1件も存在しない**。Project Service自身のServiceAccountを含め、いかなるPrincipalも当該`project_id`に対する権限を持ちようがない
- これは[iam-service-design.md](../design/iam-service-design.md) 10.5章のPlatform Operatorアクセス申請/承認フローとは異なる種類のchicken-and-eggである。10.5は「Projectは既に存在し、既存Ownerが承認できる」ケースだが、本件は「承認できる既存Ownerがそもそも存在しない」ケース
- `service_accounts`/`role_bindings`は`project_id NOT NULL`が前提（iam-service-design.md 5章）であり、[ADR-0017](0017-operator-authority-separated-from-tenant-rbac.md)がPlatform Operator権限のために検討して却下した「`project_id`のNULL許容化によるInstance scope」「システムProject」といった案は、今回もADR-0017と同じ理由（既存の不変条件への広範な影響）で採用しない

## Decision

`IamAdminService.CreateRoleBinding`に、通常の`CheckPermission`を経由しない限定的なブートストラップ特例を追加する。

- IAM Adminは設定（Platform Operatorの初期登録と同じ位置付け、iam-service-design.md 10.4章）で、Project Service自身のServiceAccountを`hydra_client_id`で信頼済みとして認識する
- `CreateRoleBinding`呼び出し時、呼び出し元principalがこの信頼済みServiceAccountであり、**かつ**対象`project_id`に既存の`role_bindings`が1件も存在しない場合に限り、`CheckPermission`を経由せず許可する
- この特例が適用されるのは「その`project_id`への最初の1件」のみ。付与後は当該`project_id`に対するRoleBindingが存在することになるため、以降の同`project_id`への書き込みは通常のRBAC（新しいOwnerが`iam.rolebinding.create`を持つ）に従う。恒久的な特権付与ではない
- 呼び出し失敗時の扱い（Project行の補償削除）は既存のproject-service-design.md 3章の方針をそのまま踏襲する

## Alternatives Considered

### Alternative 1: `role_bindings.project_id`のNULL許容化（Instance scope相当）
- **Pros**: Kubernetes ClusterRoleBinding相当の一般的なパターン
- **Cons**: ADR-0017が同じ理由で却下済み。custom roleの整合性チェック（iam-service-design.md 4章）やGroupのオーナー概念（5章）など、`project_id NOT NULL`前提の不変条件に広く影響する
- **Why not**: 今回のユースケースは「新規projectへの最初の1件」という極めて限定的な特例で足り、恒久的なInstance scope概念を導入するコストに見合わない

### Alternative 2: Platform Operatorのアクセス申請/承認フロー（10.5章）を流用
- **Pros**: 既存の仕組みをそのまま再利用でき、新しい特例コードパスが不要
- **Cons**: 承認には既存Ownerの操作が必要だが、新規Projectには承認できるOwnerが存在しない。フローの前提が成立しない
- **Why not**: 構造的に適用不可能

### Alternative 3: Hydra Admin APIと同様、独立したネットワーク制限付きリスナーを追加（iam-service-design.md 7章）
- **Pros**: アプリケーションレベルの認可判定を一切経由しない、最も明確な境界
- **Cons**: この1つのRPCのためだけにIAM Adminへ2つ目のリスナー/ポートを追加する必要があり、Traefikルーティング・NetworkPolicy設定も複数用意することになる
- **Why not**: 「信頼済みprincipal + 対象project_idにRoleBindingが0件」という条件は、既存のConnectハンドラ内のコード分岐だけで安全に表現できる。新しいリスナーを増やすほどの複雑さに見合わない

### Alternative 4: Project Service側でProject作成前にIAM Adminへ「project_id予約」APIを叩き、その予約に対してのみOwner付与を許可する2段階方式
- **Pros**: 「project_idが本当にProject Serviceが払い出したものか」をIAM側で検証できる
- **Cons**: 新しいAPI・新しい状態（予約テーブル）が増え、予約だけしてOwner付与されない「取り残された予約」の後始末という別のライフサイクル管理が必要になる
- **Why not**: 本ADRの特例条件（RoleBinding 0件）は`project_id`がULIDで推測困難なことと合わせて十分な安全性があり、2段階化のコストに見合わない（project-service-design.md 4章のULID運用を参照）

## Consequences

### Positive
- スキーマ変更（`project_id`のNULL許容化等）が一切不要。ADR-0017が守った不変条件をそのまま維持できる
- Project Service側の実装は素直な「Project行作成 → CreateRoleBinding呼び出し → 失敗時補償削除」のままでよい（project-service-design.md 3章から変更なし）
- 特例の適用範囲は「信頼済み1 ServiceAccount × 対象project_idにRoleBinding 0件」という狭い条件に限定されており、既存のRBAC評価ロジック本体には手を入れない

### Negative
- `CreateRoleBinding`のハンドラ内に、通常の`CheckPermission`パスとブートストラップ特例パスという2つの認可経路が存在することになる。コードレビュー・監査時にはこの分岐を明示的に把握しておく必要がある

### Risks
- Project ServiceのServiceAccount認証情報（client_secret）が漏洩した場合、攻撃者はRoleBindingが0件の任意の`project_id`文字列に対して自分をOwnerとして登録できてしまう。ただし`project_id`はULIDで推測困難なため、実質的には「攻撃者が特定のProject作成リクエストの`project_id`を知っており、かつそのOwner付与呼び出しが完了する前の狭いタイムウィンドウ」でしか悪用できない。ServiceAccount認証情報の漏洩は他のServiceAccountと同様、即座のローテーション対象のインシデントとして扱う（iam-service-design.md 7章のローテーション機構）
- ブートストラップ特例のコードは通常のRBACテストスイートではカバーされないため、実装時に専用のユニットテスト（信頼済みでないPrincipalからの呼び出しは拒否される、RoleBindingが既に存在するproject_idへの呼び出しは通常のCheckPermissionに従う、等）を追加する
