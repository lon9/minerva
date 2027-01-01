# ADR-0023: Operator専用のユーザー向けRPC（アクセス申請・Operator管理）をIamPlatformAdminServiceに集約し、ForwardAuthを追加する

**Date**: 2026-09-09
**Status**: accepted
**Amended by**: [ADR-0049](0049-platform-status-via-access-token-claims.md)（ガードの**実装方式**をIAMへの問い合わせからaccess tokenのclaimに変更。本ADRの決定そのものは変わらない）<br>[ADR-0125](0125-platform-automation-via-trusted-system-service-on-operator-rpcs.md)（Operator専用RPCの大半を信頼済みシステムサービスにも開く。ID・信頼の変更と個人に紐づくRPCは人間のOperator専用のまま）
**Deciders**: lon9, Claude

## Context

[ADR-0017](0017-operator-authority-separated-from-tenant-rbac.md)はOperator ConsoleというアプリをTenant Consoleとは別に用意する方針を決定し、[iam-service-design.md](../design/iam-service-design.md) 10.5章はそのOperator Consoleが使うアクセス申請フロー（`CreateAccessRequest`/`ListAccessRequests`/`ApproveAccessRequest`/`RejectAccessRequest`）を設計した。この時点ではまだ[ADR-0022](0022-iam-platform-admin-network-boundary.md)が存在しなかったため、これら4 RPCはすべて`IamAdminService`（公開`web`エントリポイント、ForwardAuth + CheckPermission保護）に実装された。

その後Operator Console実装の詳細を詰める過程で、以下が判明した。

1. **`CreateAccessRequest`/`ListAccessRequests`（申請者本人視点の一覧）を実際に呼ぶのはOperator Consoleだけである。** Tenant Console側は承認/却下画面（`ApproveAccessRequest`/`RejectAccessRequest`と、対象Projectスコープの`ListAccessRequests`）のみを実装しており、申請を作成する画面はTenant Console側に存在しない。design doc 10.5の記述自体もOperatorのchicken-and-egg問題を動機としており、Tenant User側の利用シナリオは想定されていなかった
2. **Operator専用の操作を`IamAdminService`（公開エントリポイント）に置くと、意図しない呼び出し元を排除できない。** RPCの型自体はどのUserでも呼べてしまい、対象Projectの権限を持たない任意のTenant Userが任意のProjectへ申請を乱発できる状態だった。[ADR-0022](0022-iam-platform-admin-network-boundary.md)が確立した「運用専用の操作は公開エントリポイントに一切乗せない」という原則を、アクセス申請機能にも一貫して適用すべきという指摘があった
3. **ADR-0022が要求する「個人単位の説明責任（監査証跡）」を`IamPlatformAdminService`側で実現する具体的な手段が未定だった。** 同ADR Decision 2は「このリスナーはForwardAuth/CheckPermissionに一切依存せず」と決定していたが、ForwardAuthは[iam-service-design.md](../design/iam-service-design.md) 3章の通り**AuthN（身元解決）のみを行い、CheckPermission（AuthZ、project_idスコープのRBAC判定）とは独立したレイヤー**である。ForwardAuthを追加してもADR-0022 Decision 1（CheckPermissionを持たない）は破られない
4. **Platform Operatorを2人目以降登録する手段が存在しなかった。** design doc 10.4のブートストラップ（`IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL`）は最初の1人だけを対象とした単純な文字列一致であり、それ以降Operatorを追加するAPI/UIが一切ない。Operator Consoleで「全Operatorの申請を共有して見る」機能を作っても、実質的に単一Operatorでしか運用できない状態だった

## Decision

1. **`IamPlatformAdminService`のTraefikルーター（`deploy/helm/traefik/dynamic/platform-admin-routers.yml`）に`minerva-forwardauth-chain`ミドルウェアを追加する。** これは[ADR-0022](0022-iam-platform-admin-network-boundary.md) Decision 2の一部を修正するものだが、ForwardAuthはAuthNのみでCheckPermission（AuthZ）を含まないため、Decision 1（CheckPermissionを持たない）とADR-0022全体の設計意図（ネットワーク境界＋個人単位の説明責任の多層防御）は変更しない。むしろForwardAuthの追加により、「ログインを要求する」という同ADRの記述をクライアント側の任意のゲートではなく、edge（Traefik、fail-closed）で実際に強制できるようになる
2. **`IamPlatformAdminService`に以下7 RPCを追加する。** いずれも`CheckPermission`は呼ばず、代わりに[iam-service-design.md](../design/iam-service-design.md) 10.3章の`IsOperator`（`platform_operators`テーブルの単純な存在確認、CheckPermissionを経由しない）でガードする
   - `CreateAccessRequest` / `WithdrawAccessRequest`（申請者本人のみ取り下げ可能）
   - `ListAccessRequests`（`project_id`を取らず、`requester`が`platform_operators`に登録済みの申請を全件横断的に返す — Operator全員で共有するキュー）
   - `WhoAmI`（`GetCurrentUser`と同じ「引数なし・呼び出し元自身の情報のみ」パターン。ForwardAuthヘッダから解決した自分自身が`IsOperator`かどうかを返す。Operator Consoleのログインゲート・UI表示制御に使う）
   - `GrantOperator(user_id)` / `RevokeOperator(user_id)` / `ListOperators()`（Operator管理。いずれも`IsOperator(caller)`が真であることを要求する。つまり既存Operatorのみが他者をOperatorに任命/解任できる。`RevokeOperator`は登録されているOperatorが0人になる操作を拒否する）
3. **`IamAdminService`から`CreateAccessRequest`を削除し、`IamPlatformAdminService`へ移設する。** `ListAccessRequests`（`project_id`必須、Tenant Project Owner向け承認キュー）・`ApproveAccessRequest`・`RejectAccessRequest`は`IamAdminService`に残す — これらはTenant Console側の実際の利用者（対象Projectの`iam.rolebinding.create`権限を持つ人）が呼ぶ、正当な公開サーフェスの機能である
4. **Operator Consoleはアクセス申請機能に関して、公開`web`エントリポイントに一切依存しない。** `IamPlatformAdminService`（`internal`エントリポイント）だけで完結する。ただしProjectピッカー用の`ProjectService.ListProjects`（Tenant向けデータの読み取り専用参照であり、運用専用の書き込み操作ではない）はこの原則の対象外とする

## Alternatives Considered

### Alternative 1: `IamAdminService`側に`IsOperator`ガードを追加して残す
- **Pros**: 既に実装・テスト済みの`CreateAccessRequest`をそのまま流用でき、変更が最小になる
- **Cons**: RPC自体は引き続き公開`web`エントリポイントに乗ったままであり、「運用専用の操作を外部にさらさない」という原則を満たさない。アプリ層のガード（`IsOperator`チェック）にバグがあれば即座に公開サーフェスの脆弱性になる。ネットワーク境界という多層防御の1枚が失われる
- **Why not**: [ADR-0022](0022-iam-platform-admin-network-boundary.md)が確立したパターン（運用専用操作は公開エントリポイントに乗せず、ネットワーク境界で守る）と矛盾する。ユーザー指摘の通り、`IamPlatformAdminService`がForwardAuthを持てるなら、このRPC群をそこに置けない理由がない

### Alternative 2: `ApproveAccessRequest`/`RejectAccessRequest`も含めてアクセス申請機能全体を`IamPlatformAdminService`に移す
- **Pros**: アクセス申請ライフサイクル全体が1つのサービスに閉じる
- **Cons**: 承認/却下は対象Projectの`iam.rolebinding.create`権限を持つTenant側の人（通常Owner）が行う操作であり、これはまさに`IamAdminService`が提供すべき「project_idスコープのCheckPermission判定」そのもの。`IamPlatformAdminService`はCheckPermissionを持たない設計（ADR-0022 Decision 1）のため、承認/却下をそこに置くには結局CheckPermission相当の判定を作ることになり、ADR-0022の設計原則そのものを覆す
- **Why not**: 承認/却下はTenant向けCheckPermissionモデルにそのまま乗る操作であり、`IamAdminService`に残す方が一貫性がある。作成/取り下げ/横断閲覧（Operator本人にのみ意味がある操作）とは性質が異なる

### Alternative 3: Operator管理を今回のスコープに含めず、単一ブートストラップOperatorのまま進める
- **Pros**: 実装量が小さくなる
- **Cons**: 今回設計する「全Operatorで申請を共有するキュー」が実質的に意味を持たない（Operatorが1人しかいないため）。将来的にほぼ確実に必要になる機能を先送りするだけで、YAGNIの範囲を超える（複数Operator運用は本ADRが可決した機能が前提とする実際の要求）
- **Why not**: ユーザー確認の上、今回のスコープに含めることを選択した

## Consequences

### Positive
- 「Tenant Userに利用シナリオがないRPCを公開`web`エントリポイントに置かない」という原則が、アクセス申請機能にも一貫して適用される
- ForwardAuthの追加により、`IamPlatformAdminService`全体（アクセス申請・Operator管理に加え、既存のカタログ/ブートストラップ操作も）で、ネットワーク境界だけでなく個人単位の説明責任（監査証跡）が実際に（クライアント側の任意ゲートではなく）Traefikのfail-closedな仕組みで強制される
- 複数Operatorの運用が現実的に可能になる

### Negative
- 既に実装・テスト済みの`IamAdminService.CreateAccessRequest`とそのテストを削除し、`IamPlatformAdminService`側に作り直すコストが発生する（Approve/Reject/project_idスコープのListは変更不要）
- `cmd/iam-admin`のRPCサーフェスが2つのプロセス境界（`web`公開/`internal`限定）にまたがる形が広がる。今後IAM Admin配下に新しいRPCを追加するたびに「これはTenant向けか、Operator向けか」を毎回判断するコストが恒久的に発生する

### Risks
- `GrantOperator`/`RevokeOperator`は`platform_operators`という「RBACの外側にある権限」を直接操作するため、既存Operatorが誤って自分自身や最後の1人を`RevokeOperator`してしまうと再ブートストラップ（`IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL`経由の再登録、デプロイ設定の変更が必要）が必要になる。実装では「登録Operatorが0人になる`RevokeOperator`を拒否する」ガードを必須とする
- `ListAccessRequests`（`IamPlatformAdminService`側、Operator横断）は`IamAdminService`側の同名RPC（project_idスコープ）と名前が同じだが別サービス・別protoである。実装・ドキュメント双方で混同しないよう明記する必要がある
