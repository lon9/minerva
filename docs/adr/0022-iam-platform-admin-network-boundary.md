# ADR-0022: カタログ登録・ブートストラップ操作は、CheckPermissionを介さないネットワーク境界保護の別ポート/別protoに分離する

**Date**: 2026-09-08
**Status**: accepted
**Amended by**: [ADR-0049](0049-platform-status-via-access-token-claims.md)（ガードの**実装方式**をIAMへの問い合わせからaccess tokenのclaimに変更。本ADRの決定そのものは変わらない）
**Deciders**: lon9, Claude

## Context

`IamAdminService.RegisterPermission`/`RegisterPredefinedRole`（design doc 9章）はパーミッションカタログそのものを変更するグローバル・プロジェクト非スコープの操作だが、現状いかなる認可チェックも持たない。`docs/todo/iam-implementation-todo.md`はこれを意図的にスコープ外としており、「Tenant向けRBACよりもPlatform Operator権限（[ADR-0017](0017-operator-authority-separated-from-tenant-rbac.md)）に近い可能性があるため、別途の設計判断が必要」と明記していた。

この2 RPCを通常の`CheckPermission`（design doc 6章）で守ろうとすると構造的な問題にぶつかる。

- `CheckPermission`は`project_id`スコープの`RoleBinding`評価が前提だが、`role_bindings.project_id`は`NOT NULL`（`db/migrations/000009_create_role_bindings.up.sql`）であり、グローバルなカタログ操作を対応付けられる実在の`project_id`が存在しない
- 固定の「system project」的なsentinel `project_id`を導入してRoleBindingを付与する案は、[ADR-0017](0017-operator-authority-separated-from-tenant-rbac.md)がAlternative 1b「システムProject」として既に検討・却下した設計そのものである（`projects`テーブルへの`is_system`相当の区別、ブートストラップ特殊化、custom role整合性チェックへの影響という却下理由がそのまま当てはまる）。ADR-0017自体を覆さない限りこの経路は取れない

加えて、[ADR-0020](0020-project-service-owner-bootstrap-bypass.md)の`CreateRoleBinding`バイパス（信頼済みServiceAccountの`hydra_client_id`照合）を一般化してこの2 RPCに適用する案も検討したが、議論の過程で対象がさらに広がった。IAM Adminには`SeedIAMPermissions`/`BootstrapProjectServiceAccount`/`RotateProjectServiceAccountSecret`/`RehomeProjectServiceAccount`という、現状`cmd/iam-admin`のCLIフラグとしてのみ存在するブートストラップ操作が既に4つあり（`cmd/iam-admin/main.go`）、これらも将来のOperator Console（ADR-0017で計画済みの別Web Consoleアプリ）からUI経由で実行できるようにしたいという要求が生じた。CLIフラグの許可リストをアプリ層で6 RPC分積み上げるより、既にこのリポジトリで実装・テスト済みの前例——Hydra Admin APIを**アプリ層の認可ではなくK8s NetworkPolicyでIAM AdminのPodラベルからのみ到達可能に閉域化する**というパターン（design doc 7章、`deploy/helm/iam-network-policies`）——を、IAM Admin自身のこれらの操作にも裏返して適用する方が一貫性がある。

## Decision

IAM Adminに、通常の`IamAdminService`（Traefik経由で公開され、`CheckPermission`で保護される既存のTenant向けRPC群）とは別の、ネットワーク境界のみで保護される第2のサーフェスを追加する。

1. 新しいproto `proto/paas/iam/v1/iam_platform_admin.proto`に`IamPlatformAdminService`を定義し、以下を移す:
   - `RegisterPermission` / `RegisterPredefinedRole`
   - `SeedIAMPermissions` / `BootstrapProjectServiceAccount` / `RotateProjectServiceAccountSecret` / `RehomeProjectServiceAccount`（いずれも現状CLIフラグのみで到達可能な操作をRPC化）

   `ListPermissions`は既存の`IamAdminService`に残す — `/iam/roles`のカスタムロール編集画面（Tenant Console）が読み取り専用で依存しているため（`connect_catalog.go`のコメント参照）、公開サーフェスから外せない。

2. `cmd/iam-admin`は同一プロセス・同一Postgresプールのまま、`IamPlatformAdminService`用の第2の`http.Server`を新しい別ポート（新env var）で起動する。このリスナーはForwardAuth/`CheckPermission`に一切依存せず、既存のCLIフラグが呼んでいるのと同じGo関数（`admin.SeedIAMPermissions`等）を直接呼ぶ。ロジックの重複は発生しない — CLIフラグとRPCハンドラは同じ実装への2つの薄い入口になる。

3. `IamPlatformAdminService`の到達性は、K8s NetworkPolicyによるPod間通信の閉域化ではなく、**外部非公開のIngress/ルーティング境界**（内部ネットワーク・VPN経由でのみ到達可能で、公開Traefik routeには一切乗せない）で守る。理由は、将来のOperator Console（ADR-0017計画済み）がブラウザから直接このRPCを叩く構成にするため——Pod NetworkPolicyはPod間通信のみを識別対象にしており、クラスタ外のブラウザを許可リストに加えることができないため、Pod NetworkPolicy方式のままだと必ず中継用BFFが必要になる。Operator Console自体もこの同じ内部限定境界の内側に置くことで、Tenant Console同様BFFなしのSPAとして実装できる（[ADR-0015](0015-spa-token-storage-without-bff.md)と同じ構成、認証まわりの共有パッケージもそのまま再利用）。

   Operator Consoleは内部限定であってもログイン（`platform_operators`/design doc 10.3の`IsOperator`判定）を要求する。ネットワーク境界は「クラスタ外からの攻撃」を防ぐものであり、「内部ネットワークに到達できる人・システムなら誰でもOperatorとして信頼してよい」わけではない。特にminervaはOSS配布・セルフホスト前提（[ADR-0016](0016-oss-public-cloud-positioning-web-console.md)）であり、配布先ごとに「内部ネットワーク」の実態（数人の技術者だけか、社内VPN配下に多数の人がいるか）が異なるため、個人単位の説明責任（誰がブートストラップ操作をしたかの監査証跡）とネットワーク境界による多層防御の両方を、プロダクトのデフォルトとして残す。

4. `SeedIAMPermissions`と`BootstrapProjectServiceAccount`のリクエストメッセージは、Goのシグネチャをそのまま1:1でprotoフィールド化しない。両者は現在CLIフラグの時点で意図的にパラメータを持たない（`additionalReadPermissionKeys`/`additionalWritePermissionKeys`はサーバ側で`project.ReadPermissionKeys`/`project.WritePermissionKeys`をハードコードして渡しており、`homeProjectID`は冪等性のため固定プレースホルダでなければならない、`cmd/iam-admin/main.go`のコメント参照）。この2つのRPCは呼び出し元が値を指定できない「トリガー」形（空リクエスト）に留める。`RotateProjectServiceAccountSecret`/`RehomeProjectServiceAccount`は元々特定IDを指定する操作であり、そのままprotoフィールド化してよい（`RehomeProjectServiceAccount`のcolon区切り文字列はむしろ2フィールドに改善する）。

## Alternatives Considered

### Alternative 1: 信頼済みServiceAccountの許可リスト（ADR-0020型バイパスの一般化）
- **Pros**: 新しいリスナー/デプロイ構成が不要。`CreateRoleBinding`の既存バイパスと全く同じ`hydra_client_id`照合パターンを再利用できる
- **Cons**: 対象が2 RPCから6 RPC（カタログ2つ＋ブートストラップ4つ）に広がった時点で、アプリ層の許可リストと識別ロジックをその数だけ積み上げることになる。しかも保護はあくまで「プロセス内の文字列比較」であり、実際のネットワーク境界ではない — ルーティング設定のミスや、将来のリファクタでこのチェック呼び出し自体を書き忘れれば、保護が丸ごと消える
- **Why not**: 対象がブートストラップ操作まで広がった結果、既にこのリポジトリで実績のあるネットワーク境界パターン（Hydra Admin API）の方が、コストと一貫性の両面で見合う

### Alternative 2: System Projectのsentinelを導入し、通常のRoleBinding/CheckPermissionで統一する
- **Pros**: 認可経路が1本化される。第2のリスナーが不要
- **Cons**: [ADR-0017](0017-operator-authority-separated-from-tenant-rbac.md)がAlternative 1bとして既に却下した設計（`role_bindings.project_id NOT NULL`前提の不変条件への影響、`is_system`区別、ブートストラップ特殊化）をそのまま再導入することになる
- **Why not**: ADR-0017自体を覆す（supersede）規模の変更であり、本件の問題規模に見合わない

### Alternative 3: Platform Admin用に完全に別のバイナリ/デプロイ物を用意する
- **Pros**: プロセス/メモリ空間レベルでの分離が最も強い。IAM Adminの通常サーフェスが侵害されても影響しない
- **Cons**: Postgres接続・リポジトリ層のwiring・Dockerイメージ・デプロイ設定をもう1セット重複させる必要がある。対象操作はいずれも低頻度・デプロイ時限定で、独立スケーリングの必要性がない
- **Why not**: 現時点のリスクとコストの釣り合いが取れない。将来IAM Adminのblast radiusが具体的な懸念になった時点で再検討する

### Alternative 4: K8s NetworkPolicy（Pod間通信）でIamPlatformAdminServiceを閉域化する
- **Pros**: Hydra Admin API向けの既存パターン（`deploy/helm/iam-network-policies`）をそのまま再利用でき、新しい種類の境界設定を増やさない
- **Cons**: NetworkPolicyはPod間通信のみを識別対象にしており、クラスタ外のブラウザ（Operator Console）を許可リストに加えられない。Operator ConsoleがこのRPCを叩くには中継用のBFFが必須になり、Tenant Console（[ADR-0015](0015-spa-token-storage-without-bff.md)）とは異なるアーキテクチャをOperator Consoleに強いることになる
- **Why not**: Operator Console側の実装コストが増える上、BFFという新規コンポーネントの運用コストも発生する。外部非公開Ingressで統一する方がOperator ConsoleをBFFなしSPAのまま保てる

### Alternative 5: ネットワーク境界のみで守り、Operator Consoleのログインを省略する
- **Pros**: OAuthクライアント登録・ログインUI・`platform_operators`判定が一切不要になり、実装がさらに軽量になる
- **Cons**: 「誰がこのブートストラップ操作をしたか」という監査証跡が失われる。防御層がネットワーク境界1つだけになり、Ingress/ルーティング設定のミスが即座に特権操作の無認可到達につながる（多層防御の喪失）。minervaはOSS配布・セルフホスト前提（[ADR-0016](0016-oss-public-cloud-positioning-web-console.md)）であり、配布先の「内部ネットワーク」の信頼度はまちまちなため、プロダクトのデフォルトとしては個人単位の説明責任を残す方が安全側に倒せる
- **Why not**: ネットワーク境界の見直し（Alternative 4→採用案への変更）によりログインを残してもBFFという追加コストが発生しなくなったため、監査性を捨ててまでログインを省略するメリットが小さい

## Consequences

### Positive
- `RegisterPermission`/`RegisterPredefinedRole`の「認可チェックが一切ない」という既知のギャップを、CheckPermissionでも新しいアプリ層バイパスでもなく、ネットワーク境界＋個人ログインの多層防御で解消できる
- ADR-0017が計画済みのOperator Consoleが、`kubectl exec`なしにブートストラップ操作（ServiceAccount発行・シークレットローテーション・rehome・permission seed）をUIから実行でき、しかも[ADR-0015](0015-spa-token-storage-without-bff.md)と同じBFFなしSPA構成のまま実装できる（新規サーバサイドコンポーネントの追加が不要）
- Tenant向け`CheckPermission`の`project_id`スコープモデルには一切手を入れない。ADR-0017が確定させた不変条件を再検討する必要がない
- 誰がブートストラップ操作を行ったかの監査証跡（`platform_operators`ベースの個人ログイン）が残る

### Negative
- 同一プロセス内に2つのリスナーが存在することになり、`IamPlatformAdminService`側の保護はIngress/ルーティング設定の正しさに依存する（Hydra Admin APIが既に受容している前例と同じリスク水準だが、対象はK8s NetworkPolicyではなく外部非公開Ingressに変わる）
- `cmd/iam-admin`のwiringコードと、Operator Console用のHydra OAuthクライアント登録・ログインUIがもう1セット増える。ただしログイン機構自体はTenant Consoleの共有パッケージを再利用するため、実装コストの増分は小さい

### Risks
- Ingress/ルーティング設定が誤って公開Traefik routeに`IamPlatformAdminService`を乗せてしまうと、この特権サーフェス全体が露出する。Hydra Admin API向けの既存テスト（`deploy/helm/iam-network-policies/policy_test.go`）と同種の「意図しない公開」を検知するテストを、この新しいIngress設定にも追加して緩和する
- ネットワーク境界のみに頼らず個人ログインを残す設計にした前提が崩れる（例: 将来誰かが「内部到達可能なら十分」としてログインチェックを外してしまう）と、Alternative 5で却下した監査性喪失のリスクが再発する。ログイン必須である理由をproto/実装コード側のコメントにも残す
- `SeedIAMPermissions`/`BootstrapProjectServiceAccount`のRPCリクエストに将来誰かが「他の2つと揃えて」identifying parameterを追加してしまうと、この2つが依拠している冪等性/権限セットの不変条件が静かに壊れる。ADRの記述だけでなく、proto定義自体のコメントにもこの制約を明記する

## Addendum (2026-10-03)

本番での`internal` entryPointの実現方式（1つのTraefikに持たせて公開Serviceに載せない、内部ホスト名はクラスタ内DNS、NetworkPolicyで到達元を制限）は[ADR-0096](0096-traefik-internal-entrypoint-single-instance-and-cluster-dns-operator-hosts.md)で決めた。
