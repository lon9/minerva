# プラットフォームレベルの地位のclaim化 実装 TODOリスト

[ADR-0049](../adr/0049-platform-status-via-access-token-claims.md)（proposed）を実装可能な単位に分解したもの。[iam-implementation-todo.md](./iam-implementation-todo.md)と同じ粒度感（各フェーズがそれ自体でRED→GREEN→REFACTORを回せる単位）にしてある。**2026-09-21時点: Phase 1〜7すべて実装済み（Phase 1〜5・7がステップ1、Phase 6がステップ2）。**。

監査ログのingest認証（[ADR-0050](../adr/0050-audit-log-ingest-authn-authz.md)）が、Phase 1〜2に依存する。ステップ1（Phase 1〜5）とステップ2（Phase 6）に分け、ステップ2は、呼び出し元がなくなったことを確認してから行う。

## 前提: 着手前に確認すること

- [x] **Dockerの確認**: e2e・`db/...`のテストはtestcontainers-goを使う。AGENTS.md「Docker/WSL2 caveat」の通り、着手前に`go test ./db/cache/...`でDockerが使えることを確認する
- [x] **【最重要】refresh grantでtoken hookが再実行されるかを、実際のHydraで確認する**（ADR-0049 Risks）。access tokenを取得→`platform_operators`から外す→refresh tokenで新しいaccess tokenを取得→`ext.is_operator`が載らないこと、をe2eで確認する。**載る（＝hookが再実行されない）なら、`IsOperator`のclaim化は見直す**（ADR-0049 Alternative 2。信頼済みSAだけclaim化する）。client_credentialsにはrefresh tokenがなく、この確認は`is_operator`のみに関わる
- [x] ブートストラップの順序の確認: `IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL`による初回ログイン時の自動登録が、最初のトークン発行より前に完了すること（iam-service-design.md 10.4章）

## Phase 1: token hookのclaim発行

- [x] `services/iam/admin/hydralogin/token_hook_handler.go`: `resolvePrincipal`が、`platform_operators`（`principal_type=user`）と`trusted_system_services`（`principal_type=service_account`）を引き、`ext.is_operator`・`ext.trusted_system_service`・`ext.service_name`を返す（真のときだけ載せる）
- [x] テスト: Operatorのuser→`is_operator`が載る／未登録のuser→載らない／レジストリ登録済みSA→`trusted_system_service`と、レジストリの`service_name`が載る／**テナントのSAが同名のSAを作っても`trusted_system_service`が載らない**／レジストリの引き込みに失敗→トークン発行自体を失敗させる（claimを省略して発行しない）
- [x] 既存の`principal_type`/`principal_id`の発行が変わらないことの回帰テスト

## Phase 2: tokenverifyの拡張

- [x] `pkg/tokenverify`の`Verify`が、principalに加えて`IsOperator`・`TrustedSystemService`・`ServiceName`を返す（claimが無い・型が違う場合は偽／空。エラーにしない）
- [x] テスト: claimあり／なし／不正な型。`service_name`のみあって`trusted_system_service`がない場合に、呼び出し側が`service_name`を信頼しないこと（`TrustedSystemService`が偽なら`ServiceName`を返さない、などで構造的に防ぐ）
- [x] 既存の利用者（ForwardAuth、mcp-adapter）が、破壊されずに通ること

## Phase 3: ForwardAuthのヘッダー転送とTraefikの除去一覧

- [x] `services/iam/authz/forwardauth/handler.go`: `X-Minerva-Principal-Operator`・`X-Minerva-Principal-Trusted-System-Service`・`X-Minerva-Principal-Service-Name`を、真のときだけ転送する
- [x] `deploy/helm/traefik/dynamic/middlewares.yml`（`authResponseHeaders`と、クライアント送信ヘッダーの除去一覧）と、`deploy/dev/traefik/local/`の同等の設定に、同じ3つを追加する
- [x] `deploy/helm/traefik/dynamic/middlewares_test.go`: 除去一覧と`authResponseHeaders`に、3つが**漏れなく**含まれることのテスト（偽装による昇格を防ぐ、ADR-0049 Risks）

## Phase 4: `Caller`型と共通ガード

- [x] 共通パッケージ（配置は実装時に決める。`pkg/opguard`の拡張または新設）に`Caller`型（principal＋フラグ）を作り、`FromHeaders`（ForwardAuth経由）と`FromToken`（`tokenverify`経由、Traefikを経由しない経路）を提供する
- [x] `RequireOperator`・`RequireTrustedSystemService`・`RequireOperatorOrTrustedSystemService`（現在の`opguard.Require`相当）を、`Caller`だけを見る形で実装する。IAMへの問い合わせなし
- [x] 3か所の重複したヘッダー解析を置き換える: `services/iam/admin/connect_server.go`、`services/project/connect_server.go`、`pkg/opguard/opguard.go`（テナント向けのCheckPermissionガードが使うprincipal抽出も、`Caller`から得る）
- [x] `services/iam/admin/connect_platform_admin.go`の`IsOperator`/`IsTrustedSystemService`呼び出し（`requireOperator`、`CreateTrustedRoleBinding`のガード等）を、共通ガードに置き換える。**既存のガードのテスト（fail-closed、ヘッダー欠落→Unauthenticated）が、そのまま通ること**
- [x] `opguard`を使う各サービス（`services/project`の`ServiceOperatorService`等）の置き換え
- [x] mcp-adapter（`cmd/mcp-adapter`・`services/mcp-adapter`）は、`IsOperator`も`opguard`も使っていないことを確認済み（2026-09-21、grep）。置き換えは不要。将来、Operatorリスナーで地位の判定が要る場合は、`FromToken`を使う

## Phase 5: e2e

- [x] e2e: 実Hydraで、Operatorのuserがログイン→Operator専用RPCが通る／Operator剥奪後、新しいトークンではOperator専用RPCが拒否される
- [x] e2e: 信頼済みSAのトークンで`CreateTrustedRoleBinding`が通る／レジストリから外した後、新しいトークンでは拒否される／テナントのSAでは拒否される
- [x] `go build ./...`・`go vet ./...`・`go test ./...`がグリーン。カバレッジ80%以上（`pkg/tokenverify`、共通ガード、token hook）

## Phase 6（ステップ2）: 旧経路の削除

**前提**: Phase 4で、`IsOperator`/`IsTrustedSystemService`のRPCの呼び出し元がなくなったことを、`grep`で確認する（**2026-09-21確認済み**: 生成コード・IAM Authzのサーバー実装・Node Agentのハンドラ以外に、クライアントとして呼ぶ箇所はない）。

**方針**: 旧バージョンとの後方互換性は考慮しない（2026-09-21、ユーザー判断）。protoのbreaking change（`authz.NewService`の引数`trustedSystemServices`・`operators`の削除を含む）は、ロールアウト順序を気にせず入れてよい。

- [x] `proto/paas/iam/v1/iam_authz.proto`から`IsOperator`・`IsTrustedSystemService`のRPCとメッセージを削除し、`buf generate`。`buf breaking --against '.git#branch=main'`のbreaking changeを確認し、意図したものだけであることを記録する（2026-09-21: 指摘はRPC 2つ・メッセージ4つの削除の計6件のみ。`buf lint`はクリーン）
- [x] `services/iam/authz/grpc_server.go`・`services/iam/authz/service.go`・`services/iam/nodeagent/server.go`から、対応するハンドラとキャッシュ処理を削除する（`authz.NewService`は`trustedSystemServices`・`operators`の引数を持たなくなった。`PlatformOperatorService.IsOperator`・`TrustedSystemServiceService.IsTrustedSystemService`も、呼び出し元がテストのみだったため削除した）
- [x] `principalFlagCache`（L2、`cache.PrincipalFlagCache`）とそのinvalidator（`cmd/iam-admin/main.go`、`cmd/iam-authz/main.go`、`services/iam/admin/trusted_system_service.go`、`platform_operator.go`）を削除する。Grant/Revoke時のキャッシュ無効化が要らなくなったことを確認する（`NewPlatformOperatorService`・`NewTrustedSystemServiceService`は`flagCache`引数を持たなくなった）
- [x] 削除後の`go build ./...`・`go vet ./...`・`go test ./...`。Node AgentのL1キャッシュ（`CheckPermission`用）が壊れていないこと
- [x] 呼び出し元がなくなった`repo.TrustedSystemServiceRepository.IsTrusted`を削除する（token hookは`GetByServiceAccountID`を使う。リポジトリのテストは同メソッドに置き換えた）
- [x] `docs/CONTRIBUTING.md`のOperator専用RPCのガードの記述を、claimによる判定に更新する

## Phase 7: ドキュメント

- [x] ADR-0049をacceptedにし（ADR-0050は監査ログ側の未決事項があり対象外）、ADR-0022〜0025・0029に「ガードの実装方式はADR-0049で変更」と追記する
- [x] iam-service-design.md 10章（414行目以降）の`IsOperator`/`IsTrustedSystemService`の記述をclaimに更新する（3章の原則の適用範囲の追記は済み）
- [x] RUNBOOKに、信頼済みSA・Operatorの付与・剥奪が、次のトークン発行（最大約10分）で反映されることを追記する

## 既知のギャップ（実装時に追記する）

- e2eのWeb Console（Playwright）は`web/e2e`で`npm test`を実行して確認した（2 passed）。`go test ./e2e/`では`TestServeWebConsoleForPlaywright`は`MINERVA_E2E_SERVE=1`未設定のため常にSKIPする（Playwrightの`webServer`用ハーネスで、実行するとブロックし続けるため）。Playwrightスイートは`go test`とは別に実行すること。初回実行で、ハーネスの`TokenHookHandler`に`Operators`・`TrustedServices`が未配線で、Hydraのtoken hookが500になりログインできない不具合を検出し、他のe2eと同じ配線に修正した
- ステップ1で、`callerPrincipalID`（IAM Adminのアクセス申請の決定、Projectの作成者の記録）も`principal_type`ヘッダーを必須にした（従来はIDのみ）。ForwardAuthは常に両方を設定するため実害はないが、ヘッダー欠落時の挙動が厳しくなっている
- ADR-0050（監査ログのingest認証）は、このタスクの対象外のため`proposed`のまま。`FromToken`（Traefikを経由しない経路向け）は実装・単体テスト済みだが、実際の利用者はまだいない
