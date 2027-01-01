# ADR-0026: 内部ServiceAccountの作成/一覧を、名前を汎用化した新RPC（`CreateInternalServiceAccount`/`ListInternalServiceAccounts`）として追加する

**Date**: 2026-09-10
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0025](0025-trusted-system-service-role-binding-registry.md)は、内部システムServiceAccount（Project Service、将来のAudit Log Service等）を`trusted_system_services`レジストリで信頼する仕組みを導入し、固定の内部Project（`00000000-0000-0000-0000-000000000000`）をそれらServiceAccountの住処として定めた。しかし、その内部Project配下にServiceAccount自体を「作る」経路は`BootstrapProjectServiceAccount`（Operator Consoleの`/bootstrap`画面から呼べる、ADR-0022 Decision 4により意図的にパラメータを持たない「トリガー」RPC）だけであり、これは名前・対象Projectとも`"project-service"`/固定の内部Project決め打ちである。

この結果、Operator Consoleから作成できるのは事実上"project-service"という名前のServiceAccountだけであり、将来のAudit Log Serviceのような別の内部サービスのServiceAccountをコンソールから作る手段が無い。汎用の`IamAdminService.CreateServiceAccount`/`ListServiceAccounts`は対象`project_id`への`CheckPermission`を要求するが、内部Projectには（ADR-0025の設計上）誰もRoleBindingを持たないため、Operatorであってもこれらを内部Project向けには使えない。

また`ListTrustedSystemServices`（ADR-0025で追加済み）は動作するが、Operator Consoleにこれを呼ぶ画面が一つも無く、「内部Project配下にどんなServiceAccountが存在するか」「どれが信頼済みか」を確認する手段自体が無い。

## Decision

`IamPlatformAdminService`に、`requireOperator`ガード付きで2つのRPCを追加する。

1. `CreateInternalServiceAccount(name) -> (service_account, hydra_client_id, client_secret, already_existed)` — `BootstrapProjectServiceAccount`と同じ「名前で検索し、無ければ作成」の冪等ロジックを、名前を呼び出し元が指定できる形に汎用化したもの。対象Projectは引き続き固定の内部Project（ADR-0025 Decision 1）のみで、呼び出し元は指定できない。空文字の`name`は`CodeInvalidArgument`で拒否する。
2. `ListInternalServiceAccounts(page_size, page_token) -> (service_accounts[], next_page_token)` — 固定の内部Project配下のServiceAccountを一覧する、単純なページング一覧RPC。

`BootstrapProjectServiceAccount`自体は変更しない。これは意図的な選択である。

- `BootstrapProjectServiceAccountRequest`が空リクエストであるという契約（ADR-0022 Decision 4）は、この決定の対象外——あの決定は「`SeedIAMPermissions`/`BootstrapProjectServiceAccount`という特定の2 RPCの冪等性/権限セットの不変条件を、呼び出し元が壊せるフィールドを持たせない」という趣旨であり、Operatorが叩けるRPC全般にパラメータを持たせることを禁じたものではない。
- 実装は`services/iam/admin/bootstrap_project_service_account.go`内で、`BootstrapProjectServiceAccount`の「名前で検索し無ければ作成」ロジックを`createOrFindServiceAccountByName(ctx, accounts, projectID, name)`という非公開ヘルパーに切り出し、`BootstrapProjectServiceAccount`はこのヘルパーを`name = "project-service"`固定で呼ぶだけの薄いラッパーとする（外部契約は不変の純粋なリファクタリング）。`CreateInternalServiceAccount`は同じヘルパーを呼び出し元指定の`name`で呼ぶ。
- `ListInternalServiceAccounts`は新しいGo関数を追加せず、`PlatformServer`が既に保持する`*ServiceAccountService`（`platformAccounts`インターフェース経由）の`List`を、固定の内部Project idで直接呼ぶ——`ListTrustedSystemServices`ハンドラが`trustedSystemServices.List`を直接呼ぶのと同じ形。
- 一覧の「どれが信頼済みか」の判定は、フロントエンド側で`ListInternalServiceAccounts`と`ListTrustedSystemServices`を`service_account_id`でjoinすることで行う。バックエンド側でこの2つを合成する新しいレスポンス型は追加しない（YAGNI: 現時点で必要なのは表示上のjoinだけで、サーバ側で結合した専用RPCを要する理由が無い）。

## Alternatives Considered

### Alternative 1: `BootstrapProjectServiceAccountRequest`に`name`フィールドを追加する
- **Pros**: 新しいRPCを増やさずに済む
- **Cons**: ADR-0022 Decision 4の「呼び出し元が値を指定できない空リクエスト」という契約を直接破る。既存の`cmd/iam-admin -bootstrap-project-service-account`・Operator Consoleの`BootstrapProjectServiceAccountPanel`はいずれも「project-service専用」を前提にしており、`name`を任意化すると`trustedProjectServiceAccountName`定数の意味（`project-service-design.md`が定めるProject Service自身の固定名）が曖昧になる
- **Why not**: 既存の狭い契約を壊すより、意味の異なる新RPCを追加する方が既存不変条件を壊さない

### Alternative 2: 内部Project向けにも`IamAdminService.CreateServiceAccount`/`ListServiceAccounts`を使えるようにする（内部ProjectだけCheckPermissionを免除する等）
- **Pros**: 新規RPCが不要
- **Cons**: `IamAdminService`はTenant向けの公開RPCであり、その中に「特定のproject_idだけCheckPermissionをバイパスする」ロジックを混在させることになる。これはまさにADR-0020が抱えていた問題（Tenant向け公開RPCへの運用専用ロジックの混入）であり、ADR-0022/0023/0025が一貫して避けてきた設計
- **Why not**: 運用専用操作は`IamPlatformAdminService`側に閉じる、というこのリポジトリの既存方針（ADR-0022/0023/0025）と整合しない

### Alternative 3: `ListTrustedSystemServices`のレスポンスにServiceAccountの詳細（name/hydra_client_id）を含める
- **Pros**: フロントエンドでのjoinが不要になる
- **Cons**: `trusted_system_services`テーブル自体はservice_account_idしか持たず、詳細を返すには`ListTrustedSystemServices`の実装がServiceAccountストアも参照するようになり、「信頼済みレジストリの一覧」という単一責任から外れる。また信頼されていない（レジストリ未登録の）内部ServiceAccountはこのRPCの一覧に現れないため、「登録前の候補一覧」というOperator Console側のもう一つの要求（ユーザーの「作れるようにしたほうが良いのでは」という指摘）を満たせない
- **Why not**: `ListInternalServiceAccounts`（信頼有無を問わない全件）と`ListTrustedSystemServices`（信頼済みのみ）は別の関心事であり、素直に2つ取得してフロントエンドでjoinする方がそれぞれの責務が明確になる

## Consequences

### Positive
- Project Service以外の将来の内部システムサービスも、`kubectl exec`/CLIフラグなしにOperator ConsoleからServiceAccountを作成できる
- 内部Project配下のServiceAccountと、その信頼登録状態をOperator Consoleから確認できるようになる
- `BootstrapProjectServiceAccount`の外部契約・冪等性保証はそのまま維持される

### Negative
- `IamPlatformAdminService`のブートストラップ系RPCが8個（従来6個+今回2個）に増え、把握すべきRPC数が増える

### Risks
- `CreateInternalServiceAccount`は`name`の一意性以外の制約を持たない。将来的に内部ServiceAccountの名前が乱立した場合、`ListInternalServiceAccounts`の一覧が読みにくくなる可能性があるが、これは表示上の問題であり認可上のリスクではない

## Update (2026-09-16)

Decision の「`BootstrapProjectServiceAccount`自体は変更しない」は、[ADR-0042](0042-remove-bootstrap-project-service-account-rpc.md)により覆された——Operator Consoleが本ADRの`CreateInternalServiceAccountPanel`に完全移行し、`BootstrapProjectServiceAccount`の呼び出し元が repo 内に無くなったため、RPC自体を削除している。本ADRのその他の決定（`CreateInternalServiceAccount`/`ListInternalServiceAccounts`の追加、内部Projectへの配置、フロントエンドでのjoin方針）は変更なし。
