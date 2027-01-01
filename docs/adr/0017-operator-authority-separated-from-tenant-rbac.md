# ADR-0017: Platform Operator権限をTenant向けRBACから分離し、Web Consoleを2アプリに分割する

**Date**: 2026-09-04
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0016](0016-oss-public-cloud-positioning-web-console.md) は、Web ConsoleがPlatform Operator（minervaインスタンス自体の運用者）とTenant User（Project内の利用者）という2層の利用者を持つことを前提に、単一AppShell内でInstance scope/Project scopeのナビゲーションを将来分離できる構造にする、と決定した。この決定を実装レベルで詰める過程で、以下の3点が明らかになった。

1. **Operator権限をTenant向けRBAC（[iam-service-design.md](../design/iam-service-design.md) 4章のビットマスクRBAC）に統合しようとすると、既存の設計に複数の変更が連鎖する**。検討した案とその問題点:
   - `role_bindings.project_id`をNULL許容にして「Instance scope」を表現する案 → `roles.project_id`とcustom roleの整合性チェック（4章）、Groupのオーナー概念（5章、Projectリソース）など、`project_id NOT NULL`を前提にした既存の複数の不変条件に影響する
   - Instance scope専用の「システムProject」を1つ用意し、そこへのRoleBindingとしてOperator権限を表現する案 → スキーマ変更は避けられるが、`projects`テーブルに`is_system`相当の区別が必要になり、ブートストラップ処理も特殊化が必要になる
   - `permissions`カタログに`scope`列を追加し、instance系/project系のpermission_keyを分離する案 → 分離自体は可能だが、そもそも「OperatorがTenant向けの細かい権限管理（カスタムロール等)を必要としない」のであれば、この分離コスト自体が不要
2. **Operatorに要求される権限管理の粒度は、Tenant向けRBACほど細かくない**。IdP設定・クォータ/課金ポリシー・ノード/クラスタ容量といった少数のインスタンスレベル操作が対象であり、`permission_key`ベースのカスタムロール・ビットマスク合成のような仕組みは過剰
3. **単一AppShell内でのnav分離では、2つの利用者層のIA（情報設計）の違いを吸収しきれない**。Tenant向けはProjectスイッチャーを起点にした「Project配下」の木構造、Operator向けは「インスタンス全体」の木構造であり、根本的に別のツリー。加えてOperator操作の誤りはインスタンス全体に影響するため、公開範囲（ネットワーク到達性）を独立に制御したいという要求が単一SPAでは満たしにくい

これらを踏まえ、Operator権限とWeb Consoleの構成を見直す。

## Decision

1. **Platform Operator権限は、Tenant向けRBAC（`permission_key`/ビットマスク/RoleBinding）に一切統合しない。** 独立した粗粒度の仕組みとして、IAM Adminの既存DBに`platform_operators`テーブル（`user_id` + 単純なrole enum）を追加し、認可判定も`IamAuthzService.CheckPermission`を経由しない専用の関数（`IsPlatformOperator`）で行う。詳細は[iam-service-design.md](../design/iam-service-design.md) 10章
2. **OperatorがあるTenant Projectの操作に関与する必要がある場合（サポート対応等）は、既存のProject/RoleBinding機構をそのまま使う。** Operatorはアクセス申請を提出し、対象Projectの既存Owner等が承認することで、通常のRoleBindingが作成される。Operator向けの特別な認可経路は作らない
3. **Principal/Identityモデルは変更しない。** OperatorもTenant Userと同じ`users`テーブルの1行であり、新しいPrincipal型は導入しない
4. **Web Consoleは Tenant Console と Operator Console の2つの別デプロイ物に分割する。** デザインシステム・i18n基盤・Connect-RPC生成クライアント・認証/セッション処理は共有パッケージ（`web/packages/`配下）にまとめ、コードの重複は避ける
5. **デザインシステムの具体的な実装としてShadcn/uiを採用する。** [ADR-0016](0016-oss-public-cloud-positioning-web-console.md)で決めた「Radix UI primitives + Tailwind CSS」という決定自体は変更せず、その上に乗るスタイル済みコンポーネント層としてShadcn/ui（コピー型、npm依存ではなくソースを`packages/ui`にコピーして保持）を採用する

## Alternatives Considered

### 項目1: Operator権限のモデリング

#### Alternative 1a: Instance scope（`role_bindings.project_id`のNULL許容化）
- **Pros**: KubernetesのClusterRoleBinding、GCPのOrganization IAMと同種の「スコープが広いだけで同じ評価エンジン」というパターンに沿う
- **Cons**: `project_id NOT NULL`を前提にした既存の不変条件（4章のcustom role整合性チェック、5章のGroupオーナー概念）に広く影響する
- **Why not**: Operatorに求められる権限管理が粗粒度で足りるなら、このコストに見合うメリットがない

#### Alternative 1b: システムProject
- **Pros**: スキーマ変更なしで、既存のProject+RoleBinding+permission_keyの仕組みをそのまま使い回せる
- **Cons**: `projects`テーブルにシステムProjectを区別する仕組み（一覧表示からの除外等)とブートストラップ時の特殊処理が必要になる。また、`permissions`カタログにinstance系キーが混在すると、基本ロール（Owner/Editor/Viewer、9章の「全サービス横断」ルール）に自動的に取り込まれたり、Tenant向けのカスタムロール作成UIの選択肢に紛れ込んだりする懸念が残る
- **Why not**: Operator権限をRBACの外に出すと決めた時点で、この仕組み自体が丸ごと不要になった

#### Alternative 1c: `permissions.scope`列によるカタログ分離
- **Pros**: カタログを共有したまま、Tenant向けUI/基本ロールの自動集約から`instance`系キーを除外できる
- **Cons**: 1bと同様、Operator権限がRBACの外にあれば同じカタログを共有する必要自体がなくなる
- **Why not**: 1bと同じ理由

### 項目2: Web Consoleのアプリ分割

#### Alternative 2a: 単一AppShell内でInstance scope/Project scopeのナビゲーションを分ける（[ADR-0016](0016-oss-public-cloud-positioning-web-console.md)の当初決定）
- **Pros**: 認証フロー・デザインシステム・ビルド設定を1つに保てる
- **Cons**: 2つの利用者層のIAが根本的に異なり、単一のナビゲーションツリーに無理に収めると双方にとって「自分に関係ない枝」が常に視界に入る。Operator操作のブラスト半径がインスタンス全体に及ぶため、公開範囲を独立制御したいが、単一SPA・単一Ingressルートではやりにくい。Operator向けバックエンドの成熟度がTenant向けと大きく異なる（本ADR時点で未設計）ため、同一SPAに同居させると機能追加のたびに稼働中のTenant Console全体に手を入れるリスクが生じる
- **Why not**: 上記の理由により、2アプリに分割してデザインシステム等の共通部分だけ共有パッケージ化する方が、コスト（ビルド設定の二重化）に対してメリットが大きいと判断した

## Consequences

### Positive
- Operator権限の実装コストが大幅に小さくなる。Tenant向けRBACの既存スキーマ・チェックロジックへの変更が一切不要
- Operator専用のpermission_keyがTenant向けのカスタムロール作成UIや基本ロール（Owner/Editor/Viewer）に紛れ込む懸念が構造的になくなる（そもそも同じカタログを共有しないため）
- OperatorのTenant Projectへの関与が、対象Projectの既存Ownerによる明示的な承認を必須にする形になり、「クラウド事業者側が顧客データに勝手にアクセスしない」というパブリッククラウドの信頼モデルに沿う設計になる
- Tenant Console/Operator Consoleを独立にデプロイ・公開範囲制御・リリースできるようになる

### Negative
- 認可の仕組みがコードベース内に2系統（Tenant向けビットマスクRBAC、Operator向け単純フラグ）存在することになる
- フロントエンドのビルド設定・ルーティング設定・ブランディング注入の仕組みを2アプリ分用意するコストが増える(共有パッケージ化で一部緩和)
- 将来Operator権限を細分化したくなった場合（例: 課金閲覧のみ、ノード管理のみを分けたい)、フラットなenumモデルの拡張が必要になる。ただし現時点でその要求はなく、Tenant IAMから構造的に独立しているため後からの拡張コストは低いと判断している(YAGNI)

### Risks
- OperatorのTenant Projectへのアクセス申請/承認フローは本ADRでは方針のみを決定しており、データモデル・RPCの詳細設計は未着手（[iam-service-design.md](../design/iam-service-design.md) 10章で別途詰める）
- `platform_operators`の初期データ投入（最初のOperatorをどう作るか）はブートストラップ問題であり、通常のAPI経由のRBAC管理では解決できない。環境変数や初期seedジョブでの特別扱いが必要になる
