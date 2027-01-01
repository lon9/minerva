# ADR-0122: Applicationの公開エンドポイントに認証モード`IAM | PUBLIC`を設け、`IAM`はFunctionと同じper-router ForwardAuthで検証する

**Date**: 2026-10-21
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0080](0080-tenant-default-hostname-and-wildcard-tls-on-dedicated-entrypoint.md) 3.は、テナント専用の`apps` entryPointにForwardAuthを付けず、Applicationを常に公開とした（「アプリ自身の認証は利用者の責務。Projectに閉じた非公開Applicationはv1で提供しない」）。Functionは[ADR-0111](0111-function-invocation-auth-iam-default-via-forwardauth.md)で、同じ前提を「既定`IAM`・`PUBLIC`は明示」に改めた。

Applicationにも、同じ理由で公開のままでは困る用途がある。

- 同じProject内のApplication・Function・CIだけが呼べる内部向けAPI（管理用API、バックエンド・フォー・フロントエンド）を作れない。今は利用者が自前でJWT検証を実装するか、公開で運用するしかない
- 公開のままだと、未認証のリクエストでQuotaとコストを消費できる
- プラットフォームにはHydra JWTのローカル検証（`pkg/tokenverify`）とRBAC（`pkg/authz`）が既にあり、Function用の`function-auth`（`services/function/auth`）が同じ検証を実装済みである

Applicationの公開経路には、Functionと違って`IngressRoute`の自前生成に新たに頼る必要は無い（既に`ApplicationReconciler`が`IngressRoute`を自前生成している。`services/orchestrator/application_ingress.go`）。カスタムドメインの`IngressRoute`は`WorkloadRoute.Middlewares`で経路のmiddlewareを受け取れる（[ADR-0112](0112-custom-domain-target-ref-generalization-for-function.md) 2.、`apis/paas/v1beta1/application_types.go`）ので、受け渡しの仕組みも既にある。

プロダクトはリリース前で、後方互換は要件でない（AGENTS.md）。

## Decision

### 1. 認証モードはApplication単位で`IAM`と`PUBLIC`の2つ

`Application.spec.access.auth: IAM | PUBLIC`（`kind=web`のみ。`worker`は公開しないので指定を拒否する）。コードではなくルーティングのポリシーなので、Release（デプロイ単位）には入れず、Applicationに置く。`UpdateApplication`で変更でき、変更は監査ログ（`application.application.update`）に残す。

**既定は`IAM`** とする（Functionと同じ。`PUBLIC`は利用者が明示的に選ぶ）。未指定は`IAM`として扱う。人がブラウザで開くWebアプリはBearerを付けられないので、作成時に`PUBLIC`を選ぶ必要がある。リリース前なので、既存のApplication（`minerva-samples`のサンプルを含む）の既定が`PUBLIC`から`IAM`に変わることは許容し、互換のための移行コードは持たない。CLI・Console・サンプルなどの呼び出し側は同じ変更で`PUBLIC`を明示する。

### 2. `IAM`モードの検証はFunctionと同じ仕組みを共有する

公開エンドポイントのrouterにForwardAuth middleware（`<app>-auth`）を付け、ワークロードクラスタ内のForwardAuth先（`function-auth`を汎用化したもの）に委譲する。

- 検証内容はADR-0111 2.と同じ: `Authorization: Bearer <Minerva access token>`を`pkg/tokenverify`でローカル検証し、`pkg/authz`の`CheckPermission`でProjectスコープの権限を確認する。肯定30秒・否定5秒のキャッシュ、トークンなし・不正は401、権限なしは403、検査失敗は503（fail-closed）も同じ
- 確認する権限は新設の**`application.invoke`**。事前定義ロール`application.invoker`はこの権限だけを持つ（`function.invoker`と同じ作り）。`function.invoke`とは別にして、「Functionだけ呼べる」と「Applicationだけ呼べる」を分けられるようにする
- ForwardAuth先は、確認する権限をパスで受ける（例: `/function/projects/<id>`・`/application/projects/<id>`）。このアドレスはOrchestratorが各middlewareに書く値で、クライアントは選べない。ForwardAuth先は`function-auth`から`workload-auth`に改名する（リリース前なので互換の別名は残さない）
- 認証成功後、`authResponseHeaders`で`X-Minerva-Principal-Id`を付与し、クライアントが送った同名ヘッダーを上書きする
- **`X-Minerva-Principal-Id`は両モードで、チェーンの先頭の`<app>-noprincipal`が空にする**（2026-11-14、IMP-12）。`IAM`ではForwardAuthより前に空にするので、検証済みの値だけが届く（後ろで空にすると検証済みの値まで消える）。`PUBLIC`ではForwardAuthが無いため、これが無いと呼び出し元の偽のヘッダーがそのままApplicationに届く。`PUBLIC`でもApplicationはこのヘッダーを信頼してよい値としては受け取らない（常に空）
- **`Authorization`ヘッダーはApplicationへ転送しない**（`<app>-headers`で空にする）。理由はADR-0111 2.と同じで、Application本体は利用者のコードであり、`minerva-gateway` audienceのトークンを受け取ると他のMinerva APIへ再送できてしまうため。この除去は`IAM`モードのときだけ行う。`PUBLIC`のApplicationは、利用者自身の認証（Cookie・独自のBearer）のために`Authorization`をそのまま受け取る
- middlewareの順序: `apps` entryPointのレート制限・ボディ上限（ADR-0080 3.）→ `<app>-auth` → `<app>-headers`。未認証のリクエストはバックエンドに届かない

### 3. カスタムドメインにも同じ認証を付ける

`Application.status.route`は、`IAM`モードのとき`middlewares: [<app>-noprincipal, <app>-auth, <app>-headers]`、`PUBLIC`のとき`[<app>-noprincipal]`を含める。routing-controllerはこの列をそのまま`IngressRoute`に列挙する（ADR-0112 2.）。これを欠くと、カスタムドメインで`IAM`が素通りになる（ADR-0112 Contextが指摘した状況と同じ）。`status.route`の組み立てと公開`IngressRoute`の組み立ては、ADR-0112 2.と同じく同じ関数から導く。

### 4. fail-closed

OrchestratorにForwardAuth先のアドレスが設定されていない場合、`IAM`モードのApplicationは公開経路を作らず、`Ready=False`（reason: `AuthUnavailable`）にする。`PUBLIC`への黙示的なフォールバックはしない（Functionの`ensurePublicRouting`と同じ）。`PUBLIC`から`IAM`への切替は、middlewareと`IngressRoute`の更新が揃うまでの間は公開のままであり、切替は即時ではなく収束を待つ。

### 5. v1に含めないもの

- **ブラウザ向けのログイン（OIDCのリダイレクトフロー）。** `IAM`はBearerトークンを付けられる呼び出し元（サービス、CLI、スクリプト、他のApplication・Function）のためのモードである。人がブラウザで開くアプリは`PUBLIC`を明示して公開し、保護はアプリ側で行う。
- Application単位の細粒度の権限。RBACの粒度（[ADR-0008](0008-custom-bitmask-rbac-over-opa.md)）に合わせ、Projectスコープとする。
- クラスタ内URL（`<app>.<ns>.svc`）の認証。境界はEnvironmentのNetworkPolicyのままである（[ADR-0081](0081-tenant-runtime-pod-isolation-gvisor-pss-networkpolicy-quota.md)、ADR-0111 3.と同じ）。`IAM`モードが守るのは公開エンドポイント（既定ホスト名とカスタムドメイン）だけである。

## Alternatives Considered

### Alternative 1: 現状維持（ADR-0080のまま、認証は利用者の責務）
- **Pros**: 実装が不要。業界の多数派（App Runner、Container Apps、Fly.ioなど）と同じ
- **Cons**: Project内限定のAPIを作れない。JWT検証をApplicationごとに自前実装することになる
- **Why not**: 検証の部品（tokenverify・authz・ForwardAuth先）が既にあり、追加コストが小さい

### Alternative 2: 既定を`PUBLIC`にする（ADR-0080の挙動を保つ）
- **Pros**: 既存のApplicationの挙動が変わらない。ブラウザで開くWebアプリがそのまま動く。業界の多数派（App Runner、Container Appsなど）と同じ
- **Cons**: 選び忘れたApplicationが公開される。Functionと既定が異なり、利用者が混乱する
- **Why not**: 安全側の既定（Cloud Runと同じ「既定は非公開」）を、FunctionとApplicationで揃える方針とした（2026-10-22決定）。公開は利用者が明示的に選ぶ

### Alternative 3: ブラウザ向けのOIDCログインをForwardAuthで提供する
- **Pros**: 人がブラウザで開く内部ツールを、アプリ側の実装なしで保護できる（ALBのOIDC認証、Azure Easy Auth、Cloudflare Accessに相当）
- **Cons**: Cookie・セッション・ログイン画面・リダイレクト・ログアウトが要る。カスタムドメインごとのリダイレクトURIの管理も要り、設計が大きい
- **Why not**: v1のスコープを超える。本ADRのBearerモードを土台に、別ADRで検討する

### Alternative 4: `apps` entryPoint全体にForwardAuthを掛け、ホストからモードを引く
- **Pros**: `IngressRoute`にmiddlewareを列挙しなくてよい
- **Cons**: `PUBLIC`のトラフィックにも余計なホップが入る。ADR-0111のAlternative 3と同じ理由で、影響範囲がApplication全体に広がる
- **Why not**: per-router ForwardAuthの方が、`PUBLIC`のApplicationに影響しない

### Alternative 5: Pod内サイドカーで検証する
- **Pros**: クラスタ内経路も同じ検証で守れる
- **Cons**: Podごとに資源が増える。省リソース方針に反する
- **Why not**: ADR-0111のAlternative 4と同じ

## Consequences

### Positive
- Project内限定のAPIを、既存のRoleBinding・Workload Identityで表現できる。Application側にJWT検証の実装が要らない
- Function・Applicationが同じ検証・同じ権限モデルを共有し、ForwardAuth先の実装が1つで済む
- 既定が`IAM`でFunctionと揃い、選び忘れてもApplicationが公開されない

### Negative
- ブラウザで開くWebアプリは、作成時に`PUBLIC`を明示しないと開けない（hello-worldでもトークンか`PUBLIC`の選択が要る）。ConsoleとCLIの`create`で認証モードを明示的に表示・選択させる
- 既存のApplicationの既定が`IAM`に変わるため、`minerva-samples`など`PUBLIC`を前提にした呼び出し側を同じ変更で直す必要がある
- ForwardAuth先（`workload-auth`）が、Functionを使わない構成でもApplicationのために常駐する
- `IAM`モードはブラウザで使えない。人向けの保護は別ADR（Alternative 3）まで提供しない

### Risks
- `Authorization`の除去（`IAM`モード）を忘れると、Application作成者が呼び出し元のトークンを奪える。e2eで「Application本体が受け取るリクエストに`Authorization`が無い」ことを検証する
- カスタムドメインの`IngressRoute`が`status.route.middlewares`を反映しないと`IAM`が素通りになる。routing-controllerのe2eで、`IAM`のApplicationのカスタムドメインが401を返すことを検証する
- 権限剥奪の反映がキャッシュTTL（30秒）だけ遅れる
- ForwardAuth込みの追加遅延は、Functionでの実測（ADR-0111 Risks）を引き継ぐ。常時負荷のあるApplicationでは、キャッシュ命中率とレイテンシの測定が要る

## Open Questions

- ~~`function-auth`→`workload-auth`の改名の範囲（cmd・Helm・docs）。~~ **解消**: `cmd/workload-auth`・`services/workloadauth`・環境変数（`WORKLOAD_AUTH_*`、Orchestratorは`PLATFORM_WORKLOAD_AUTH_ADDRESS`）・Helmのリソース名・docsを改名した。互換の別名は残さない。Helmは`deploy/helm/function`から独立chart `deploy/helm/workload-auth`に切り出した（Functionを使わない構成でも単独配備できる）

## Related

- [ADR-0080](0080-tenant-default-hostname-and-wildcard-tls-on-dedicated-entrypoint.md)（3.の「ForwardAuthを付けない」を、`IAM`モードについて置き換える）・[ADR-0111](0111-function-invocation-auth-iam-default-via-forwardauth.md)・[ADR-0112](0112-custom-domain-target-ref-generalization-for-function.md)・[ADR-0103](0103-routing-service-claims-in-postgres-realization-via-customdomain-crd.md)・[ADR-0081](0081-tenant-runtime-pod-isolation-gvisor-pss-networkpolicy-quota.md)・[ADR-0008](0008-custom-bitmask-rbac-over-opa.md)
- [application-execution-design.md](../design/application-execution-design.md)

## （取り下げ）決定の追記（2026-12-14、MCPからの`PUBLIC`）

> 2026-12-19: この追記の方針は[ADR-0175](0175-services-carry-no-mcp-specific-restrictions-and-safety-comes-from-iam-roles.md)で取り下げた。`X-Minerva-Principal-Mcp`ヘッダーと、サービス側の拒否は消した。

~~MCPのトークンでは、ApplicationとFunctionを`PUBLIC`にできない（リポジトリ所有者の決定）。人がCLIかWeb Consoleで切り替える。~~

- ~~ForwardAuthが、MCPのトークンの要求に`X-Minerva-Principal-Mcp: true`を付ける。クライアントが送った同名のヘッダーはTraefikが消す。このヘッダーは操作を狭める方向にだけ使う。~~
- ~~`application`と`function`のサービスは、このヘッダーがある要求が新しく`PUBLIC`にする場合に`PERMISSION_DENIED`で拒否する。すでに`PUBLIC`のものの他の項目は変更できる。~~
- ~~**届かない範囲。** MCP以外の認証情報（CLIのトークン、ServiceAccountの鍵）を手に入れたエージェントは回避できる。~~
