# ADR-0163: 認証ありのアプリは、CLIのローカル中継を通してブラウザで開く

**Date**: 2026-12-14
**Status**: accepted
**Deciders**: リポジトリ所有者（方式の選択）

## Context

`IAM`のApplication（[ADR-0122](0122-application-access-auth-iam-or-public-via-forwardauth.md)）はBearerトークンを要求し、ブラウザ向けのログインは無い。エージェントが公開したアプリを利用者がブラウザで確認できなかった。`PUBLIC`にすれば開けるが、認証が外れる。

## Decision

`minerva applications proxy <name-or-id>`が`127.0.0.1`で待ち受け、利用者のアクセストークンを付けてApplicationの公開URLへ中継する。トークンは`Authorization`ではなく`X-Minerva-Authorization`に入れる。

1. `workload-auth`はApplicationの経路に限り、このヘッダがあれば`Authorization`より優先して検証する。受け付けるトークンと権限（`application.invoke`）は変わらない。
2. Applicationの公開経路は、認証モードに関係なく**最後に**このヘッダを消すMiddlewareを通る。アプリのコードはトークンを受け取らない。中継の実行中にアプリが`PUBLIC`へ切り替わっても同じ。
3. 中継は次を拒否する。`<アプリ名>.localhost`・`localhost`・`127.0.0.1`以外の`Host`（DNSリバインディング）、自分以外の`Origin`、`Sec-Fetch-Site`が`cross-site`か`same-site`の要求。
4. `PUBLIC`のアプリと`worker`では起動しない。

## Alternatives Considered

### Alternative 1: ブラウザ向けのログインを公開経路に足す
- **Pros**: CLIの無い利用者も開ける。URLを共有できる。
- **Cons**: コールバック、セッションCookie、テナントのアプリと同じドメインに置くCookieの分離が要る。
- **Why not**: 確認のためだけには大きい（リポジトリ所有者はCLIの中継を選んだ、2026-12-14）。

### Alternative 2: 承認と期限を付けた`PUBLIC`
- **Why not**: 期限の間は誰でも開ける。エージェントが公開範囲を広げる経路になる。

### Alternative 3: `Authorization`にそのまま付ける
- **Why not**: `PUBLIC`の経路は`Authorization`をアプリに渡す。起動時にモードを確かめても、後で切り替えられると利用者のトークンがアプリに届き、アプリを更新できる人が利用者になりすませる。

## Consequences

### Positive
- アプリの認証と権限を変えずに、ブラウザで確認できる。

### Negative
- **何が開くか。** 中継の実行中は、そのコンピュータの任意のプロセス（他のOSユーザーを含む）が、利用者としてそのアプリを呼べる。呼べるのはそのアプリだけで、Gatewayは呼べない。
- **安全に使える条件。** 自分だけが使うコンピュータで、確認の間だけ動かす。
- **最も安全な代替。** 中継を使わず、`curl`に1回ずつトークンを付ける。
- 別のサイトからのリンクで中継を開くと拒否される。URLを直接開く。外部のIdPから戻るようなアプリ独自のログインは中継では使えない。
- CLIのある利用者だけが使える。
- `minerva functions invoke`は変えていない。呼び出し前にFunctionの認証モードを読み、`PUBLIC`でなければ`Authorization`にトークンを付けるので、読んだ直後に`PUBLIC`へ切り替わるとコードに届きうる。

## 確認（2026-12-14、Kind）

`IAM`のアプリに対して`applications proxy`を動かし、ブラウザ（Chrome）と`curl`で確かめた。中継なしは401、中継ありは200と201（POST）。別の`Origin`、`Sec-Fetch-Site: cross-site`、別の`Host`は403。`X-Minerva-Authorization`がアプリに届かないことは、実物のTraefikを使うテスト（`function_ingress_behavior_test.go`）で確かめた。
