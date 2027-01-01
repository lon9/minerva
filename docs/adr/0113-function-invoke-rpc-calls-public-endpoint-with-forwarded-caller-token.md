# ADR-0113: Web Consoleからの試し実行は`InvokeFunction` RPCで行い、Functionの公開エンドポイントを呼び出し元のトークンを転送して呼ぶ

**Date**: 2026-10-17
**Status**: accepted
**Deciders**: lon9, Claude

## Context

Web ConsoleのFunctions画面は、一覧・作成・削除・Version・Deploy・設定編集までできるが、Functionを実行して結果を見る手段が無い。実行はFunctionの公開エンドポイント（`Function.hostname`、[ADR-0108](0108-faas-runtime-knative-configuration-with-self-generated-ingressroute.md)）へのHTTP呼び出しで、`FunctionService`にそれを行うRPCは無い。[function-design.md](../design/function-design.md)も「`InvokeFunction`は設けない。呼び出しは公開エンドポイントへ直接行う」としていた。これはCLI（`minerva functions invoke`が、アクティブプロファイルのアクセストークンをBearerに付けて`hostname`を直接呼ぶ。IAMモードのみで、`PUBLIC`には付けない）を前提にした判断で、ブラウザが呼び出し元になる場合は成り立たない。本ADRはこの判断を、Web Consoleからの試し実行に限って見直す。

ブラウザから`hostname`を直接呼ぶ案には次の問題がある。

- CORS。Functionは利用者のコードで、レスポンスヘッダーを制御できない
- `apps`のTLS（devは自己署名）、カスタムドメイン、`*.localtest.me`の解決といった到達性の差がブラウザ側に出る
- 呼び出しが監査ログに残らない

一方、Functionの呼び出し認証は、公開エンドポイントのrouterに付くForwardAuth（`function-auth`）がBearerを`pkg/tokenverify`でローカル検証し、`function.invoke`を確認する（[ADR-0111](0111-function-invocation-auth-iam-default-via-forwardauth.md)）。`Authorization`はForwardAuthの後段で空にされ、Function本体には届かない。クラスタ内の内部経路（`<function-id>.<ns>.svc`、`fninternal` entryPoint）は認証を付けない。境界はEnvironmentのNetworkPolicyである。

2026-10-17に、dev（kind）で次を確認した。

- FunctionServiceのルートと同じ`minerva-forwardauth-chain`（`X-Minerva-Principal-*`の除去→IAM ForwardAuth）の先に置いたエコーサーバーが、`Authorization: Bearer ...`と`X-Minerva-Principal-Id/Type`を受け取った。トークンが無いと401。つまり**RPCのハンドラまで呼び出し元の`Authorization`が届く**
- `default` Namespaceの（envではない）Podから、`traefik.traefik.svc:443`（`apps`、HTTPS）・`traefik-fn-internal.traefik.svc:80`・`traefik.traefik.svc:8000`のいずれにも届いた（応答はTraefikの404＝ルート無し）。`traefik` NamespaceにNetworkPolicyは無い。クラスタ内のfunction-adminは、公開経路と内部経路の両方に届くはず
- devの`apps`は自己署名証明書（`curl -k`で到達）。CAの扱いは未実装・未確認

## Decision

### 1. RPCは`FunctionService.InvokeFunction`として足し、サーバー側で1回HTTP呼び出しをする

リクエスト: `project_id`・`function_id`・`method`・`path`（クエリ込み）・`headers`・`body`（bytes）。レスポンス: `status_code`・`headers`・`body`（bytes）・`truncated`・`duration_ms`。

- **Functionが非2xxを返してもRPCは成功とする**。ステータスはレスポンスの値として返す（Consoleは4xx/5xxの本文を見たい）。RPCの失敗は、呼び出せなかった場合（権限、Functionが未公開、到達不能、タイムアウト、入力の不正）に限る。CLIの`functions invoke`が非2xxをエラーにするのとは意図して違う
- 本文はテキストとして扱わない。bytesで受け、Consoleが表示を決める

### 2. 宛先は公開エンドポイント（既定ホスト名）に固定し、呼び出し元のトークンを転送する

- 宛先は`Function.status.hostname`（既定ホスト名）に固定する。カスタムドメインは使わない。URLの`scheme`・`host`・`port`は呼び出し元が一切指定できない
- IAMモードでは、リクエストの`Authorization`ヘッダー（呼び出し元自身のアクセストークン）をそのまま公開エンドポイントへ転送する。認証・`function.invoke`の検証・レート制限・本文上限は`function-auth`とTraefikの既存のmiddlewareに任せ、RPC側で再実装しない。`PUBLIC`のFunctionにはトークンを付けない
- 転送するトークンは、公開エンドポイントでForwardAuthの後段に空にされる（ADR-0111）ので、利用者のFunction本体には届かない
- 内部経路（`traefik-fn-internal`）は使わない。認証が無いので、function-adminが全Functionへの認可バイパスの踏み台になる。権限判定の抜けが、そのまま未認証呼び出しになる
- 接続先は設定にする（`FUNCTION_ADMIN_INVOKE_ADDR`、クラスタ内のTraefik `apps`のアドレス。`Host`とSNIは`status.hostname`にする）。未設定のときはRPCを無効にし、`FailedPrecondition`で返す（`DeployFunction`が`FUNCTION_ADMIN_REGISTRY_HOST`未設定で無効になるのと同じ）。devの自己署名証明書には、CAバンドルを設定で差し込む。TLS検証の無効化はしない

### 3. RPCの認可は`function.invoke`とする

`requirePermission(PermissionInvoke)`でProjectに対する権限を確認し、`function_id`がそのProjectのFunctionであることを確かめる。IAMモードは`function-auth`が同じ権限をもう一度確認する（多層防御）。`PUBLIC`のFunctionでも`function.invoke`を要求する。直接呼べば誰でも呼べるFunctionだが、Consoleからの試し実行はプラットフォームの操作として権限管理下に置く。

`function.invoke`は今は`FunctionService`のRPCが確認しないキーで、`AllPermissionKeys`に含まれない（`services/function/permissions.go`）。RPCが確認するようになるので、`AllPermissionKeys`に加えて`seed-iam-permissions`の対象に含める。

### 4. 入力と出力に上限を置く

- `method`は`GET`・`HEAD`・`POST`・`PUT`・`PATCH`・`DELETE`・`OPTIONS`の許可リスト
- `path`は`/`で始まる文字列に限る。scheme・host・ユーザー情報を含むもの、制御文字、`#`を拒否する
- ヘッダー: `Host`・`Authorization`・`Content-Length`・`Transfer-Encoding`・`Connection`などのhop-by-hop・`X-Minerva-*`は呼び出し元の指定を無視（`Authorization`はRPC自身が付ける）。個数と合計サイズを制限する
- リクエスト本文は1 MiB。Traefikの本文上限（10 MiB）より小さくする
- レスポンス本文は1 MiBで打ち切り、`truncated=true`を返す。レスポンスヘッダーも個数・サイズを制限する
- リダイレクトは追わない（3xxはそのまま返す）
- タイムアウトは、そのFunctionの`timeoutSeconds`＋コールドスタートの余裕。上限は300秒（`timeoutSeconds`の上限）に合わせ、RPCの期限より長くしない

### 5. 監査・通知・MCP

- 監査イベント`function.invoke`を記録する。ペイロードは`function_id`・`method`・`path`（クエリは含めない）・`status_code`・`duration_ms`。リクエストとレスポンスの本文・ヘッダーは記録しない
- 通知は出さない
- MCPツールとして公開する場合の`annotation`は、読み取り専用でなく、外部へ副作用がある（`openWorldHint`）ものにする。公開するかは別判断

### 6. ConsoleとCLI

- Console: Functions画面に試し実行のパネルを足す。method・path・headers・本文を入力し、ステータス・ヘッダー・本文・所要時間を表示する。**レスポンス本文は常にテキストとして表示し、HTMLとして解釈しない**（Functionは利用者のコードで、返す内容は信頼できない）
- CLI: `functions invoke`は今の直接呼び出しを変えない。ブラウザの制約が無く、既に動くため
- [function-design.md](../design/function-design.md)の「`InvokeFunction`は設けない」の行は、実装と同じ変更で改める

## Alternatives Considered

### Alternative 1: ブラウザから`Function.hostname`を直接呼ぶ
- **Pros**: サーバー側の変更が要らない
- **Cons**: CORS（Functionのレスポンスを制御できない）、TLS・DNS・カスタムドメインの到達性がブラウザ依存、監査に残らない
- **Why not**: Function作成者に、Consoleが呼べるようにする責任を負わせてしまう

### Alternative 2: function-adminが内部経路（`traefik-fn-internal`）を呼ぶ
- **Pros**: TLSもトークン転送も要らない。宛先がFunction固定
- **Cons**: 内部経路は認証が無い（ADR-0111）。権限判定がRPCの1箇所だけになり、抜けがそのまま認可バイパスになる。本番相当の認可（`function-auth`）やレート制限・本文上限を通らず、「Consoleで動くのに本番で401」といった食い違いが起きる
- **Why not**: 認可を二重に持てない。トークンが届くことを実機で確認できたので、公開経路を選べる

### Alternative 3: Orchestratorが呼び出しを代行する
- **Pros**: env Namespaceに近い場所で呼べる
- **Cons**: OrchestratorはCRDの調停役で、HTTPのプロキシ処理を持たせるとコントローラーの責務が崩れる。ユーザーの権限判定・監査もFunctionServiceに寄せたほうが一貫する
- **Why not**: 責務が合わない

### Alternative 4: 非同期呼び出し＋結果取得（ログ経由など）
- **Pros**: 長い処理にも耐える
- **Cons**: 試し実行の目的（その場で結果を見る）に合わない。FunctionのタイムアウトはHTTPで最大300秒
- **Why not**: 必要になったときに足す（YAGNI）

## Consequences

### Positive
- Web Consoleで、Functionを実行して結果を確認できる
- 認可・レート制限・本文上限は本番と同じ`function-auth`とTraefikのmiddlewareを通る。RPC側に認可ロジックを複製しない
- 呼び出しが監査ログに残る

### Negative
- ブラウザ・RPC・Traefik・Functionの4者を通るので、コールドスタートでは数秒かかる。ゲートウェイ（Traefik）のタイムアウトとの整合を実装時に確認する必要がある
- 試し実行が、そのFunctionのレート制限のカウンタを消費する（実呼び出しと同じMiddlewareを共有するため）
- devでは、function-adminがホスト上で動くため`apps`に届かない。`FUNCTION_ADMIN_INVOKE_ADDR`にはport-forward先を指定するか、devでは無効のままにする

### Risks
- **トークンの転送**: 呼び出し元のアクセストークンをfunction-adminが扱う。宛先を`status.hostname`に固定し、ログに出さず、`Authorization`は公開エンドポイントでForwardAuthの後段に空にされる（ADR-0111）ので利用者のコードには届かない。function-adminが送るリクエストでも、呼び出し元が指定した`Authorization`は無視する
- **SSRF**: 宛先は固定で、呼び出し元はpathとクエリしか決められない。リダイレクトは追わない
- **XSS**: Functionの返す本文をConsoleがHTMLとして解釈すると、Functionの作成者がConsoleのセッションで任意のスクリプトを実行できる。本文は常にテキスト表示にし、テストで固定する
- **ハンドラまでの`Authorization`の到達**: 一時ルートでの確認であり、実際の`FunctionService`のルートと`function-admin`のConnectサーバーを通した確認ではない。実装時にRED→GREENの結合テストで固定する
- **実Functionでの通し確認が無い**: zotにイメージを置く手順が重く、今回は省いた。実機では、IAMモードの200/401/403、`PUBLIC`、コールドスタート、レスポンスの切り捨て、TLS（devのCA）を確認する
- **自己署名証明書のCA**: devでの差し込み方（設定名、`.env.example`、Procfile）は未設計

## Related

- [ADR-0108](0108-faas-runtime-knative-configuration-with-self-generated-ingressroute.md)
- [ADR-0111](0111-function-invocation-auth-iam-default-via-forwardauth.md)
- [ADR-0112](0112-custom-domain-target-ref-generalization-for-function.md)
- [function-design.md](../design/function-design.md)
- [function-implementation-todo.md](../todo/function-implementation-todo.md)

## 決定の追記（2026-12-14、MCPへの公開）

`InvokeFunction`をMCPのツールにする（リポジトリ所有者の決定）。変更の同意（`mcp:write`）があるトークンだけが呼べる。

ハンドラは呼び出し元の`Authorization`を公開エンドポイントへ転送するので、`IAM`の関数を呼ぶには`workload-auth`がMCPのトークンを受け付ける必要がある。次の範囲に限って受け付ける（同上）。

| 項目 | 内容 |
|---|---|
| 経路 | 関数（`/function/`）だけ。Applicationは拒否のまま |
| scope | `mcp:write`が必要。`mcp:read`だけのトークンは401 |
| 権限 | `function.invoke`の確認は変わらない |

- **何が開くか。** MCPのトークンを持つ側は、MCPを通さず関数の公開URLを直接呼べる。この経路はMCPの呼び出し頻度の上限（[ADR-0162](0162-mcp-calls-are-rate-limited-per-user-and-client-in-forwardauth.md)）の対象外で、監査の`function.invoke`も残らない（直接呼び出しはCLIでも同じ）。
- **安全に使える条件。** トークンの持ち主がそのProjectで`function.invoke`を持つ関数に限る。`Authorization`はFunction本体に届かない（ADR-0111）。
- **最も安全な代替。** 公開を取りやめる。認証ありの関数はエージェントから確かめられない。
