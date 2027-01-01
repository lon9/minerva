# ADR-0178: connect-go v2を採用し、呼び出し元は呼び出しの文脈から読む

**Date**: 2026-12-20
**Status**: accepted
**Deciders**: lon9, Claude

## Context

minerva は connect-go v1.20 を使っていた。v1 のハンドラは `*connect.Request[T]` を受け取り、リクエストヘッダー(ForwardAuth が付ける `X-Minerva-Principal-*`)は `req.Header()` から読んでいた。`pkg/caller`、`pkg/permcheck`、`pkg/svcoperator` などは、この `Headerer` を引数に取っていた。インターセプターも `connect.WithInterceptors` でハンドラごとに付けていた。

connect-go v2(`connectrpc.com/connect/v2`)は、ハンドラが素のメッセージを受け取り・返す形になり、ヘッダーは `connect.CallInfoForServerContext(ctx)` から読む。インターセプターは `connect.NewServer(...)` に付き、サービスは `RegisterXHandler(server, impl)` と `connecthttp.Mount` で公開する。非 `*connect.Error` のエラーは、メッセージを含まないコードだけがクライアントへ届く。まだリリース前で互換性の制約は無いので、v1 と v2 を併存させず、一度に移す。

## Decision

1. **全サービスを v2 に移す**(`pkg/*`、`services/*`、`cmd/*`、テスト)。生成物は `protoc-gen-connect-go` v2.2.0(`mise.toml`)で作る。otelconnect は v0.12 系にする。
2. **呼び出し元は context から読む。** `pkg/caller` は `FromContext(ctx)`、`RequestHeaders(ctx)` などを持ち、呼び出し情報が無ければ `Unauthenticated`(閉じる側)にする。`Headerer` は無くす。ヘッダーを受け取る内部 API は小さな `caller.Headers` インターフェースにする。
3. **サービスの認可ガード(`ServiceBindingInterceptor`、`ReverifyInterceptor`、`BindingInterceptor()`)は `connect.ServerInterceptor` として `connect.NewServer(...)` に付ける。** 付け忘れは `pkg/caller` の配線テストが検出する(各 `RegisterX…Handler` の server が `BindingInterceptor(` を持つことを要求する)。
4. **サーバー側のエラー詳細は `connecterr.Cause(code, err)` で原因を保持する。** v2 はクライアントへ `*connect.Error` のメッセージだけを送るため、`WithCause` で `errors.Is/As` を残し、監査やログに使う。
5. **テストは `pkg/connecttest` を通す。** v2 では呼び出し情報を持つ context を Server 抜きで作れないため、`connecttest.WithRequest` / `ClientRequest` / `ProbeServer` で in-process の呼び出しを作る。本番コードはこのパッケージを import しない(本番側にテスト用の差し込み口を作らない)。

## Alternatives Considered

### Alternative 1: v1 のまま据え置く
- **Pros**: 変更が要らない。v1 は `v1` ブランチで保守される。
- **Cons**: 修正(切断や接続リセットのエラーコード写像など)が v2 側にだけ入る。生成コードが大きいまま。otelconnect も新しい版へ上がれない。
- **Why not**: リリース前の今が、全体を一度に移す最も安い時期である。

### Alternative 2: サービスごとに段階移行する
- **Pros**: 一度の変更が小さい。
- **Cons**: 生成される `*connect` スタブは v1 か v2 のどちらかで、`proto/paas` を共有するため、再生成した時点で全サービスが壊れる。`pkg/*` の共通基盤も両対応にする必要がある。
- **Why not**: 共通基盤を二重に保つ互換コードが要り、本リポジトリの方針(互換用の並存を作らない)に反する。

### Alternative 3: ヘッダーをコンテキストに差し込むミドルウェアを自作する
- **Pros**: ハンドラの形を v1 に近く保てる。
- **Cons**: v2 の `CallInfo` と二重の経路になり、本番側にヘッダーを偽装できる差し込み口が残る。
- **Why not**: 認可の根拠を一箇所(CallInfo)に保つ。

## Consequences

### Positive
- ハンドラの型が素のメッセージになり、テストが短くなる。
- 認可ガードを Server 単位のインターセプターに置けるので、ハンドラごとの付け忘れが配線テストで見つかる。
- v2.1 以降のエラー写像の修正を受けられる。

### Negative
- v2 の既定の読み取り上限は、1メッセージあたり 4 MiB(gRPC の既定と同じ。v1 は無制限)で、`cmd/*` の公開 Mount にも効く。正当な最大のリクエストは、Function の呼び出し本文 1 MiB、Config の合計 512 KiB、インラインソース 64 KiB、AI Chat の1メッセージ 16 KiB で、すべて下回るので既定のままにする。これを超える入力を足すときは `connecthttp.WithReadMaxBytes` を明示する(secret と workload identity は設定済み)。
- otelconnect v0.12 が v1 の `connectrpc.com/connect` を使うため、v1 はモジュールグラフに間接依存として残る。minerva のコードは v1 を import しない。
- otelconnect v0.12 にはメッセージ単位のトレースイベントが無く、`WithoutTraceEvents` 相当は不要になった。
- 非 `*connect.Error` のエラーはメッセージがクライアントに届かない。`connecterr` を通さない `return nil, err` は、Internal のコードだけになる。

### Risks
- ヘッダー参照は約150箇所を書き換えた。ForwardAuth 経由の実機(Kind)で、IMP-69 の status listener、WatchNotifications、マルチクラスタを確認する必要がある。
