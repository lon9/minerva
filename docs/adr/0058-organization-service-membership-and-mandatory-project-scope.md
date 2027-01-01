# ADR-0058: Organization Serviceの認可モデルは自己完結型メンバーシップとし、ProjectはOrganizationへの所属を必須とする

**Date**: 2026-09-24
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0021](0021-organization-as-separate-service.md)は、Organization階層をProject Serviceに統合せず独立したOrganization Serviceとして実装することを決定したが、その認可モデル・Project Serviceとの結合方式は「Phase5でOrganization Service自体の設計に着手する際に改めて行う」として意図的に先送りされていた（YAGNI）。本ADRはこの先送りされた決定を行う。

設計にあたり2点を調査・確認した:

1. IAMのRBAC（`role_bindings`テーブル・`pkg/rbac`のGo型・`iam_authz.proto`のRPCリクエスト）は、DBカラム・構造体フィールド・proto定義のすべてで`project_id`が決め打ちになっており、`resource_type`+`resource_id`のような汎用スコープの概念は存在しない。ORGANIZATIONスコープをIAMに追加するのは値を差し替えるだけでは済まず、IAM本体のスキーマ・proto・キャッシュキーに実質的な変更が必要になる
2. 現状の`services/project.Server.ListProjects`（[project-service-design.md](../design/project-service-design.md) 5章/8章で「Phase1の意図的なYAGNI」と明記されている）は呼び出し元による絞り込みを一切行わず、認証済みユーザーであれば誰でも全Projectを閲覧できる。プロダクトとして「自分の所属するOrganizationのProjectのみ見える」ようにすべきという要件が今回示され、かつ本プラットフォームはまだリリース前で既存データの後方互換を考慮する必要がない

## Decision

1. **Organization自体の認可はIAMのRBACスコープを拡張せず、Organization Service自身が持つ軽量な`organization_members`テーブル（`role`は`owner`/`member`の2値）で完結させる**。Organization Service自身のRPC（作成・メンバー管理・一覧取得）はIAM Authzの`CheckPermission`を一切呼ばない。根拠は[ADR-0021](0021-organization-as-separate-service.md)のAlternative 2が「Organizationは認可の話ではなく請求・組織構造の話である」として既にIAM統合を却下していること、および上記調査1の通りIAM側に汎用スコープを追加するコストが高いことの両方
2. **階層はフラットのみ**とする。Organization配下にさらにサブOrganizationを持つ多段階層は作らない
3. **Projectは必ず1つのOrganizationに属する（必須の1対1）**。この関係はOrganization Service側に別テーブルを持たず、Project Service自身の`projects`テーブルに`organization_id TEXT NOT NULL`列を追加する形で表現する（FKなし、文字列参照のみ。[ADR-0021](0021-organization-as-separate-service.md)の「`project_id`という文字列のみで結合する」方針を踏襲）。リリース前で既存データがないため、nullable化や移行用デフォルト値は不要
4. **`CreateProject`は`organization_id`を必須パラメータとして受け取り**、Project ServiceはOrganization Service内部限定RPC（後述）で呼び出し元が当該Organizationのメンバーであることを確認してから作成する
5. **`ListProjects`は呼び出し元principalが所属するOrganizationのProjectのみを返す**よう変更する。Project ServiceはOrganization Serviceに「このprincipalが所属するorganization_id一覧」を問い合わせ、`WHERE organization_id IN (...)`で絞り込む。これにより現状の「全件無条件返却」というYAGNI方針を解消する
6. **Organization⇔Project間の確認RPCは、`OrganizationPlatformAdminService`という内部限定サービスに置く**（[ADR-0057](0057-internal-project-core-service-enablement.md)の`ProjectPlatformAdminService`、[ADR-0031](0031-grant-project-admin-role-rpc.md)の`IamPlatformAdminService.GrantProjectAdminRole`と同じ「信頼済みシステムサービス専用RPCは公開サービスと別サービス/別リスナーに分離する」パターン）。ガードは既存の`requireTrustedSystemService`相当（[ADR-0049](0049-platform-status-via-access-token-claims.md)のaccess token claimベースの`Caller`判定）を再利用する。Project Service自身がこのRPCの呼び出し元となる
7. **`DeleteOrganization`はv1では実装しない**。所属Projectが残っている状態でOrganizationを削除できてしまう整合性問題（Organization Serviceは「どのProjectが自分に属するか」を持たないため、削除前チェックにはProject Serviceへの逆方向のサービス間呼び出しが必要になる）を避けるため、YAGNIとして先送りする
8. **内部用Project（[ADR-0057](0057-internal-project-core-service-enablement.md)のCoreServiceEnablement対象、固定ID）は、dev-bootstrap時に自動生成する専用の「プラットフォームOrganization」に割り当てる**。これによりOrganization必須化後も内部用Projectの`organization_id`が欠けることはない

## Alternatives Considered

### Alternative 1: Organization membershipもIAMのRoleBindingとしてモデル化する（IAMにORGANIZATIONスコープを追加）
- **Pros**: 既存のRBAC/permission_key/tierの仕組み（[ADR-0029](0029-permission-tier-and-pull-based-catalog-registration.md)）をそのまま再利用でき、認可ロジックの実装箇所が1つに集約される
- **Cons**: `role_bindings`テーブル・`pkg/rbac`のGo型・`iam_authz.proto`のリクエストメッセージすべてに`project_id`と並ぶ新しいスコープ軸を持たせる必要があり、L1/L2キャッシュキー（`pkg/rbac`のキャッシュ設計）にも影響する。[ADR-0021](0021-organization-as-separate-service.md)がOrganizationをIAMのスコープに含めない理由として述べた「Organizationは認可の話ではなく請求・組織構造の話」という整理とも矛盾する
- **Why not**: ADR-0021の既存方針と矛盾する上、IAM本体への影響範囲が広く、Organization membership自体はowner/memberの2値で十分表現できるため実装コストに見合わない

### Alternative 2: Projectは任意でOrganizationに所属する（現状のフラットなProjectも許容）
- **Pros**: 既存の`project-service-design.md`の設計にほぼ手を入れずに済む。Organizationに入れたくない小規模利用者を後方互換的にサポートできる
- **Cons**: 「自分の所属するOrganizationのProjectのみ見える」という今回示された可視性要件を満たせない。Organizationに属さないProjectをどう扱うか（誰に見せるか）という別軸のルールが必要になり、可視性モデルが「Organization所属時はOrganizationベース、未所属時はRoleBindingベース」の2種類に分かれて複雑化する
- **Why not**: リリース前で後方互換を考慮する必要がないと確認できたため、複雑化を避けて必須所属モデルに統一する方が単純（KISS）

### Alternative 3: Organization⇔Projectの関係をOrganization Service側の中間テーブル（多対多）として持つ
- **Pros**: 将来1つのProjectを複数Organizationに所属させる（例: 複数チームで共同利用）ケースに対応しやすい
- **Cons**: 現時点でその要件は存在しない（YAGNI）。中間テーブルを持つと、Organization Serviceが「Projectが実在するか」を検証する責務まで持ちかねず、[ADR-0021](0021-organization-as-separate-service.md)が避けようとした「Project Serviceとの密結合」を招く
- **Why not**: 必須の1対1で要件を満たせる以上、多対多の複雑さを先取りする理由がない。将来必要になれば別ADRで拡張する

## Consequences

### Positive
- Organization Serviceの認可ロジックが完全に自己完結し、IAMへの依存が発生しない（Organization Service自体はIAM Authzのクライアントを持たない）
- `ListProjects`の「全件無条件返却」という既知のYAGNIギャップ（[project-service-design.md](../design/project-service-design.md) 8章）が解消される
- 副次的な効果として、[ADR-0025](0025-trusted-system-service-role-binding-registry.md)の2026-09-22追記が指摘した「内部用Projectが固定ID・固定名のまま全テナントに露出している」既知のギャップも、内部用Projectをプラットフォーム専用Organizationに割り当てることで自然に解消される見込み（一般テナントはそのOrganizationのメンバーではないため）。ただしこれはProject Service側の実装（Phase5、本ADRの範囲外）が完了して初めて実現する
- Organization⇔Projectの関係をProject Service側の1列で表現するため、Organization Serviceは他サービスの存在（Projectの実在性）を検証する責務を持たずに済む

### Negative
- `CreateProject`/`ListProjects`がOrganization Serviceへの同期呼び出しを新たに必要とし、Project Serviceのこれら2つのRPCがOrganization Serviceの可用性に依存するようになる（IAM Authzへの依存が既に同種のリスクとして許容されているため、性質は同じ）
- `DeleteOrganization`を持たないため、作成したOrganizationは（v1の間は）削除できない。運用上不要になったOrganizationが残り続ける

### Risks
- Organization Serviceが停止すると`CreateProject`/`ListProjects`の両方が失敗する。IAM Authzと同様にfail-closedとするか、`ListProjects`のみ縮退運用（空リストを返す等）を許すかは実装時に改めて検討する（[organization-service-design.md](../design/organization-service-design.md) 8章の未確定事項）
- `organization_id`が必須のNOT NULL列になるため、Organization Service側のバグでOrganization一覧取得が失敗すると、Web Console等のUI側でProject作成フロー自体がブロックされる可能性がある

## Related

このADRは[ADR-0021](0021-organization-as-separate-service.md)が先送りした「Organization Service自体の詳細設計」を行うものであり、ADR-0021の「独立したサービスとして実装する」という決定自体は変更しない。

## 2026-09-25 追記: Phase 5実装時の確定事項

Risksで先送りしていた2点を、Phase 5（Project Service側の`organization_id`統合）着手にあたって確定する。

1. **フェイルモードはfail-closedとする**（[ADR-0012](0012-fail-closed-authz-with-node-agent-fallback.md)と同じ判断）。`CreateProject`の`OrganizationPlatformAdminService.CheckMembership`呼び出し、`ListProjects`の`ListOrganizationIDsForPrincipal`呼び出しのいずれも、エラー時は呼び出し元にエラーを返す（`ListProjects`を空リストとして縮退させることはしない）。理由はIAM Authzの既存判断と同じ2点: (a) `CheckMembership`は認可判定そのものであり、判定不能を「許可」として扱うのは受け入れられない、(b) `ListProjects`を空リストで縮退させると「Projectが0件である」という偽の状態をUIに示すことになり、Organization Service障害という事実を隠してしまう。明示的なエラー（`UNAVAILABLE`/`Internal`相当）の方が、縮退した誤った成功より安全側に倒れる
2. **内部用Project（`services/project.InternalProjectID`、固定ID`00000000-0000-0000-0000-000000000000`）の`organization_id`には、予約済み固定UUID`00000000-0000-0000-0000-000000000001`（「プラットフォームOrganization」）を割り当てる**。Decision 8の「dev-bootstrap時に自動生成する専用のプラットフォームOrganizationに割り当てる」は`scripts/dev-bootstrap.sh`側のCLIサポート（Phase 6の`minerva organizations`サブコマンド）が無ければ実行できないため（[organization-service-implementation-todo.md](../todo/organization-service-implementation-todo.md) Phase 4の既知のギャップ）、Phase 5のマイグレーション時点ではOrganization Service側に対応する`organizations`行がまだ実在しない。これは実害がない: `CheckMembership`/`ListOrganizationIDsForPrincipal`は`CreateProject`/`ListProjects`の呼び出し時にのみ呼ばれ、内部用Projectは`CreateProject`を経由せずマイグレーションで直接シードされる行であるため、参照先の`organizations`行の実在性を検証する経路が存在しない（Decision 6の「Organization ServiceはProjectの実在性を検証しない」の対称）。Phase 6で実際に「プラットフォームOrganization」を作成する際は、このID空間を再利用しない新規IDではなく、この固定UUIDそのものを使って作成する
   - 副次的な効果として、内部用Projectはこの固定`organization_id`を持つが、一般テナントはこの「プラットフォームOrganization」のメンバーではない（Phase 6完了前はメンバーが誰もいない）ため、`ListProjects`のOrganizationベースの絞り込みにより内部用Projectは通常のテナントの一覧結果には現れなくなる。これは[ADR-0025](0025-trusted-system-service-role-binding-registry.md)の2026-09-22追記が指摘した「内部用Projectが固定ID・固定名のまま全テナントに露出している」既知のギャップを実質的に解消する（Consequencesで見込みとして述べていた効果が、この固定ID採用によりPhase 6を待たずに実現する）

## 2026-09-25 追記: 「プラットフォームOrganization」自体の作成とブートストラップOperatorのメンバー登録

上記追記2件目が残していた2つの未着手項目([organization-service-implementation-todo.md](../todo/organization-service-implementation-todo.md) Phase 6の既知のギャップ)を解消する。着手前の想定は「IAMにemail→principal_id lookup RPC（`GetUserByEmail`相当）が無いためCLIから解決できない」というものだったが、調査の結果この前提が誤りだったことが判明した:

- `IamAdminService.ListUsers`/`GetUser`は元々認可チェックを一切持たない読み取り専用の公開RPCであり（[iam-service-design.md](../design/iam-service-design.md) 10.4章がGrantOperatorの検索手段として既に前提にしている設計）、email→principal_id解決自体はCLI（`minerva iam users list --output json`をemailでフィルタ）で既に可能だった
- しかし本当のブロッカーはそこではなく、Organization Serviceの自己完結型メンバーシップモデル（Decision 1）が生む鶏と卵問題だった: 新規シードされた「プラットフォームOrganization」にはメンバーが1人もいないため、公開`AddMember`RPC（呼び出し元が既にownerであることを要求する）ではブートストラップ不可能。加えて`CreateOrganization`は呼び出し元IDを受け付けない（サーバー側で`gen_random_uuid()`）ため、予約済み固定UUIDでの作成もRPC経由ではできない

採用した設計（実装コミット: `docs/organization-service-design`ブランチ、2026-09-25):

1. **「プラットフォームOrganization」（固定UUID`00000000-0000-0000-0000-000000000001`、`services/organization.PlatformOrganizationID`）はマイグレーションでシードする**（`db/organization/migrations/000003_seed_platform_organization`）。内部用Projectを`db/project/migrations/000003_seed_internal_project`でシードしたのと同じパターンで、RPC経由の作成を経由しない
2. **`OrganizationPlatformAdminService`に`EnsurePlatformOrganizationMembership(principal_id)`を新設**（ADR-0031の`GrantProjectAdminRole`が確立した「organization_idを呼び出し元から受け取らず、この1用途に絞った narrow RPCにする」方針を踏襲）。`MemberRepository.EnsureMember`（`AddMember`と異なり呼び出し元がownerである前提を課さない、blind idempotent upsert）を呼び、固定のプラットフォームOrganizationにprincipal_idをownerとして追加する。ガードは既存の`CheckMembership`/`ListOrganizationIDsForPrincipal`と同じ`requireTrustedSystemService`
3. **IAM Admin（`hydralogin.CallbackHandler`）の既存の「ブートストラップOperatorのログイン時に毎回、冪等な付与を試みる」パターン（`Operators`/`ProjectAdmins`granter）に、3つ目の`OrganizationMembers`granterを追加**。`services/iam/admin.PlatformOrganizationMembershipService`が上記RPCをgRPCで呼ぶ(`cmd/iam-admin`が`IAM_ADMIN_ORGANIZATION_PLATFORM_ADMIN_ADDR`で`dialOrganizationPlatformAdmin`する、`cmd/project-admin`の同名関数と同型)。`ProjectAdmins`と異なりIAM Adminはこのデータをローカルに書き込めない(Organization Serviceの別DBにあるため)ため、クロスサービス呼び出しが必須になる

結果として`scripts/dev-bootstrap.sh`への変更は不要になった: `platform_operators`登録・内部用Project admin付与と同様、実際のブラウザ経由ログイン時に自動的に解決される、スクリプトが明示的に呼び出す一手順ではないため。

## 2026-10-21 追記: `IamAdminService.ListUsers`をOrganizationスコープにした

上記（76行目）が前提にしていた「`ListUsers`/`GetUser`は認可チェックを持たない公開RPC」は、ログイン済みであれば他Organizationのユーザーのemailまで引ける状態であり、テナント境界として誤りだった（IAM GraphとRoleBindingページのユーザー選択肢に、自Organization外のユーザーが出ていたことで発覚）。次のように改めた:

1. **`IamAdminService.ListUsers`は`organization_id`必須**にし、呼び出し元がそのOrganizationのメンバーである場合に限り、そのOrganizationのメンバーのUserだけを返す。メンバー判定とメンバーのprincipal_id一覧は`OrganizationPlatformAdminService`（`CheckMembership`と新設の`ListMemberPrincipalIDs`）から得る。Userの実体（email等）はIAMが持ち続ける（Organization側にemailを複製・中継しない）。判定に失敗した場合は拒否（fail-closed）し、Organization連携が未設定（`IAM_ADMIN_ORGANIZATION_PLATFORM_ADMIN_ADDR`未設定）の場合は全件を返さず`Unimplemented`とする。
2. **`IamAdminService.GetUser`は削除**した（任意のuser_idからemailを引けるため）。`GetCurrentUser`（自分自身）は残る。
3. **全ユーザー検索（`GrantOperator`の対象検索や通知の宛先選択）は`IamPlatformAdminService.ListAllUsers`に移し**、`requireOperator`でガードする。Operator Consoleはこちらを使う。
4. **Organization外のユーザー**へのRoleBinding付与は、Web Consoleでは「User ID (outside the organization)」欄にuser_idを直接入力して行う。Organization外のユーザーがProjectのRoleBinding/Groupメンバーに現れる場合、IAM Graphは短縮IDで表示する（emailはサーバーから返さない）。

